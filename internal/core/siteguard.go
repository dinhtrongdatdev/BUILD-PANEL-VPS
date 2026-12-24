package core

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"vpanel/internal/cloudflare"
	"vpanel/internal/firewall"
	"vpanel/internal/rpc"
	"vpanel/internal/traffic"
	"vpanel/internal/validate"
)

// What a website does by itself when it is attacked. Unless the
// administrator says otherwise, nothing: suspects are only shown. "Tự chặn"
// bans them, longer each time. "Under Attack" has Cloudflare check every
// visitor for a while, for attacks from so many addresses that none of them
// stands out.

const (
	keyCFAttack = "cloudflare.attack"
	attackAfter = 3 * time.Minute  // above the threshold this long
	attackHold  = 30 * time.Minute // then for this long, after the last such minute
	attackAgain = 2 * time.Hour    // when it comes back within the hour
	attackHand  = time.Hour        // switched on by hand
	surelyTimes = 5                // so far above the limit, no other sign is needed
	newsEvery   = 10 * time.Minute
)

// guardBans: how long an address is banned, the first time and after.
var guardBans = []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour, 7 * 24 * time.Hour}

func guardKey(site string) string { return "site.guard." + site }

type siteGuard struct {
	Auto   bool `json:"auto"`
	Attack bool `json:"attack"`
}

func (c *Core) siteGuard(ctx context.Context, site string) siteGuard {
	var g siteGuard
	_, _ = c.db.SettingJSON(ctx, guardKey(site), &g)
	return g
}

// surely: banned without anybody looking. One address may stand for many
// people (a phone company's, an office's): that the whole website is busy is
// not enough then.
func surely(h traffic.Heavy, limitIP int) bool {
	return h.Focus >= focusShare && h.Path != "" || h.Err4 >= errorShare || h.N >= surelyTimes*limitIP
}

func (c *Core) guardBan(ctx context.Context, domain, ip, reason string) {
	ok := c.banWith(ctx, ip, "tấn công website "+domain+": "+reason, firewall.ScopeAll, &c.guard.cap, func(n int) time.Duration {
		return guardBans[min(max(n, 1), len(guardBans))-1]
	})
	if ok {
		c.guard.banned(domain, ip)
	}
}

// guardState is what guarding needs to remember between two looks.
type guardState struct {
	cap  rateCap
	over map[string]time.Time // since when a website is above its threshold; watchTraffic's

	mu    sync.Mutex
	bans  map[string][]string // told in the next message, by domain
	lines []string
	sent  time.Time
	att   sync.Mutex // keyCFAttack is read, changed and written under it
}

func (g *guardState) banned(domain, ip string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.bans == nil {
		g.bans = map[string][]string{}
	}
	g.bans[domain] = append(g.bans[domain], ip)
}

func (g *guardState) say(line string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.lines) < 50 {
		g.lines = append(g.lines, line)
	}
}

