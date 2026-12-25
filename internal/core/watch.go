package core

import (
	"context"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpanel/internal/goapp"
	"vpanel/internal/health"
	"vpanel/internal/phprt"
	"vpanel/internal/rpc"
	"vpanel/internal/store"
)

// What each website and project received and used is kept minute by minute
// for two days and per quarter of an hour for thirty, with how long it was
// up each day. The overview page is drawn from it.

const (
	watchSite    = 0 // watch_points.kind
	watchProject = 1
	watchService = 2 // MariaDB, Redis, nginx: only what they used

	watchFine     = int64(48 * 3600) // seconds the rows of a minute are kept
	watchCoarse   = int64(900)
	watchDaysKeep = 90
	boardDays     = 30
	boardRecent   = 5 // minutes the figures of now cover
	boardEvents   = 60
)

// watchState is where the storing stands; storeWatch alone changes it, under
// the monitor's runMu. The board's series are kept for a minute.
type watchState struct {
	last  int64 // the last Unix minute stored
	since int64

	mu     sync.Mutex
	series map[string]boardSeries
}

type boardSeries struct {
	at int64 // Unix minute
	b  rpc.Board
}

// dayOf numbers a day by the server's own calendar.
func dayOf(t time.Time) int64 {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400
}

// noteUnits keeps what the check just read of the projects and the PHP
// websites: whether they run, and what PHP uses. A project the administrator
// stopped is neither up nor down.
func (c *Core) noteUnits(now time.Time, units []health.Unit, states map[string]map[string]string) {
	m := c.mon
	up, php := map[string]bool{}, map[string]appRes{}
	for _, u := range units {
		if name, ok := strings.CutPrefix(u.Key, "app:"); ok && !strings.Contains(name, ":") {
			if u.State == "running" || u.State == "failed" || u.State == "starting" || u.Wanted {
				up[name] = u.State == "running"
			}
		}
	}
	for _, u := range units {
		name, ok := strings.CutPrefix(u.Key, "svc:php:")
		if !ok {
			continue
		}
		st := states[phprt.UnitName(name)]
		php[name] = unitCost(m.phpCPU, name, st, now)
	}
	for k := range m.phpCPU {
		if _, ok := php[k]; !ok {
			delete(m.phpCPU, k)
		}
	}
	m.mu.Lock()
	m.appUp, m.phpRes = up, php
	m.mu.Unlock()
}

// unitCost is what a unit used since the check before, which seen keeps.
func unitCost(seen map[string][]tick, name string, st map[string]string, now time.Time) appRes {
	res := appRes{cpuPct: -1}
	if n, err := strconv.ParseInt(st["CPUUsageNSec"], 10, 64); err == nil && n >= 0 && n < 1<<60 {
		h := keep(append(seen[name], tick{now, n}), tickAt, now)
		if len(h) > 1 {
			a, b := h[len(h)-2], h[len(h)-1]
			if d := b.t.Sub(a.t); d > 0 && b.n >= a.n {
				res.cpuPct = 100 * float64(b.n-a.n) / float64(d.Nanoseconds())
			}
		}
		seen[name] = h
	}
	if n, err := strconv.ParseInt(st["MemoryCurrent"], 10, 64); err == nil && n > 0 && n < 1<<60 {
		res.memMB = float64(n) / (1 << 20)
	}
	return res
}

// noteServices keeps what the services every website shares used.
func (c *Core) noteServices(now time.Time, units []watchedUnit, states map[string]map[string]string) {
	m := c.mon
	out := map[string]appRes{}
	for _, u := range units {
		name, ok := strings.CutPrefix(u.key, "svc:")
		if _, shared := serviceNames[name]; ok && shared && unitState(states[u.unit]) == "running" {
			out[name] = unitCost(m.svcCPU, name, states[u.unit], now)
		}
	}
	m.mu.Lock()
	m.svcRes = out
	m.mu.Unlock()
}

var serviceNames = map[string]string{"mariadb": "MariaDB", "redis": "Redis", "nginx": "Nginx"}

