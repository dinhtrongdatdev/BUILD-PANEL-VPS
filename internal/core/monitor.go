package core

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"vpanel/internal/goapp"
	"vpanel/internal/health"
	"vpanel/internal/mariadb"
	"vpanel/internal/nginx"
	"vpanel/internal/phprt"
	"vpanel/internal/rpc"
	"vpanel/internal/tail"
)

// One website or project at a time, who used the server when, and what
// surrounds an incident. All of it is read from what watch.go keeps.

const (
	incidentBefore  = int64(40 * 60) // the charts of an incident begin this long before it
	incidentAfter   = int64(10 * 60)
	incidentChanges = int64(3600) // what was changed this long before it may be the cause
	incidentLogMax  = 200
	usageMax        = 60
)

// watchLines says which lines to read: n points of step seconds from first
// on. Requests are those of sites (nil = none, with every = all); CPU and
// memory those of one kind and name ("" = none).
type watchLines struct {
	first, step int64
	n           int
	every       bool
	sites       []string
	kind        int
	name        string
}

// rowsStep picks what is still kept of a time: a minute's rows, or those of
// a quarter of an hour.
func (c *Core) rowsStep(from, step int64) int64 {
	if step < watchCoarse && from >= c.now().Unix()-watchFine {
		return 60
	}
	return watchCoarse
}

func (c *Core) readLines(ctx context.Context, l watchLines) (s rpc.WatchSeries, hostCPU, hostMem []*float64, err error) {
	now := c.now().Unix()
	since := c.sinceOf(ctx)
	line := func() []*float64 { return make([]*float64, l.n) }
	s = rpc.WatchSeries{StepSec: int(l.step), T: make([]int64, l.n), Req: line(), Err4: line(), Err5: line(), MS: line(), CPU: line(), Mem: line()}
	hostCPU, hostMem = line(), line()
	for i := range s.T {
		s.T[i] = l.first + int64(i)*l.step
	}
	end := l.first + int64(l.n)*l.step
	at := func(t int64) int {
		if i := int((t - l.first) / l.step); t >= l.first && i < l.n {
			return i
		}
		return -1
	}
	// The minutes the panel was running say how many a point is made of.
	minutes := make([]float64, l.n)
	rows, err := c.db.QueryContext(ctx, "SELECT (t / ?1) * ?1 AS b, COUNT(*), AVG(cpu), AVG(mem) FROM metrics WHERE t >= ?2 AND t < ?3 GROUP BY b", l.step, l.first, end)
	if err != nil {
		return
	}
	for rows.Next() {
		var t int64
		var k, cpu, mem float64
		if err = rows.Scan(&t, &k, &cpu, &mem); err != nil {
			rows.Close()
			return
		}
		if i := at(t); i >= 0 {
			minutes[i], hostCPU[i], hostMem[i] = k, r1(cpu), r1(mem)
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return
	}
	from := c.rowsStep(l.first, l.step)
	if l.every || len(l.sites) > 0 {
		for i, k := range minutes {
			// The last minutes are not stored yet: no point rather than a fall to zero.
			if k > 0 && since > 0 && s.T[i]+l.step > since && s.T[i] < now-180 {
				s.Req[i], s.Err4[i], s.Err5[i] = r1(0), r1(0), r1(0)
			}
		}
		q := "SELECT (t / ?) * ? AS b, SUM(req), SUM(s4), SUM(s5), SUM(ms), SUM(timed) FROM watch_points WHERE step = ? AND t >= ? AND t < ? AND kind = 0"
		args := []any{l.step, l.step, from, l.first, end}
		if !l.every {
			q, args = q+" AND name IN ("+marks(len(l.sites))+")", append(args, anys(l.sites)...)
		}
		if rows, err = c.db.QueryContext(ctx, q+" GROUP BY b", args...); err != nil {
			return
		}
		for rows.Next() {
			var t int64
			var req, s4, s5, ms, timed float64
			if err = rows.Scan(&t, &req, &s4, &s5, &ms, &timed); err != nil {
				rows.Close()
				return
			}
			i := at(t)
			if i < 0 || req == 0 {
				continue
			}
			// The point being filled counts only the minutes already stored.
			k := min(max(minutes[i], 1), float64(l.step/60), max(float64(now/60-1-s.T[i]/60), 1))
			s.Req[i], s.Err4[i], s.Err5[i] = r1(req/k), r1(100*s4/req), r1(100*s5/req)
			if timed > 0 {
				s.MS[i] = r1(ms / timed)
			}
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return
		}
	}
	if l.name == "" {
		return
	}
	rows, err = c.db.QueryContext(ctx, `SELECT (t / ?1) * ?1 AS b,
  SUM(CASE WHEN cpu >= 0 THEN cpu * n END) / SUM(CASE WHEN cpu >= 0 THEN n END),
  SUM(CASE WHEN mem > 0 THEN mem * n END) / SUM(CASE WHEN mem > 0 THEN n END)
FROM watch_points WHERE step = ?2 AND t >= ?3 AND t < ?4 AND kind = ?5 AND name = ?6 GROUP BY b`, l.step, from, l.first, end, l.kind, l.name)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var t int64
		var cpu, mem sql.NullFloat64
		if err = rows.Scan(&t, &cpu, &mem); err != nil {
			return
		}
		if i := at(t); i >= 0 {
			if cpu.Valid {
				s.CPU[i] = r1(cpu.Float64)
			}
			if mem.Valid {
				s.Mem[i] = r1(mem.Float64)
			}
		}
	}
	err = rows.Err()
	return
}

