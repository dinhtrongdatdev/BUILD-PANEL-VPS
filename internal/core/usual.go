package core

import (
	"context"
	"fmt"
	"net/netip"
	"sync"
	"time"

	"vpanel/internal/health"
	"vpanel/internal/traffic"
	"vpanel/internal/validate"
)

// What is usual for each website is learned from its own traffic, hour by
// hour (see traffic.Learn). An address that sends far more than the busiest
// visitor usually does is put on a list with the reasons; the administrator
// decides what to do about it.

const (
	suspectsPerSite = 1000   // kept in one round
	suspectsMax     = 10_000 // rows kept
	botLookups      = 5      // DNS questions in one round
	suspectGap      = 3600   // seconds: after it, the same address starts afresh
	focusShare      = 0.7
	errorShare      = 0.5
)

type usualCache struct {
	mu   sync.Mutex
	hour int64 // the last hour stored
	of   map[string]siteUsual
}

type siteUsual struct {
	hour int64
	u    traffic.Usual
}

func (u *usualCache) forget(site string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.of, site)
}

// siteUsual is what a website usually receives at this hour, and from how
// many requests per minute on the website (0 = not known yet) and one
// address are out of the ordinary.
func (c *Core) siteUsual(ctx context.Context, name string) (u traffic.Usual, limit, limitIP int) {
	hour := c.now().Unix() / 3600
	c.usual.mu.Lock()
	k, ok := c.usual.of[name]
	c.usual.mu.Unlock()
	if !ok || k.hour != hour {
		k = siteUsual{hour, traffic.Learn(c.siteHours(ctx, name), hour)}
		c.usual.mu.Lock()
		if c.usual.of == nil {
			c.usual.of = map[string]siteUsual{}
		}
		c.usual.of[name] = k
		c.usual.mu.Unlock()
	}
	recent, known := c.traffic.Baseline(name, health.TrafficRecent, 20)
	if !known {
		recent = -1
	}
	limit, limitIP = k.u.Limits(recent)
	return k.u, limit, limitIP
}

func (c *Core) siteHours(ctx context.Context, name string) []traffic.HourRow {
	rows, err := c.db.QueryContext(ctx, "SELECT hour, minutes, req_med, req_p95, ip_p95, attack FROM site_hours WHERE site = ? AND hour >= ?",
		name, c.now().Unix()/3600-traffic.LearnDays*24)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []traffic.HourRow
	for rows.Next() {
		var r traffic.HourRow
		if rows.Scan(&r.Hour, &r.Minutes, &r.ReqMed, &r.ReqP95, &r.IPP95, &r.Attack) == nil {
			out = append(out, r)
		}
	}
	return out
}