// storeWatch writes the minutes that ended since the last time. The websites'
// logs are read every fifteen seconds, so the minute just over waits.
func (c *Core) storeWatch(ctx context.Context, now time.Time) {
	w := &c.watch
	upTo := now.Unix()/60 - 2
	if w.last == 0 {
		var at int64
		_ = c.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(t), 0) FROM watch_points WHERE step = 60").Scan(&at)
		w.last = max(at/60, upTo-60)
	}
	if upTo <= w.last {
		return
	}
	sites, err := c.allSites(ctx)
	if err != nil {
		return
	}
	projects, err := c.allProjects(ctx)
	if err != nil {
		return
	}
	c.mon.mu.Lock()
	app, php, up, svc := c.mon.appRes, c.mon.phpRes, c.mon.appUp, c.mon.svcRes
	apps := make(map[string]appRes, len(app))
	for k, v := range app {
		apps[k] = v
	}
	c.mon.mu.Unlock()
	resting := c.maintained(ctx, now)

	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		c.log.Warn("history of websites and projects not kept", "err", err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	put := func(kind int, name string, at int64, req, s4, s5 int, bytes int64, ms float64, timed int, res appRes) error {
		for _, step := range []int64{60, watchCoarse} {
			if _, err := tx.ExecContext(ctx, `
INSERT INTO watch_points(step, t, kind, name, n, req, s4, s5, bytes, ms, timed, cpu, mem) VALUES(?1, ?2, ?3, ?4, 1, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12)
ON CONFLICT(step, t, kind, name) DO UPDATE SET
  cpu = CASE WHEN excluded.cpu < 0 THEN cpu WHEN cpu < 0 THEN excluded.cpu ELSE (cpu * n + excluded.cpu) / (n + 1) END,
  mem = CASE WHEN excluded.mem < 0 THEN mem WHEN mem < 0 THEN excluded.mem ELSE (mem * n + excluded.mem) / (n + 1) END,
  n = n + 1, req = req + excluded.req, s4 = s4 + excluded.s4, s5 = s5 + excluded.s5,
  bytes = bytes + excluded.bytes, ms = ms + excluded.ms, timed = timed + excluded.timed`,
				step, at*60/step*step, kind, name, req, s4, s5, bytes, ms, timed, res.cpuPct, res.memMB); err != nil {
				return err
			}
		}
		return nil
	}
	day := dayOf(now)
	seen := func(kind int, name string, up bool) error {
		down := 0
		if !up {
			down = 1
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO watch_days(kind, name, day, minutes, down) VALUES(?1, ?2, ?3, 1, ?4)
ON CONFLICT(kind, name, day) DO UPDATE SET minutes = minutes + 1, down = down + ?4`, kind, name, day, down)
		return err
	}
	err = func() error {
		for _, r := range sites {
			name := r.s.Name
			res, isPHP := php[name]
			if !isPHP {
				res = appRes{cpuPct: -1, memMB: -1}
			}
			kept := false
			for _, x := range c.traffic.Minutes(name, w.last, upTo) {
				use := appRes{cpuPct: -1, memMB: -1}
				if x.At == upTo {
					use, kept = res, true
				}
				if err := put(watchSite, name, x.At, x.Req, x.S4, x.S5, x.Bytes, x.Dur*1000, x.Timed, use); err != nil {
					return err
				}
			}
			if isPHP && !kept {
				if err := put(watchSite, name, upTo, 0, 0, 0, 0, 0, 0, res); err != nil {
					return err
				}
			}
			if c.sitePaused(ctx, name) > 0 || resting("site:"+name) > 0 {
				continue
			}
			if up, known := c.sites.up(name); known {
				if err := seen(watchSite, name, up); err != nil {
					return err
				}
			}
		}
		for _, p := range projects {
			name := p.s.Name
			running, counted := up[name]
			if res, ok := apps[name]; ok && running {
				if err := put(watchProject, name, upTo, 0, 0, 0, 0, 0, 0, res); err != nil {
					return err
				}
			}
			if counted && resting("project:"+name) == 0 {
				if err := seen(watchProject, name, running); err != nil {
					return err
				}
			}
		}
		for name, res := range svc {
			if err := put(watchService, name, upTo, 0, 0, 0, 0, 0, 0, res); err != nil {
				return err
			}
		}
		return tx.Commit()
	}()
	if err != nil {
		if ctx.Err() == nil {
			c.log.Warn("history of websites and projects not kept", "err", err)
		}
		return
	}
	w.last = upTo
	c.watchSince(ctx, now)
}

// sinceOf is watchSince for those who only read.
func (c *Core) sinceOf(ctx context.Context) int64 {
	s, _, _ := c.db.Setting(ctx, store.KeyWatchSince)
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// watchSince is when the history began, noted the first time something was
// stored: before it, no requests means "not known", not "none".
func (c *Core) watchSince(ctx context.Context, now time.Time) {
	if c.watch.since > 0 {
		return
	}
	if s, _, _ := c.db.Setting(ctx, store.KeyWatchSince); s != "" {
		c.watch.since, _ = strconv.ParseInt(s, 10, 64)
		return
	}
	if err := c.db.SetSetting(ctx, store.KeyWatchSince, strconv.FormatInt(now.Unix(), 10)); err == nil {
		c.watch.since = now.Unix()
	}
}

// dropWatch forgets the history of a website or project that is deleted.
func (c *Core) dropWatch(ctx context.Context, kind int, name string) {
	for _, t := range []string{"watch_points", "watch_days"} {
		if _, err := c.db.ExecContext(ctx, "DELETE FROM "+t+" WHERE kind = ? AND name = ?", kind, name); err != nil {
			c.log.Warn("history not deleted", "table", t, "name", name, "err", err)
		}
	}
	c.planForget(ctx, kind, name)
}

// ---- the board ----

// boardRanges: how far back, the seconds of a point, and which rows it is
// made of.
var boardRanges = map[string][3]int64{
	"1h":  {3600, 60, 60},
	"24h": {86400, 300, 60},
	"7d":  {7 * 86400, 3600, watchCoarse},
	"30d": {30 * 86400, 4 * 3600, watchCoarse},
}

func (c *Core) board(ctx context.Context, _ *rpc.Call, req *rpc.BoardReq) (*rpc.Board, error) {
	r := req.Range
	if r == "" {
		r = "24h"
	}
	spec, ok := boardRanges[r]
	if !ok {
		return nil, rpc.Invalid("Khoảng thời gian phải là 1h, 24h, 7d hoặc 30d")
	}
	out, err := c.boardSeries(ctx, r, spec)
	if err != nil {
		return nil, err
	}
	if out.Items, err = c.boardItems(ctx); err != nil {
		return nil, err
	}
	var n, s5 float64
	var ms, timed float64
	for _, st := range c.traffic.Summary(boardRecent) {
		n, s5 = n+float64(st.Req), s5+float64(st.S5)
		if st.AvgDur >= 0 {
			ms, timed = ms+st.AvgDur*1000*float64(st.Req), timed+float64(st.Req)
		}
	}
	perMin, errPct := n/boardRecent, 0.0
	if n > 0 {
		errPct = 100 * s5 / n
	}
	out.Now.Req, out.Now.Err = r1(perMin), r1(errPct)
	if timed > 0 {
		out.Now.MS = r1(ms / timed)
	}
	if out.Events, err = c.watchEvents(ctx, eventFilter{since: c.now().Unix() - spec[0]}); err != nil {
		return nil, err
	}
	return &out, nil
}

func r1(v float64) *float64 {
	v = math.Round(v*10) / 10
	return &v
}

// boardSeries reads the lines of the charts; they change once a minute.
func (c *Core) boardSeries(ctx context.Context, name string, spec [3]int64) (rpc.Board, error) {
	now := c.now().Unix()
	w := &c.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	if s, ok := w.series[name]; ok && s.at == now/60 {
		return s.b, nil
	}
	span, step, from := spec[0], spec[1], spec[2]
	since := c.sinceOf(ctx)
	first := (now - span) / step * step
	n := int((now-first)/step) + 1
	b := rpc.Board{StepSec: int(step), T: make([]int64, n), Since: since}
	for i := range b.T {
		b.T[i] = first + int64(i)*step
	}
	series := func() []*float64 { return make([]*float64, n) }
	b.Req, b.Err, b.MS, b.CPU, b.Mem, b.Disk = series(), series(), series(), series(), series(), series()

	// The minutes the panel was running say how many a point is made of.
	minutes := make([]float64, n)
	rows, err := c.db.QueryContext(ctx, "SELECT (t / ?1) * ?1 AS b, COUNT(*), AVG(cpu), AVG(mem), MAX(disk) FROM metrics WHERE t >= ?2 GROUP BY b", step, first)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var t int64
		var k, cpu, mem, disk float64
		if err := rows.Scan(&t, &k, &cpu, &mem, &disk); err != nil {
			rows.Close()
			return b, err
		}
		if i := int((t - first) / step); i >= 0 && i < n {
			minutes[i], b.CPU[i], b.Mem[i], b.Disk[i] = k, r1(cpu), r1(mem), r1(disk)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return b, err
	}
	for i, k := range minutes {
		// The last minutes are not stored yet: no point rather than a fall to zero.
		if k > 0 && since > 0 && b.T[i]+step > since && b.T[i] < now-180 {
			b.Req[i], b.Err[i] = r1(0), r1(0)
		}
	}
	rows, err = c.db.QueryContext(ctx, `SELECT (t / ?1) * ?1 AS b, SUM(req), SUM(s5), SUM(ms), SUM(timed) FROM watch_points
WHERE step = ?3 AND t >= ?2 AND kind = 0 GROUP BY b`, step, first, from)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var t int64
		var req, s5, ms, timed float64
		if err := rows.Scan(&t, &req, &s5, &ms, &timed); err != nil {
			return b, err
		}
		i := int((t - first) / step)
		if i < 0 || i >= n || req == 0 {
			continue
		}
		// The point being filled counts only the minutes already stored.
		k := min(max(minutes[i], 1), float64(step/60), max(float64(now/60-1-b.T[i]/60), 1))
		b.Req[i], b.Err[i] = r1(req/k), r1(100*s5/req)
		if timed > 0 {
			b.MS[i] = r1(ms / timed)
		}
	}
	if err := rows.Err(); err != nil {
		return b, err
	}
	b.Before = c.boardBefore(ctx, now-86400, since)
	if w.series == nil {
		w.series = map[string]boardSeries{}
	}
	w.series[name] = boardSeries{now / 60, b}
	return b, nil
}

// boardBefore is the hour around the same time a day ago.
func (c *Core) boardBefore(ctx context.Context, at, since int64) (f rpc.BoardFigures) {
	from, to := at-1800, at+1800
	var k int
	var cpu, mem, disk float64
	if c.db.QueryRowContext(ctx, "SELECT COUNT(*), COALESCE(AVG(cpu), 0), COALESCE(AVG(mem), 0), COALESCE(MAX(disk), 0) FROM metrics WHERE t >= ? AND t < ?", from, to).
		Scan(&k, &cpu, &mem, &disk) != nil || k == 0 {
		return f
	}
	f.CPU, f.Mem, f.Disk = r1(cpu), r1(mem), r1(disk)
	if since == 0 || since > from {
		return f
	}
	var req, s5, ms, timed float64
	if c.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(req), 0), COALESCE(SUM(s5), 0), COALESCE(SUM(ms), 0), COALESCE(SUM(timed), 0)
FROM watch_points WHERE step = 60 AND t >= ? AND t < ? AND kind = 0`, from, to).Scan(&req, &s5, &ms, &timed) != nil {
		return f
	}
	f.Req, f.Err = r1(req/float64(k)), r1(0)
	if req > 0 {
		f.Err = r1(100 * s5 / req)
	}
	if timed > 0 {
		f.MS = r1(ms / timed)
	}
	return f
}

func (c *Core) boardItems(ctx context.Context) ([]rpc.BoardItem, error) {
	sites, err := c.allSites(ctx)
	if err != nil {
		return nil, err
	}
	projects, err := c.allProjects(ctx)
	if err != nil {
		return nil, err
	}
	today := dayOf(c.now())
	type key struct {
		kind int
		name string
	}
	days := map[key][]float64{}
	total := map[key][2]float64{} // minutes, down
	rows, err := c.db.QueryContext(ctx, "SELECT kind, name, day, minutes, down FROM watch_days WHERE day > ?", today-boardDays)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k key
		var day int64
		var minutes, down float64
		if rows.Scan(&k.kind, &k.name, &day, &minutes, &down) != nil || minutes == 0 {
			continue
		}
		d := days[k]
		if d == nil {
			d = slices.Repeat([]float64{-1}, boardDays)
			days[k] = d
		}
		if i := boardDays - 1 - int(today-day); i >= 0 && i < boardDays {
			d[i] = upPct(minutes, down)
		}
		t := total[k]
		total[k] = [2]float64{t[0] + minutes, t[1] + down}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	history := func(it *rpc.BoardItem, k key) {
		it.Up = -1
		if it.Days = days[k]; it.Days == nil {
			it.Days = slices.Repeat([]float64{-1}, boardDays)
		} else {
			it.Up = upPct(total[k][0], total[k][1])
		}
	}

	c.mon.mu.Lock()
	last := c.mon.last
	app, php, appUp := map[string]appRes{}, c.mon.phpRes, c.mon.appUp
	for k, v := range c.mon.appRes {
		app[k] = v
	}
	c.mon.mu.Unlock()
	// The problems say which page they belong to.
	level, problem := map[string]string{}, map[string]string{}
	if last != nil {
		now := c.now().Unix()
		for _, ch := range last.Checks {
			if !health.Problem(ch.Level) || ch.Ignored && (ch.IgnoredUntil == 0 || ch.IgnoredUntil > now) {
				continue
			}
			link := ch.Link
			if s, ok := strings.CutPrefix(link, "/health/traffic?site="); ok {
				link = "/websites/" + s
			}
			if level[link] == "" || health.Worse(ch.Level, level[link]) {
				level[link], problem[link] = ch.Level, ch.Title
			}
		}
	}
	resting := c.maintained(ctx, c.now())
	sum := c.traffic.Summary(boardRecent)
	out := make([]rpc.BoardItem, 0, len(sites)+len(projects))
	domains := map[string][]string{}
	for _, r := range sites {
		name := r.s.Name
		it := rpc.BoardItem{Kind: "site", Name: name, Title: name, Type: r.s.Kind, Project: r.s.Project, Domains: []string{}, State: "ok", MS: -1, CPU: -1}
		if len(r.s.Domains) > 0 {
			it.Title = r.s.Domains[0]
		}
		if r.s.Project != "" && c.siteDetached(ctx, name) == 0 {
			domains[r.s.Project] = append(domains[r.s.Project], it.Title)
		}
		history(&it, key{watchSite, name})
		if st, ok := sum[name]; ok && st.Req > 0 {
			it.Req = *r1(float64(st.Req) / boardRecent)
			it.Err = *r1(100 * float64(st.S5) / float64(st.Req))
			if st.AvgDur >= 0 {
				it.MS = int(math.Round(st.AvgDur * 1000))
			}
		}
		if res, ok := php[name]; ok {
			it.CPU, it.MemMB = math.Round(res.cpuPct*10)/10, math.Round(res.memMB)
		}
		link := "/websites/" + name
		_, known := c.sites.up(name)
		switch {
		case c.sitePaused(ctx, name) > 0:
			it.State = "paused"
		case level[link] != "":
			it.State, it.Problem = level[link], problem[link]
		case !known:
			it.State = "unknown"
		}
		it.Maint = resting("site:" + name)
		out = append(out, it)
	}
	for _, p := range projects {
		name := p.s.Name
		runtime := p.s.Runtime
		if runtime == goapp.RuntimeGo {
			runtime = "go"
		}
		it := rpc.BoardItem{Kind: "project", Name: name, Title: name, Type: runtime, Domains: domains[name], State: "ok",
			Req: -1, MS: -1, CPU: -1, MemMax: p.s.MemoryMaxMB}
		if it.Domains == nil {
			it.Domains = []string{}
		}
		history(&it, key{watchProject, name})
		running, counted := appUp[name]
		if res, ok := app[name]; ok && running {
			it.CPU, it.MemMB = math.Round(res.cpuPct*10)/10, math.Round(res.memMB)
		}
		link := "/projects/" + name
		switch {
		case level[link] != "":
			it.State, it.Problem = level[link], problem[link]
		case !counted:
			it.State = "stopped"
		}
		it.Maint = resting("project:" + name)
		out = append(out, it)
	}
	return out, nil
}

// upPct is rounded down, so a short outage never reads as 100 %.
func upPct(minutes, down float64) float64 {
	return math.Floor(10000*(minutes-down)/minutes) / 100
}

// boardActions are what the administrator did that may explain a change in
// the charts.
var boardActions = []string{
	"project.create", "project.update", "project.copies", "project.start", "project.stop", "project.restart", "project.delete", "project.free_port",
	"site.create", "site.update", "site.delete", "site.nginx", "site.ssl", "site.pause", "site.resume", "site.detach", "site.attach",
	"site.rate_limit", "site.cloudflare", "site.api", "site.guard", "site.attack", "site.cache_purge", "site.php_restart",
	"service.install", "service.uninstall", "service.upgrade", "service.start", "service.stop", "service.restart",
	"nginx.config", "mariadb.config", "mariadb.tune", "mariadb.restore", "mariadb.import", "mariadb.index", "mariadb.backup",
	"redis.config", "redis.settings", "redis.flush", "php.config", "firewall.ban", "firewall.apply",
	"system.upgrade", "system.reboot", "system.swap", "panel.update",
}

// sharedActions touch every website and project.
var sharedActions = []string{
	"service.upgrade", "service.start", "service.stop", "service.restart",
	"nginx.config", "mariadb.config", "mariadb.tune", "mariadb.restore", "mariadb.import", "mariadb.index",
	"redis.config", "redis.settings", "redis.flush", "php.config", "firewall.apply",
	"system.upgrade", "system.reboot", "system.swap", "panel.update",
}

// eventFilter: when, and (with only) about which websites and projects; what
// touches all of them counts too.
type eventFilter struct {
	since, until    int64 // until 0 = now
	only            bool
	sites, projects []string
	quiet           bool // what was done only, no problems
}

func marks(n int) string { return strings.TrimSuffix(strings.Repeat("?, ", n), ", ") }

func anys(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// incidentsOf picks the incidents about some websites and projects.
func incidentsOf(sites, projects []string) (string, []any) {
	var links, keys []string
	for _, s := range sites {
		links = append(links, "/websites/"+s, "/health/traffic?site="+s)
		// those from before the link was kept
		keys = append(keys, "web:down:"+s, "traffic:"+s, "ssl:"+s, "svc:php:"+s, "sec:php:"+s, "web:cloudflare:"+s)
	}
	for _, p := range projects {
		links = append(links, "/projects/"+p)
		keys = append(keys, "app:"+p, "sec:app:"+p)
	}
	return "(link IN (" + marks(len(links)) + ") OR key IN (" + marks(len(keys)) + "))", append(anys(links), anys(keys)...)
}

func (c *Core) watchEvents(ctx context.Context, f eventFilter) ([]rpc.BoardEvent, error) {
	out := []rpc.BoardEvent{}
	until := f.until
	if until == 0 {
		until = c.now().Unix() + 60
	}
	args := append([]any{f.since, until}, anys(boardActions)...)
	q := "SELECT ts, action, target, detail, actor FROM audit WHERE ts >= ? AND ts < ? AND ok = 1 AND action IN (" + marks(len(boardActions)) + ")"
	if f.only {
		q += " AND (action IN (" + marks(len(sharedActions)) + ")"
		args = append(args, anys(sharedActions)...)
		if len(f.sites) > 0 {
			// one name, several ("a, b"), or a name and a path of it
			for _, s := range f.sites {
				q += " OR (action LIKE 'site.%' AND (instr(', ' || target || ',', ', ' || ? || ',') > 0 OR instr(target, ? || ' /') = 1))"
				args = append(args, s, s)
			}
		}
		if len(f.projects) > 0 {
			q += " OR (action LIKE 'project.%' AND target IN (" + marks(len(f.projects)) + "))"
			args = append(args, anys(f.projects)...)
		}
		q += ")"
	}
	rows, err := c.db.QueryContext(ctx, q+" ORDER BY ts DESC LIMIT "+strconv.Itoa(boardEvents), args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		e := rpc.BoardEvent{Kind: "audit"}
		if err := rows.Scan(&e.T, &e.Action, &e.Target, &e.Detail, &e.Actor); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil || f.quiet {
		return out, err
	}
	q, args = "SELECT id, level, place, title, started, ended FROM incidents WHERE (started >= ? OR ended >= ?) AND started < ?", []any{f.since, f.since, until}
	if f.only {
		cond, more := incidentsOf(f.sites, f.projects)
		q, args = q+" AND "+cond, append(args, more...)
	}
	rows, err = c.db.QueryContext(ctx, q+" ORDER BY id DESC LIMIT "+strconv.Itoa(boardEvents), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var level, place, title string
		var id, started, ended int64
		if err := rows.Scan(&id, &level, &place, &title, &started, &ended); err != nil {
			return nil, err
		}
		if started >= f.since {
			out = append(out, rpc.BoardEvent{T: started, Kind: "problem", Target: place, Detail: title, Level: level, ID: id})
		}
		if ended >= f.since && ended < until {
			out = append(out, rpc.BoardEvent{T: ended, Kind: "solved", Target: place, Detail: title, Level: level, ID: id})
		}
	}
	slices.SortStableFunc(out, func(a, b rpc.BoardEvent) int { return int(b.T - a.T) })
	if len(out) > boardEvents {
		out = out[:boardEvents]
	}
	return out, rows.Err()
}