// about is a website or project with what belongs to it.
type about struct {
	kind, name string
	sites      []string // names
	domains    []string // the first one of each of them
	project    string
	useKind    int
	use        string // whose CPU and memory; "" = nobody's
	memMax     int
}

func domainOf(s rpc.SiteSettings) string {
	if len(s.Domains) > 0 {
		return s.Domains[0]
	}
	return s.Name
}

// aboutOf finds a website or project; nil when there is none (any more).
func (c *Core) aboutOf(ctx context.Context, kind, name string) (*about, error) {
	sites, err := c.allSites(ctx)
	if err != nil {
		return nil, err
	}
	a := &about{kind: kind, name: name}
	limit := func(project string) bool {
		s, _, err := c.loadProject(ctx, project)
		if err == nil {
			a.project, a.useKind, a.use = project, watchProject, project
			a.memMax = s.MemoryMaxMB * len(goapp.Units(s))
		}
		return err == nil
	}
	switch kind {
	case "site":
		for _, r := range sites {
			if r.s.Name != name {
				continue
			}
			a.sites, a.domains = []string{name}, []string{domainOf(r.s)}
			switch {
			case r.s.Project != "":
				limit(r.s.Project)
			case r.s.Kind == nginx.KindPHP:
				a.useKind, a.use = watchSite, name
			}
			return a, nil
		}
	case "project":
		if !limit(name) {
			return nil, nil
		}
		for _, r := range sites {
			if r.s.Project == name && c.siteDetached(ctx, r.s.Name) == 0 {
				a.sites, a.domains = append(a.sites, r.s.Name), append(a.domains, domainOf(r.s))
			}
		}
		return a, nil
	}
	return nil, nil
}

func (a *about) filter(since, until int64, quiet bool) eventFilter {
	f := eventFilter{since: since, until: until, only: true, sites: a.sites, quiet: quiet}
	if a.project != "" {
		f.projects = []string{a.project}
	}
	return f
}

