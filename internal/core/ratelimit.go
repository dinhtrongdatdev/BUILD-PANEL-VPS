package core

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"vpanel/internal/firewall"
	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

// Rate limits of websites: nginx answers 429 to an address that sends more
// than the website allows, and an address refused that often within a
// minute is banned on every port for a while (longer each time it comes
// back). The rule of each website is kept apart from its settings, so that
// saving those never drops it.

func rateKey(site string) string { return "site.rate." + site }

func (c *Core) siteRate(ctx context.Context, site string) rpc.SiteRateLimit {
	var r rpc.SiteRateLimit
	_, _ = c.db.SettingJSON(ctx, rateKey(site), &r)
	return r
}

// normalizeRate checks a rule and fills its defaults.
func normalizeRate(r rpc.SiteRateLimit) (rpc.SiteRateLimit, error) {
	if r.Rate == 0 {
		return rpc.SiteRateLimit{}, nil
	}
	if r.Rate < 1 || r.Rate > nginx.MaxRate {
		return r, rpc.Invalid(fmt.Sprintf("Số request mỗi giây phải từ 1 đến %d", nginx.MaxRate))
	}
	if r.Burst < 0 || r.Burst > nginx.MaxBurst {
		return r, rpc.Invalid(fmt.Sprintf("Số request được vượt phải từ 0 đến %d", nginx.MaxBurst))
	}
	if r.BanAfter < 0 || r.BanAfter > 1_000_000 {
		return r, rpc.Invalid("Ngưỡng tự chặn phải từ 1 đến 1.000.000 lần bị từ chối mỗi phút (0 = không tự chặn)")
	}
	if r.BanAfter == 0 {
		r.BanHours = 0
	} else if r.BanHours == 0 {
		r.BanHours = 1
	}
	if r.BanHours < 0 || r.BanHours > 720 {
		return r, rpc.Invalid("Thời gian chặn phải từ 1 đến 720 giờ")
	}
	return r, nil
}

// sitesRateLimit sets one rule on several websites, in one checked change of
// nginx.
func (c *Core) sitesRateLimit(ctx context.Context, call *rpc.Call, req *rpc.SiteRateReq) (*rpc.SiteRateResp, error) {
	rule, err := normalizeRate(req.SiteRateLimit)
	if err != nil {
		return nil, err
	}
	if len(req.Names) == 0 || len(req.Names) > 5000 {
		return nil, rpc.Invalid("Chọn ít nhất một website")
	}
	siteMu.Lock()
	defer siteMu.Unlock()
	files := map[string]string{}
	var rows []siteRow
	seen := map[string]bool{}
	for _, n := range req.Names {
		if seen[n] {
			continue
		}
		seen[n] = true
		r, err := c.loadSite(ctx, n)
		if err != nil {
			return nil, err
		}
		rows = append(rows, r)
	}
	prev := map[string]rpc.SiteRateLimit{}
	for _, r := range rows {
		prev[r.s.Name] = c.siteRate(ctx, r.s.Name)
		if err := c.db.SetSettingJSON(ctx, rateKey(r.s.Name), rule); err != nil {
			return nil, err
		}
		if r.ng.Mode == nginx.ModeFull && r.ng.Full != "" {
			continue // its own nginx file: the panel does not write it
		}
		conf, err := c.renderSite(ctx, r)
		if err != nil {
			c.restoreRates(ctx, prev)
			return nil, rpc.Invalid(err.Error())
		}
		files[nginx.SiteFile(r.s.Name)] = conf
	}
	if len(files) > 0 {
		if err := c.web.Apply(ctx, files); err != nil {
			c.restoreRates(ctx, prev)
			c.record(ctx, call, "site.rate_limit", strings.Join(req.Names, ", "), firstLineOf(err), false)
			return nil, rpc.Invalid(err.Error())
		}
	}
	what := "tắt"
	if rule.Rate > 0 {
		what = fmt.Sprintf("%d request/giây mỗi IP, vượt %d", rule.Rate, rule.Burst)
		if rule.BanAfter > 0 {
			what += fmt.Sprintf(", chặn %d giờ sau %d lần bị từ chối/phút", rule.BanHours, rule.BanAfter)
		}
	}
	names := make([]string, 0, len(rows))
	for _, r := range rows {
		names = append(names, r.s.Name)
	}
	c.record(ctx, call, "site.rate_limit", validate.Clip(strings.Join(names, ", "), 300), what, true)
	return &rpc.SiteRateResp{Done: len(rows), Skipped: len(rows) - len(files)}, nil
}