// learnTraffic stores the hour that ended.
func (c *Core) learnTraffic(ctx context.Context) {
	now := c.now().Unix()
	hour := now/3600 - 1
	if now%3600 < 30 { // its last lines may not have been read
		return
	}
	c.usual.mu.Lock()
	done := c.usual.hour == hour
	c.usual.hour = hour
	c.usual.mu.Unlock()
	if done {
		return
	}
	all, err := c.allSites(ctx)
	if err != nil {
		return
	}
	skip := c.notVisitors(ctx)
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		c.log.Warn("traffic of the last hour not kept", "err", err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	for _, r := range all {
		if c.sitePaused(ctx, r.s.Name) > 0 {
			continue
		}
		h, ok := c.traffic.Hour(r.s.Name, hour, skip)
		if !ok {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO site_hours(site, hour, minutes, req_med, req_p95, ip_p95, attack) VALUES(?1, ?2, ?3, ?4, ?5, ?6,
			   EXISTS (SELECT 1 FROM traffic_suspects WHERE site = ?1 AND level = 2 AND last >= ?2 * 3600 AND first < (?2 + 1) * 3600))`,
			r.s.Name, hour, h.Minutes, h.ReqMed, h.ReqP95, h.IPP95); err != nil {
			c.log.Warn("traffic of the last hour not kept", "site", r.s.Name, "err", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		c.log.Warn("traffic of the last hour not kept", "err", err)
		return
	}
	c.usual.mu.Lock()
	c.usual.of = nil
	c.usual.mu.Unlock()
}

// notVisitors tells the addresses that are no visitors: this machine and
// those the administrator said are never banned.
func (c *Core) notVisitors(ctx context.Context) func(ip string) bool {
	never := c.neverList(ctx)
	own := map[string]bool{}
	for _, ip := range serverIPs() {
		own[validate.KeyOf(ip)] = true
	}
	return func(ip string) bool {
		a, err := netip.ParseAddr(ip)
		if err != nil {
			return true
		}
		if a.Unmap().IsLoopback() || own[validate.AddrKey(a)] {
			return true
		}
		_, ok := inNever(never, a)
		return ok
	}
}

// suspect is what one round found of an address.
type suspect struct {
	key, reason string
	h           traffic.Heavy
	level       int
	ban         bool
}

// judgeTraffic looks for addresses that send far more than a visitor.
func (c *Core) judgeTraffic(ctx context.Context) {
	all, err := c.allSites(ctx)
	if err != nil {
		return
	}
	var skip func(string) bool
	var banned map[string]bool
	lookups := botLookups
	for _, r := range all {
		name := r.s.Name
		u, limit, limitIP := c.siteUsual(ctx, name)
		heavy := c.traffic.Heavy(name, limitIP, validate.KeyOf)
		if len(heavy) == 0 || c.sitePaused(ctx, name) > 0 {
			continue
		}
		if skip == nil {
			skip, banned = c.notVisitors(ctx), c.bannedKeys(ctx)
		}
		rate := c.traffic.Rate(name)
		// Before a day was learned, what is usual is a guess: only shown.
		auto := u.Hours >= traffic.LearnedHours && c.siteGuard(ctx, name).Auto
		var found []suspect
		for _, h := range heavy {
			if len(found) == suspectsPerSite {
				break
			}
			key := validate.KeyOf(h.IP)
			if banned[key] || skip(h.IP) || c.knownAdminKey(ctx, key) {
				continue
			}
			doubt := false // it may be a search engine
			if h.Bot {
				b, known := c.blocks.bot(h.IP, c.now())
				if !known {
					if lookups == 0 {
						continue // next round
					}
					lookups--
					b = c.searchBot(ctx, h.IP)
				}
				if b == botYes {
					continue
				}
				doubt = b == botUnknown
			}
			s := suspect{key: key, h: h}
			s.level, s.reason = judge(h, u, rate, limit, limitIP)
			s.ban = auto && s.level == 2 && !doubt && surely(h, limitIP)
			found = append(found, s)
		}
		if len(found) == 0 {
			continue
		}
		if err := c.keepSuspects(ctx, name, limitIP, found); err != nil {
			c.log.Warn("suspected addresses not kept", "site", name, "err", err)
		}
		domain := name
		if len(r.s.Domains) > 0 {
			domain = r.s.Domains[0]
		}
		for _, s := range found {
			if s.ban {
				c.guardBan(ctx, domain, s.h.IP, s.reason)
				banned[s.key] = true // once, whatever else it goes to
			}
		}
	}
}

// keepSuspects writes what a round found; the oldest make room.
func (c *Core) keepSuspects(ctx context.Context, site string, limitIP int, found []suspect) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := c.now().Unix()
	for _, s := range found {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO traffic_suspects(site, ipkey, ip, proxied, first, last, peak, ip_limit, level, reason)
			 VALUES(?1, ?2, ?3, ?4, ?5, ?5, ?6, ?7, ?8, ?9)
			 ON CONFLICT(site, ipkey) DO UPDATE SET
			   reason = CASE WHEN last < ?5 - ?10 OR excluded.level > level OR excluded.level = level AND excluded.peak >= peak THEN excluded.reason ELSE reason END,
			   first = CASE WHEN last < ?5 - ?10 THEN ?5 ELSE first END,
			   peak = CASE WHEN last < ?5 - ?10 THEN excluded.peak ELSE MAX(peak, excluded.peak) END,
			   level = CASE WHEN last < ?5 - ?10 THEN excluded.level ELSE MAX(level, excluded.level) END,
			   ip = excluded.ip, proxied = excluded.proxied, ip_limit = excluded.ip_limit, last = ?5`,
			site, s.key, s.h.IP, s.h.Proxied, now, s.h.N, limitIP, s.level, validate.Clip(s.reason, 600), suspectGap); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM traffic_suspects WHERE last < (SELECT last FROM traffic_suspects ORDER BY last DESC LIMIT 1 OFFSET ?)`, suspectsMax); err != nil {
		return err
	}
	return tx.Commit()
}

// judge says how much an address looks like an attack (2 = there is more
// than the number of its requests) and why.
func judge(h traffic.Heavy, u traffic.Usual, rate, limit, limitIP int) (level int, reason string) {
	level = 1
	if u.Hours >= traffic.LearnedHours {
		reason = fmt.Sprintf("%d request/phút, khách bận nhất lúc bình thường khoảng %d", h.N, u.IP)
	} else {
		reason = fmt.Sprintf("%d request/phút, vượt ngưỡng tạm %d khi còn đang học", h.N, limitIP)
	}
	if h.Focus >= focusShare && h.Path != "" {
		level = 2
		reason += fmt.Sprintf("; ít nhất %d%% dồn vào %s", int(h.Focus*100), validate.Clip(h.Path, 120))
	}
	if h.Err4 >= errorShare {
		level = 2
		reason += fmt.Sprintf("; %d%% bị trả lỗi 4xx", int(h.Err4*100))
	}
	if limit > 0 && rate >= limit {
		level = 2
		reason += fmt.Sprintf("; cả website đang nhận %d request/phút, ngưỡng %d", rate, limit)
	}
	return level, reason
}

// suspectsNow are a website's addresses with signs of an attack in the last
// ten minutes that are not banned: how many, and the one that sent the most.
func (c *Core) suspectsNow(ctx context.Context, site string) (n int, ip string, peak int) {
	rows, err := c.db.QueryContext(ctx,
		`SELECT ip, peak FROM traffic_suspects s WHERE site = ?1 AND level = 2 AND last >= ?2
		   AND NOT EXISTS (SELECT 1 FROM bans b WHERE b.ip = s.ipkey AND b.until > ?3 AND b.soft = 0) ORDER BY peak DESC`,
		site, c.now().Add(-10*time.Minute).Unix(), c.now().Unix())
	if err != nil {
		return 0, "", 0
	}
	defer rows.Close()
	for rows.Next() {
		var a string
		var p int
		if rows.Scan(&a, &p) == nil {
			if n++; n == 1 {
				ip, peak = a, p
			}
		}
	}
	return n, ip, peak
}