func (c *Core) watchItem(ctx context.Context, _ *rpc.Call, req *rpc.WatchItemReq) (*rpc.WatchItem, error) {
	if req.Range == "" {
		req.Range = "24h"
	}
	spec, ok := boardRanges[req.Range]
	if !ok {
		return nil, rpc.Invalid("Khoảng thời gian phải là 1h, 24h, 7d hoặc 30d")
	}
	a, err := c.aboutOf(ctx, req.Kind, req.Name)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, rpc.NewError(http.StatusNotFound, "not_found", "Không có website hoặc project này")
	}
	now := c.now().Unix()
	span, step := spec[0], spec[1]
	first := (now - span) / step * step
	out := &rpc.WatchItem{HasUse: a.use != "", MemMax: a.memMax}
	if a.useKind == watchProject && a.kind == "site" {
		out.UsedBy = a.use
	}
	if out.WatchSeries, _, _, err = c.readLines(ctx, watchLines{first: first, step: step, n: int((now-first)/step) + 1, sites: a.sites, kind: a.useKind, name: a.use}); err != nil {
		return nil, err
	}
	out.Since = c.sinceOf(ctx)
	items, err := c.boardItems(ctx)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		if it.Kind == a.kind && it.Name == a.name {
			out.Item = it
		}
	}
	kind := watchSite
	if a.kind == "project" {
		kind = watchProject
	}
	today := dayOf(c.now())
	for _, days := range []int{1, 7, 30} {
		u := rpc.WatchUp{Days: days, Up: -1}
		var minutes, down float64
		if err := c.db.QueryRowContext(ctx, "SELECT COALESCE(SUM(minutes), 0), COALESCE(SUM(down), 0) FROM watch_days WHERE kind = ? AND name = ? AND day > ?",
			kind, a.name, today-int64(days)).Scan(&minutes, &down); err != nil {
			return nil, err
		}
		if minutes > 0 {
			u.Up, u.Down = upPct(minutes, down), int(down)
		}
		out.Uptime = append(out.Uptime, u)
	}
	if out.Events, err = c.watchEvents(ctx, a.filter(now-span, 0, false)); err != nil {
		return nil, err
	}
	var projects []string
	if a.project != "" {
		projects = []string{a.project}
	}
	cond, args := incidentsOf(a.sites, projects)
	rows, err := c.db.QueryContext(ctx, "SELECT id, key, level, place, title, value, started, ended FROM incidents WHERE (ended = 0 OR ended >= ?) AND "+cond+
		" ORDER BY id DESC LIMIT 20", append([]any{now - 30*86400}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out.Incidents = []rpc.Incident{}
	for rows.Next() {
		var x rpc.Incident
		if err := rows.Scan(&x.ID, &x.Key, &x.Level, &x.Where, &x.Title, &x.Value, &x.Started, &x.Ended); err != nil {
			return nil, err
		}
		out.Incidents = append(out.Incidents, x)
	}
	return out, rows.Err()
}

// ---- who used the server ----

func (c *Core) watchUsage(ctx context.Context, _ *rpc.Call, req *rpc.WatchUsageReq) (*rpc.WatchUsage, error) {
	now := c.now().Unix()
	to := min(req.To, now)
	if req.From <= 0 || req.From >= to || to-req.From > 31*86400 {
		return nil, rpc.Invalid("Chọn một khoảng thời gian trong 30 ngày gần đây")
	}
	u, err := c.usage(ctx, req.From, to)
	return &u, err
}

func (c *Core) usage(ctx context.Context, from, to int64) (rpc.WatchUsage, error) {
	step := c.rowsStep(from, 60)
	from = from / step * step
	to = max((to+step-1)/step*step, from+step)
	c.mu.RLock()
	u := rpc.WatchUsage{From: from, To: to, Cores: max(c.hw.Cores, 1), Items: []rpc.WatchUser{}}
	c.mu.RUnlock()
	u.Since = c.sinceOf(ctx)
	var minutes float64
	var cpu, mem, load sql.NullFloat64
	if err := c.db.QueryRowContext(ctx, "SELECT COUNT(*), AVG(cpu), AVG(mem), AVG(load) FROM metrics WHERE t >= ? AND t < ?", from, to).
		Scan(&minutes, &cpu, &mem, &load); err != nil {
		return u, err
	}
	if minutes > 0 {
		u.CPU, u.Mem, u.Load = r1(cpu.Float64), r1(mem.Float64), r1(load.Float64)
	}
	sites, err := c.allSites(ctx)
	if err != nil {
		return u, err
	}
	projects, err := c.allProjects(ctx)
	if err != nil {
		return u, err
	}
	known := map[string]rpc.WatchUser{}
	domains := map[string][]string{}
	for _, r := range sites {
		known["0:"+r.s.Name] = rpc.WatchUser{Kind: "site", Name: r.s.Name, Title: domainOf(r.s), Type: r.s.Kind, Project: r.s.Project}
		if r.s.Project != "" && c.siteDetached(ctx, r.s.Name) == 0 {
			domains[r.s.Project] = append(domains[r.s.Project], domainOf(r.s))
		}
	}
	for _, p := range projects {
		t := p.s.Runtime
		if t == goapp.RuntimeGo {
			t = "go"
		}
		known["1:"+p.s.Name] = rpc.WatchUser{Kind: "project", Name: p.s.Name, Title: p.s.Name, Type: t, Domains: domains[p.s.Name]}
	}
	for k, title := range serviceNames {
		known["2:"+k] = rpc.WatchUser{Kind: "service", Name: k, Title: title}
	}
	rows, err := c.db.QueryContext(ctx, `SELECT kind, name, SUM(n), SUM(req), SUM(s5), SUM(ms), SUM(timed),
  SUM(CASE WHEN cpu >= 0 THEN cpu * n ELSE 0 END), SUM(CASE WHEN cpu >= 0 THEN n ELSE 0 END), MAX(cpu),
  COALESCE(SUM(CASE WHEN mem > 0 THEN mem * n END) / SUM(CASE WHEN mem > 0 THEN n END), 0)
FROM watch_points WHERE step = ? AND t >= ? AND t < ? GROUP BY kind, name`, step, from, to)
	if err != nil {
		return u, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind int
		var name string
		var n, req, s5, ms, timed, cpu, cpuN, cpuMax, mem float64
		if err := rows.Scan(&kind, &name, &n, &req, &s5, &ms, &timed, &cpu, &cpuN, &cpuMax, &mem); err != nil {
			return u, err
		}
		w, ok := known[strconv.Itoa(kind)+":"+name]
		if !ok {
			continue
		}
		if w.Domains == nil {
			w.Domains = []string{}
		}
		w.MS, w.CPU, w.MemMB = -1, -1, math.Round(mem)
		w.Req = *r1(req / max(minutes, 1))
		if req > 0 {
			w.Err = *r1(100 * s5 / req)
		}
		if timed > 0 {
			w.MS, w.WorkSec = int(math.Round(ms/timed)), int(math.Round(ms/1000))
		}
		if cpuN > 0 {
			// over the whole time, also what it was not running of it
			w.CPU, w.CPUMax = *r1(cpu / max(minutes, cpuN)), *r1(cpuMax)
		}
		if req > 0 || w.CPU > 0 || w.MemMB > 0 {
			u.Items = append(u.Items, w)
		}
	}
	slices.SortFunc(u.Items, func(a, b rpc.WatchUser) int {
		if a.CPU != b.CPU {
			return int(math.Copysign(1, b.CPU-a.CPU))
		}
		if a.WorkSec != b.WorkSec {
			return b.WorkSec - a.WorkSec
		}
		return strings.Compare(a.Kind+a.Name, b.Kind+b.Name)
	})
	if len(u.Items) > usageMax {
		// The websites served by a project have no CPU of their own; the
		// busiest of them are looked for too.
		byWork := slices.Clone(u.Items)
		slices.SortStableFunc(byWork, func(a, b rpc.WatchUser) int { return b.WorkSec - a.WorkSec })
		top := map[string]bool{}
		for _, w := range byWork[:usageMax/3] {
			top[w.Kind+w.Name] = true
		}
		var kept []rpc.WatchUser
		for i, w := range u.Items {
			if i < usageMax*2/3 || top[w.Kind+w.Name] {
				kept = append(kept, w)
			}
		}
		u.Items = kept
	}
	return u, rows.Err()
}

// ---- one incident ----

// targetOf says which website or project an incident is about; "" = the
// server or a service.
func targetOf(link, key string) (kind, name string) {
	link, _, _ = strings.Cut(link, "#")
	for prefix, k := range map[string]string{"/websites/": "site", "/health/traffic?site=": "site", "/projects/": "project"} {
		if n, ok := strings.CutPrefix(link, prefix); ok && n != "" && !strings.ContainsAny(n, "/?") {
			return k, n
		}
	}
	if link != "" {
		return "", ""
	}
	for prefix, k := range map[string]string{"web:down:": "site", "web:cloudflare:": "site", "ssl:": "site", "sec:php:": "site", "svc:php:": "site", "traffic:": "site",
		"app:": "project", "sec:app:": "project"} {
		if n, ok := strings.CutPrefix(key, prefix); ok {
			n, _, _ = strings.Cut(n, ":")
			return k, n
		}
	}
	return "", ""
}

func (c *Core) loadIncident(ctx context.Context, id int64) (*rpc.IncidentDetail, error) {
	d := &rpc.IncidentDetail{}
	err := c.db.QueryRowContext(ctx, "SELECT id, key, level, place, title, value, started, ended, link, detail, hint, told FROM incidents WHERE id = ?", id).
		Scan(&d.ID, &d.Key, &d.Level, &d.Where, &d.Title, &d.Value, &d.Started, &d.Ended, &d.Link, &d.Detail, &d.Hint, &d.Told)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, rpc.NewError(http.StatusNotFound, "not_found", "Không còn sự cố này: nhật ký sự cố giữ 90 ngày")
	}
	return d, err
}

