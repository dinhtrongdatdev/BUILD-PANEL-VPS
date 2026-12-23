package core

import (
	"context"
	"math"
	"strings"
	"time"

	"vpanel/internal/health"
	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
	"vpanel/internal/traffic"
	"vpanel/internal/validate"
)

// Traffic: what reached each website over the last hour, read from the
// websites' nginx access logs every few seconds ("Giám sát" → "Lưu lượng"),
// and the signs of a website under load or flooded.

const trafficEvery = 15 * time.Second

// appRes is what a project's service used at the last health check.
type appRes struct {
	memMB  float64
	cpuPct float64 // % of one core since the check before; -1 = unknown
}

func (c *Core) watchTraffic(ctx context.Context) {
	if c.dev {
		return
	}
	tick := time.NewTicker(trafficEvery)
	defer tick.Stop()
	var tidied, checked time.Time
	for {
		if time.Since(checked) >= 10*time.Minute {
			c.ensureTrafficConf(ctx)
			checked = time.Now()
		}
		c.readTraffic(ctx, time.Since(tidied) >= time.Minute)
		c.learnTraffic(ctx)
		c.judgeTraffic(ctx)
		c.watchAttack(ctx)
		c.applyBlocked(ctx)
		if time.Since(tidied) >= time.Minute {
			tidied = time.Now()
		}
		select {
		case <-ctx.Done():
			return
		case <-c.blocks.kick: // banned or unbanned by hand
			c.applyBlocked(ctx)
		case <-tick.C:
		}
	}
}

// ensureTrafficConf writes the log format the websites use (and every
// website again with it), when nginx is there and the file is missing or
// from another version.
func (c *Core) ensureTrafficConf(ctx context.Context) {
	if _, ok := c.web.Installed(ctx); !ok || nginx.TrafficCurrent() {
		return
	}
	siteMu.Lock()
	defer siteMu.Unlock()
	files := map[string]string{}
	all, _ := c.allSites(ctx)
	for _, r := range all {
		if conf, err := c.renderSite(ctx, r); err == nil {
			files[nginx.SiteFile(r.s.Name)] = conf
		}
	}
	if err := c.web.EnsureTraffic(ctx, files); err != nil {
		c.log.Warn("traffic log format not applied", "err", err)
		return
	}
	c.log.Info("websites log in the panel's format", "sites", len(files))
}

func (c *Core) readTraffic(ctx context.Context, tidy bool) {
	all, err := c.allSites(ctx)
	if err != nil {
		return
	}
	names := map[string]bool{}
	files := map[string]bool{}
	for _, r := range all {
		name := r.s.Name
		names[name] = true
		p := nginx.AccessLog(name)
		files[p] = true
		_ = c.follow.Read(p, func(line string) {
			if e, ok := traffic.Parse(line); ok && !(e.IP == "127.0.0.1" && strings.HasPrefix(e.UA, siteCheckUA)) {
				e.Blocked = e.Status == 403 && c.blocks.has(e.IP)
				c.traffic.Add(name, e)
			}
		})
		// After the access log: whether a refused address came through
		// Cloudflare is known from it.
		if rule := c.siteRate(ctx, name); rule.Rate > 0 && rule.BanAfter > 0 {
			files[nginx.ErrorLog(name)] = true
			c.countRefusals(ctx, r, rule, time.Now())
		}
	}
	if tidy {
		c.tidyRefusals(time.Now())
		c.follow.Forget(files)
		c.traffic.Tidy(func(n string) bool { return names[n] })
	}
}

func trafficWindow(w int) (int, error) {
	switch w {
	case 0:
		return 5, nil
	case 1, 5, 15, 60:
		return w, nil
	}
	return 0, rpc.Invalid("Khoảng thời gian phải là 1, 5, 15 hoặc 60 phút")
}

func (c *Core) trafficRow(r siteRow, st traffic.Stats) rpc.TrafficSite {
	t := rpc.TrafficSite{Name: r.s.Name, Kind: r.s.Kind, Project: r.s.Project,
		Req: st.Req, S2: st.S2, S3: st.S3, S4: st.S4, S5: st.S5, Bytes: st.Bytes, AvgMs: -1, IPs: st.IPs,
		TopIP: st.TopIP, TopIPReq: st.TopIPReq, TopProxied: st.TopProxied, Proxied: st.Proxied,
		Series: st.Series, Err5: st.Err5, ProjectCPU: -1, S429: st.S429, Blocked: st.Blocked}
	if len(r.s.Domains) > 0 {
		t.Domain = r.s.Domains[0]
	}
	if st.AvgDur >= 0 {
		t.AvgMs = int(math.Round(st.AvgDur * 1000))
	}
	if r.s.Project != "" {
		c.mon.mu.Lock()
		if res, ok := c.mon.appRes[r.s.Project]; ok {
			t.ProjectMemMB, t.ProjectCPU = res.memMB, res.cpuPct
		}
		c.mon.mu.Unlock()
	}
	if t.Series == nil {
		t.Series, t.Err5 = []int{}, []int{}
	}
	return t
}