func (c *Core) restoreRates(ctx context.Context, prev map[string]rpc.SiteRateLimit) {
	for name, r := range prev {
		_ = c.db.SetSettingJSON(ctx, rateKey(name), r)
	}
}

// ---- refusals and bans ----

// rateHits counts, per website and address, the refusals of the current
// minute. Only watchTraffic uses it.
type rateHits struct {
	mu   sync.Mutex
	hits map[string]*rateHit
}

type rateHit struct {
	minute int64
	n      int
	done   bool // banned (or spared) this minute
}

// parseRefusal reads a "limiting requests" line of nginx's error log: when
// it was written (local time) and the address refused.
func parseRefusal(line string, loc *time.Location) (time.Time, string, bool) {
	if !strings.Contains(line, "limiting requests") || len(line) < 19 {
		return time.Time{}, "", false
	}
	at, err := time.ParseInLocation("2006/01/02 15:04:05", line[:19], loc)
	if err != nil {
		return time.Time{}, "", false
	}
	_, rest, ok := strings.Cut(line, ", client: ")
	if !ok {
		return time.Time{}, "", false
	}
	ip, _, _ := strings.Cut(rest, ",")
	return at, strings.TrimSpace(ip), ip != ""
}

// countRefusals reads what a website's error log added and bans the
// addresses refused more than its rule allows. Lines older than two minutes
// (the end of the log, read when the panel starts) are not counted.
func (c *Core) countRefusals(ctx context.Context, r siteRow, rule rpc.SiteRateLimit, now time.Time) {
	var over []string
	zone := `by zone "` + nginx.RateZone(r.s.Name) + `"`
	_ = c.follow.Read(nginx.ErrorLog(r.s.Name), func(line string) {
		if !strings.Contains(line, zone) {
			return // refused by the limit of one API, which bans nobody
		}
		at, ip, ok := parseRefusal(line, time.Local)
		if !ok || rule.BanAfter <= 0 || now.Sub(at) > 2*time.Minute {
			return
		}
		key, minute := r.s.Name+" "+ip, at.Unix()/60
		c.rate.mu.Lock()
		h := c.rate.hits[key]
		if h == nil || h.minute != minute {
			h = &rateHit{minute: minute}
			c.rate.hits[key] = h
		}
		h.n++
		if h.n >= rule.BanAfter && !h.done {
			h.done = true
			over = append(over, ip)
		}
		c.rate.mu.Unlock()
	})
	domain := r.s.Name
	if len(r.s.Domains) > 0 {
		domain = r.s.Domains[0]
	}
	for _, ip := range over {
		if c.traffic.Proxied(r.s.Name, ip) {
			// The address is Cloudflare's visitor: the firewall only sees
			// Cloudflare. nginx goes on refusing it.
			c.recordEvent(ctx, ip, "rate_spared", "không chặn ở tường lửa: đi qua Cloudflare; vượt giới hạn tốc độ của "+domain, 1)
			continue
		}
		// The evidence is nginx's own log, which neither the websites' code
		// nor the panel's web tier can write: the ban covers every port, as
		// the SSH guard's does (an administrator's address is never banned).
		c.banScope(ctx, ip, fmt.Sprintf("vượt giới hạn tốc độ của website %s (%d lần bị từ chối trong 1 phút)", domain, rule.BanAfter),
			firewall.ScopeAll, time.Duration(rule.BanHours)*time.Hour)
	}
}

// tidyRefusals forgets the counts of past minutes.
func (c *Core) tidyRefusals(now time.Time) {
	cur := now.Unix() / 60
	c.rate.mu.Lock()
	for k, h := range c.rate.hits {
		if h.minute < cur-1 {
			delete(c.rate.hits, k)
		}
	}
	c.rate.mu.Unlock()
}