func (c *Core) incident(ctx context.Context, _ *rpc.Call, req *rpc.IncidentReq) (*rpc.IncidentDetail, error) {
	d, err := c.loadIncident(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	now := c.now().Unix()
	d.Resolved, d.Sites = d.Ended > 0, []string{}
	end := now
	if d.Resolved {
		end = d.Ended
	}
	kind, name := targetOf(d.Link, d.Key)
	var a *about
	if kind != "" {
		if a, err = c.aboutOf(ctx, kind, name); err != nil {
			return nil, err
		}
	}
	l := watchLines{every: true}
	events, changes := eventFilter{since: d.Started, until: end + 60}, eventFilter{since: d.Started - incidentChanges, until: d.Started + 60, quiet: true}
	if a != nil {
		d.Kind, d.Name, d.Project, d.MemMax = a.kind, a.name, a.project, a.memMax
		if len(a.domains) > 0 {
			d.Sites = a.domains
		}
		l.every, l.sites, l.kind, l.name = false, a.sites, a.useKind, a.use
		events, changes = a.filter(events.since, events.until, false), a.filter(changes.since, changes.until, true)
	} else if s, ok := strings.CutPrefix(d.Key, "svc:"); ok && serviceNames[s] != "" {
		l.kind, l.name = watchService, s
	}

	from, to := d.Started-incidentBefore, min(end+incidentAfter, now)
	l.step = 60
	for _, step := range []int64{300, 900, 3600, 4 * 3600} {
		if (to-from)/l.step > 300 {
			l.step = step
		}
	}
	if c.rowsStep(from, l.step) == watchCoarse {
		l.step = max(l.step, watchCoarse)
	}
	l.first = from / l.step * l.step
	l.n = int((to-l.first)/l.step) + 1
	if d.Series, d.HostCPU, d.HostMem, err = c.readLines(ctx, l); err != nil {
		return nil, err
	}
	if l.every || len(l.sites) > 0 {
		step := c.rowsStep(d.Started, 60)
		q, args := "SELECT COALESCE(SUM(s5), 0) FROM watch_points WHERE step = ? AND t >= ? AND t <= ? AND kind = 0", []any{step, d.Started / step * step, end}
		if !l.every {
			q, args = q+" AND name IN ("+marks(len(l.sites))+")", append(args, anys(l.sites)...)
		}
		if err := c.db.QueryRowContext(ctx, q, args...).Scan(&d.BadReq); err != nil {
			return nil, err
		}
	}
	if d.Changes, err = c.watchEvents(ctx, changes); err != nil {
		return nil, err
	}
	if d.Events, err = c.watchEvents(ctx, events); err != nil {
		return nil, err
	}
	if d.Usage, err = c.usage(ctx, d.Started-300, max(end, d.Started+60)); err != nil {
		return nil, err
	}
	if err := c.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM incidents WHERE key = ? AND id < ? AND started > ?", d.Key, d.ID, d.Started-30*86400).Scan(&d.Again); err != nil {
		return nil, err
	}
	d.HasLog = !c.dev && (a != nil || strings.HasPrefix(d.Key, "svc:") || strings.HasPrefix(d.Key, "sys:") || strings.HasPrefix(d.Key, "mdb:") || strings.HasPrefix(d.Key, "redis:"))
	c.mon.mu.Lock()
	last := c.mon.last
	c.mon.mu.Unlock()
	if last != nil && !d.Resolved {
		for _, ch := range last.Checks {
			if ch.Key == d.Key && health.Problem(ch.Level) {
				d.Ignored, d.Value, d.Detail, d.Hint = ch.Ignored, ch.Value, ch.Detail, ch.Hint
			}
		}
	}
	return d, nil
}