func (c *Core) withRate(ctx context.Context, t rpc.TrafficSite) rpc.TrafficSite {
	t.Rate = c.siteRate(ctx, t.Name).Rate
	u, limit, limitIP := c.siteUsual(ctx, t.Name)
	t.Now, t.Learned, t.Limit, t.LimitIP, t.Usual, t.UsualIP = c.traffic.Rate(t.Name), u.Hours, limit, limitIP, -1, -1
	if u.Hours >= traffic.LearnedHours {
		t.Usual, t.UsualIP = u.Req, u.IP
	}
	return t
}

func (c *Core) trafficSummary(ctx context.Context, _ *rpc.Call, req *rpc.TrafficReq) (*rpc.TrafficResp, error) {
	w, err := trafficWindow(req.Window)
	if err != nil {
		return nil, err
	}
	all, err := c.allSites(ctx)
	if err != nil {
		return nil, err
	}
	_, logging := c.web.Installed(ctx)
	sum := c.traffic.Summary(w)
	out := &rpc.TrafficResp{Window: w, Since: c.traffic.Since().Unix(), Logging: logging || c.dev,
		Skipped: c.follow.Skipped, Sites: make([]rpc.TrafficSite, 0, len(all))}
	view := c.guardView(ctx)
	for _, r := range all {
		st, ok := sum[r.s.Name]
		if !ok {
			st = c.traffic.Detail(r.s.Name, w).Stats // zeros and an empty series
		}
		t := c.withRate(ctx, c.trafficRow(r, st))
		view(&t)
		out.Sites = append(out.Sites, t)
	}
	return out, nil
}

func (c *Core) trafficSite(ctx context.Context, _ *rpc.Call, req *rpc.TrafficReq) (*rpc.TrafficDetail, error) {
	w, err := trafficWindow(req.Window)
	if err != nil {
		return nil, err
	}
	r, err := c.loadSite(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	d := c.traffic.Detail(r.s.Name, w)
	out := &rpc.TrafficDetail{TrafficSite: c.withRate(ctx, c.trafficRow(r, d.Stats)), Window: w,
		IPsOther: d.IPsOther, PathsOther: d.PathsOther, UAsOther: d.UAsOther}
	c.guardView(ctx)(&out.TrafficSite)
	banned := c.bannedKeys(ctx)
	out.IPList = counts(d.IPList, func(ip string) bool { return banned[validate.KeyOf(ip)] })
	out.Paths, out.UAs = counts(d.Paths, nil), counts(d.UAs, nil)
	return out, nil
}

func counts(in []traffic.Count, banned func(string) bool) []rpc.TrafficCount {
	out := make([]rpc.TrafficCount, 0, len(in))
	for _, x := range in {
		tc := rpc.TrafficCount{Value: x.Value, N: x.N, Proxied: x.Proxied}
		if banned != nil {
			tc.Banned = banned(x.Value)
		}
		out = append(out, tc)
	}
	return out
}

// bannedKeys are the addresses banned now (validate.KeyOf form).
func (c *Core) bannedKeys(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	rows, err := c.db.QueryContext(ctx, "SELECT ip FROM bans WHERE until > ?", c.now().Unix())
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil {
			out[k] = true
		}
	}
	return out
}

// trafficWatch is what the health checks look at: the last five minutes of
// every website that received anything, against its usual rate.
func (c *Core) trafficWatch(ctx context.Context) []health.TrafficWatch {
	all, err := c.allSites(ctx)
	if err != nil {
		return nil
	}
	sum := c.traffic.Summary(health.TrafficRecent)
	out := []health.TrafficWatch{}
	for _, r := range all {
		st, ok := sum[r.s.Name]
		if !ok || st.Req == 0 || c.sitePaused(ctx, r.s.Name) > 0 { // paused: every answer is a 503
			continue
		}
		tw := health.TrafficWatch{Site: r.s.Name, Req: st.Req, S5: st.S5, TopIP: st.TopIP, TopIPReq: st.TopIPReq,
			Baseline: -1}
		if st.Blocked > 0 { // what is refused already is no news
			tw.Req -= st.Blocked
			if c.isBanned(ctx, st.TopIP) {
				tw.TopIPReq = 0
			}
		}
		if len(r.s.Domains) > 0 {
			tw.Domain = r.s.Domains[0]
		}
		if b, ok := c.traffic.Baseline(r.s.Name, health.TrafficRecent, 20); ok {
			tw.Baseline = b
		}
		if u, limit, _ := c.siteUsual(ctx, r.s.Name); u.Hours >= traffic.LearnedHours {
			tw.Usual, tw.Limit = u.Req, limit
		}
		tw.Suspects, tw.SuspectIP, tw.SuspectRPM = c.suspectsNow(ctx, r.s.Name)
		out = append(out, tw)
	}
	return out
}