// tellGuard sends what was done over the channels of the alerts: at once
// when Under Attack changes, every ten minutes at most for bans.
func (c *Core) tellGuard(ctx context.Context) error {
	now := c.now()
	c.alerts.mu.Lock()
	wait := now.Sub(c.alerts.errAt) < alertRetry
	c.alerts.mu.Unlock()
	quiet := quietNow(c.loadPlan(ctx).Quiet, now) // the bans are told in the morning
	g := &c.guard
	g.mu.Lock()
	lines, bans := slices.Clone(g.lines), maps.Clone(g.bans)
	if len(lines) == 0 && (now.Sub(g.sent) < newsEvery || quiet) {
		bans = nil
	}
	var domains []string
	for d := range bans {
		domains = append(domains, d)
	}
	slices.Sort(domains)
	for i, d := range domains {
		if i == alertLines {
			lines = append(lines, fmt.Sprintf("… và %d website khác", len(domains)-i))
			break
		}
		ips := bans[d]
		text := strings.Join(ips[:min(len(ips), 5)], ", ")
		if len(ips) > 5 {
			text += "…"
		}
		lines = append(lines, fmt.Sprintf("🛡 %s: đã tự chặn %d IP tấn công (%s)", d, len(ips), text))
	}
	n := len(g.lines)
	g.mu.Unlock()
	if len(lines) == 0 {
		return nil
	}
	a := c.loadAlerts(ctx)
	if a.TelegramOn || a.EmailOn {
		if wait {
			return nil
		}
		if err := c.sendAlert(ctx, a, c.serverName()+": chống tấn công website", c.serverName()+"\n"+strings.Join(lines, "\n")); err != nil {
			return err
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.lines = g.lines[n:]
	for d, ips := range bans { // more may have come meanwhile
		if g.bans[d] = g.bans[d][len(ips):]; len(g.bans[d]) == 0 {
			delete(g.bans, d)
		}
	}
	if len(domains) > 0 {
		g.sent = now
	}
	return nil
}

// ---- Under Attack ----

// cfAttack is a domain at Cloudflare that is, or lately was, in Under Attack
// mode because of this panel.
type cfAttack struct {
	Conn  string `json:"conn"`
	Zone  string `json:"zone"`
	Name  string `json:"name"`
	Site  string `json:"site"`
	Hand  bool   `json:"hand,omitempty"`
	Until int64  `json:"until"`
	On    bool   `json:"on"`
	Prev  string `json:"prev,omitempty"` // the level before; "" = it was in that mode already
	Ended int64  `json:"ended,omitempty"`
	Err   string `json:"err,omitempty"`
	Off   int64  `json:"off,omitempty"` // when the administrator switched it off
}

func (c *Core) cfAttacks(ctx context.Context) []cfAttack {
	var list []cfAttack
	_, _ = c.db.SettingJSON(ctx, keyCFAttack, &list)
	return list
}

func (c *Core) changeAttacks(ctx context.Context, fn func([]cfAttack) []cfAttack) error {
	c.guard.att.Lock()
	defer c.guard.att.Unlock()
	return c.db.SetSettingJSON(ctx, keyCFAttack, fn(c.cfAttacks(ctx)))
}

// wantAttack asks for the mode on a website's domains; the next round of
// pushCloudflare switches it on.
func (c *Core) wantAttack(ctx context.Context, site string, hand bool) (zones int, err error) {
	conns := c.cfConns(ctx)
	ats := c.siteZones(ctx, conns)[site]
	if len(ats) == 0 {
		return 0, nil
	}
	now := c.now()
	err = c.changeAttacks(ctx, func(list []cfAttack) []cfAttack {
		for _, at := range ats {
			k := conns[at.conn]
			i := slices.IndexFunc(list, func(a cfAttack) bool { return a.Zone == at.zone })
			if i < 0 {
				name := ""
				for _, z := range k.Zones {
					if z.ID == at.zone {
						name = z.Name
					}
				}
				list, i = append(list, cfAttack{Zone: at.zone, Name: name}), len(list)
			}
			a := &list[i]
			if !hand && (now.Unix()-a.Off < int64(attackAgain.Seconds()) || a.Err != "" && now.Unix()-a.Ended < 3600) {
				continue // the administrator said no, or it cannot be done
			}
			hold := attackHold
			switch {
			case hand:
				hold = attackHand
			case a.Ended > 0 && now.Unix()-a.Ended < 3600:
				hold = attackAgain
			}
			if !a.On {
				a.Site, a.Hand = site, hand
			}
			a.Conn, a.Err, a.Off, a.Until = k.ID, "", 0, max(a.Until, now.Add(hold).Unix())
		}
		return list
	})
	c.push.changed()
	return len(ats), err
}

// watchAttack looks for websites that stay above their threshold.
func (c *Core) watchAttack(ctx context.Context) {
	all, err := c.allSites(ctx)
	if err != nil {
		return
	}
	now := c.now()
	if c.guard.over == nil {
		c.guard.over = map[string]time.Time{}
	}
	over := map[string]time.Time{}
	var sum map[string]traffic.Stats
	for _, r := range all {
		name := r.s.Name
		if !c.siteGuard(ctx, name).Attack || c.sitePaused(ctx, name) > 0 {
			continue
		}
		u, limit, _ := c.siteUsual(ctx, name)
		if u.Hours < traffic.LearnedHours || limit <= 0 || c.traffic.Rate(name) < limit {
			continue
		}
		if sum == nil {
			sum = c.traffic.Summary(5)
		}
		if s := sum[name]; s.Proxied*2 < s.Req {
			continue // it does not come through Cloudflare
		}
		since, ok := c.guard.over[name]
		if !ok {
			since = now
		}
		over[name] = since
		if now.Sub(since) >= attackAfter {
			if _, err := c.wantAttack(ctx, name, false); err != nil {
				c.log.Warn("Under Attack mode not asked for", "site", name, "err", err)
			}
		}
	}
	c.guard.over = over
}

// levelsDue: a domain of the connection has to change its mode.
func levelsDue(list []cfAttack, k cfConn, now int64) bool {
	return slices.ContainsFunc(list, func(a cfAttack) bool {
		return a.Conn == k.ID && a.On != (now < a.Until && !k.Removing)
	})
}

// cfLevels switches Under Attack mode on and off, under push.run. What it
// cannot do is no reason to stop pushing bans, unless Cloudflare is away.
func (c *Core) cfLevels(ctx context.Context, cl *cloudflare.Client, k cfConn) error {
	now := c.now().Unix()
	for _, a := range c.cfAttacks(ctx) {
		want := now < a.Until && !k.Removing
		if a.Conn != k.ID || a.On == want {
			continue
		}
		prev := a.Prev
		level, err := cl.Level(ctx, a.Zone)
		switch {
		case err != nil:
		case want && level == cloudflare.UnderAttack:
			prev = "" // somebody else's doing: it stays when this is over
		case want:
			if prev = level; !slices.Contains([]string{"off", "essentially_off", "low", "medium", "high"}, prev) {
				prev = "medium"
			}
			err = cl.SetLevel(ctx, a.Zone, cloudflare.UnderAttack)
		case prev != "" && level == cloudflare.UnderAttack:
			err = cl.SetLevel(ctx, a.Zone, prev)
		}
		var e *cloudflare.Error
		if err != nil && (!errors.As(err, &e) || e.Passing()) {
			return err
		}
		msg := ""
		if err != nil {
			msg = firstLineOf(err)
			if e.Denied() {
				msg = "token chưa có quyền Zone Settings → Edit"
			}
		}
		if serr := c.changeAttacks(ctx, func(list []cfAttack) []cfAttack {
			for i := range list {
				x := &list[i]
				if x.Zone != a.Zone {
					continue
				}
				x.Err = msg
				switch {
				case !want || msg != "":
					x.On, x.Ended = false, now
					if x.Until == a.Until {
						x.Until = now
					}
				default:
					x.On, x.Prev = true, prev
				}
			}
			return list
		}); serr != nil {
			return serr
		}
		switch {
		case msg != "" && want:
			c.guard.say(fmt.Sprintf("🔴 %s: không bật được Under Attack ở Cloudflare: %s", a.Name, msg))
		case msg != "":
			c.guard.say(fmt.Sprintf("🔴 %s: không tắt được Under Attack, hãy tắt trong Cloudflare: %s", a.Name, msg))
		case want && !a.Hand:
			c.guard.say(fmt.Sprintf("🔴 %s: truy cập vượt ngưỡng kéo dài, đã bật Under Attack ở Cloudflare", a.Name))
		case !want && !a.Hand:
			c.guard.say(fmt.Sprintf("✅ %s: đã tắt Under Attack", a.Name))
		}
		c.log.Info("Cloudflare's Under Attack mode", "domain", a.Name, "on", want && msg == "", "err", msg)
	}
	return nil
}

// tidyAttacks forgets domains that were attacked long ago.
func (c *Core) tidyAttacks(ctx context.Context) {
	old := c.now().Unix() - 86400
	gone := func(a cfAttack) bool { return !a.On && a.Until < old }
	if slices.ContainsFunc(c.cfAttacks(ctx), gone) {
		_ = c.changeAttacks(ctx, func(list []cfAttack) []cfAttack { return slices.DeleteFunc(list, gone) })
	}
}

// ---- the page ----

// guardView fills in what each website does when attacked.
func (c *Core) guardView(ctx context.Context) func(t *rpc.TrafficSite) {
	conns := c.cfConns(ctx)
	zones, attacks, now := c.siteZones(ctx, conns), c.cfAttacks(ctx), c.now().Unix()
	return func(t *rpc.TrafficSite) {
		g := c.siteGuard(ctx, t.Name)
		t.Auto, t.Attack, t.Cloudflare = g.Auto, g.Attack, len(zones[t.Name]) > 0
		for _, a := range attacks {
			if !slices.ContainsFunc(zones[t.Name], func(at cfAt) bool { return at.zone == a.Zone }) {
				continue
			}
			if a.On || now < a.Until {
				t.AttackUntil = max(t.AttackUntil, a.Until, now)
			}
			if a.Err != "" {
				t.AttackError = a.Err
			}
		}
	}
}

func (c *Core) trafficGuard(ctx context.Context, call *rpc.Call, req *rpc.TrafficGuardReq) (*rpc.Empty, error) {
	if len(req.Names) == 0 || len(req.Names) > 5000 {
		return nil, rpc.Invalid("Chọn ít nhất một website")
	}
	for _, n := range req.Names {
		if _, err := c.loadSite(ctx, n); err != nil {
			return nil, err
		}
	}
	for _, n := range req.Names {
		if err := c.db.SetSettingJSON(ctx, guardKey(n), siteGuard{Auto: req.Auto, Attack: req.Attack}); err != nil {
			return nil, err
		}
	}
	what := "chỉ báo"
	if req.Auto {
		what = "tự chặn"
	}
	if req.Attack {
		what += ", tự bật Under Attack"
	}
	c.record(ctx, call, "site.guard", validate.Clip(strings.Join(req.Names, ", "), 300), what, true)
	return &rpc.Empty{}, nil
}

func (c *Core) trafficAttack(ctx context.Context, call *rpc.Call, req *rpc.TrafficAttackReq) (*rpc.Empty, error) {
	if _, err := c.loadSite(ctx, req.Name); err != nil {
		return nil, err
	}
	what := "bật 1 giờ"
	if req.On {
		n, err := c.wantAttack(ctx, req.Name, true)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, rpc.Invalid("Chưa có token Cloudflare quản lý tên miền của website này")
		}
	} else {
		what = "tắt"
		conns := c.cfConns(ctx)
		ats := c.siteZones(ctx, conns)[req.Name]
		now := c.now().Unix()
		if err := c.changeAttacks(ctx, func(list []cfAttack) []cfAttack {
			for i := range list {
				if slices.ContainsFunc(ats, func(at cfAt) bool { return at.zone == list[i].Zone }) {
					list[i].Until, list[i].Off = min(list[i].Until, now), now
				}
			}
			return list
		}); err != nil {
			return nil, err
		}
		c.push.changed()
	}
	c.record(ctx, call, "site.attack", req.Name, what, true)
	return &rpc.Empty{}, nil
}