// ---- the log around it ----

// incidentLog gathers what was logged from two minutes before an incident to
// ten minutes into it.
func (c *Core) incidentLog(ctx context.Context, _ *rpc.Call, req *rpc.IncidentReq) (*rpc.IncidentLogResp, error) {
	d, err := c.loadIncident(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	end := c.now().Unix()
	if d.Ended > 0 {
		end = d.Ended
	}
	out := &rpc.IncidentLogResp{From: d.Started - 120, To: min(end, d.Started+600) + 30, Entries: []rpc.SystemLogEntry{}}
	if c.dev {
		return out, nil
	}
	var args, units []string
	kind, name := targetOf(d.Link, d.Key)
	var a *about
	if kind != "" {
		if a, err = c.aboutOf(ctx, kind, name); err != nil {
			return nil, err
		}
	}
	switch s, _ := strings.CutPrefix(d.Key, "svc:"); {
	case a != nil && a.project != "":
		if p, _, err := c.loadProject(ctx, a.project); err == nil {
			units = goapp.Units(p)
		}
	case a != nil:
		if a.use != "" {
			units = []string{phprt.UnitName(a.use)}
		}
	case s == "mariadb" || strings.HasPrefix(d.Key, "mdb:"):
		units = []string{mariadb.Unit}
	case s == "redis" || strings.HasPrefix(d.Key, "redis:"):
		units = []string{c.redis.Unit(ctx)}
	case s == "nginx":
		units = []string{nginx.Unit + ".service"}
	case s == "vpanel-web" || s == "vpanel-firewall":
		units = []string{s + ".service"}
	case strings.HasPrefix(d.Key, "sys:"):
		args = []string{"-p", "4"} // warnings and worse of the whole server
	}
	for _, u := range units {
		if u != "" {
			args = append(args, "-u", u)
		}
	}
	if len(args) > 0 {
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		res, err := c.run.Run(cctx, "journalctl", append([]string{"-o", "json", "--no-pager", "-n", strconv.Itoa(incidentLogMax),
			"--since=@" + strconv.FormatInt(out.From, 10), "--until=@" + strconv.FormatInt(out.To, 10)}, args...)...)
		if err == nil {
			out.Entries, _ = goapp.ParseJournalSystem(res.Stdout)
		}
	}
	if a != nil {
		for i, site := range a.sites {
			if i == 5 {
				break
			}
			who := "nginx"
			if len(a.sites) > 1 {
				who = a.domains[i]
			}
			out.Entries = append(out.Entries, fileLog(nginx.ErrorLog(site), who, out.From, out.To, nginxLogTime)...)
			out.Entries = append(out.Entries, fileLog(nginx.AccessLog(site), who, out.From, out.To, badAccess)...)
		}
		if a.useKind == watchSite && a.use != "" {
			out.Entries = append(out.Entries, fileLog(phprt.ErrorLog(a.use), "PHP", out.From, out.To, phpLogTime)...)
		}
	}
	slices.SortStableFunc(out.Entries, func(x, y rpc.SystemLogEntry) int { return int(x.Time - y.Time) })
	if n := len(out.Entries); n > incidentLogMax {
		// around the beginning is where the cause is
		i, _ := slices.BinarySearchFunc(out.Entries, d.Started*1000, func(e rpc.SystemLogEntry, t int64) int { return int(e.Time - t) })
		i = min(max(i-incidentLogMax/3, 0), n-incidentLogMax)
		out.Entries = out.Entries[i : i+incidentLogMax]
	}
	return out, nil
}

// fileLog reads the lines of a time from the end of a log file; at tells a
// line's time and level (time 0 = it goes with the line before).
func fileLog(path, who string, from, to int64, at func(string) (int64, int)) []rpc.SystemLogEntry {
	lines, _, err := tail.Read(path, 2000, "")
	if err != nil {
		return nil
	}
	var out []rpc.SystemLogEntry
	var last int64
	pri := 4
	for _, l := range lines {
		if t, p := at(l); t > 0 {
			last, pri = t, p
		} else if p < 0 {
			continue // not worth showing
		}
		if last >= from && last <= to && last > 0 {
			if len(l) > 2000 {
				l = strings.ToValidUTF8(l[:2000], "") + "…"
			}
			out = append(out, rpc.SystemLogEntry{Time: last * 1000, Priority: pri, Ident: who, Message: l})
		}
	}
	return out
}

// nginxLogTime: "2026/12/24 10:11:12 [error] …", the server's clock.
func nginxLogTime(l string) (int64, int) {
	if len(l) < 19 {
		return 0, 3
	}
	t, err := time.ParseInLocation("2006/01/02 15:04:05", l[:19], time.Local)
	if err != nil {
		return 0, 3
	}
	if strings.Contains(l, "[warn]") || strings.Contains(l, "[notice]") {
		return t.Unix(), 4
	}
	return t.Unix(), 3
}

// phpLogTime: "[24-Dec-2026 10:11:12 UTC] PHP Fatal error: …".
func phpLogTime(l string) (int64, int) {
	stamp, rest, ok := strings.Cut(strings.TrimPrefix(l, "["), "] ")
	if !ok || !strings.HasPrefix(l, "[") || len(stamp) < 20 {
		return 0, 4
	}
	loc := time.Local
	if zone := strings.TrimSpace(stamp[20:]); zone != "" {
		if z, err := time.LoadLocation(zone); err == nil {
			loc = z
		}
	}
	t, err := time.ParseInLocation("02-Jan-2006 15:04:05", stamp[:20], loc)
	if err != nil {
		return 0, 4
	}
	if strings.Contains(rest, "Fatal error") || strings.Contains(rest, "Parse error") {
		return t.Unix(), 3
	}
	return t.Unix(), 4
}

// badAccess keeps the requests answered with a 5xx.
func badAccess(l string) (int64, int) {
	f := strings.Fields(l)
	if len(f) < 9 || len(f[8]) != 3 || f[8][0] != '5' {
		return 0, -1
	}
	t, err := time.Parse("[02/Jan/2006:15:04:05 -0700]", f[3]+" "+f[4])
	if err != nil {
		return 0, -1
	}
	return t.Unix(), 4
}
