package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpanel/internal/goapp"
	"vpanel/internal/health"
	"vpanel/internal/mariadb"
	"vpanel/internal/nginx"
	"vpanel/internal/phprt"
	"vpanel/internal/rpc"
	"vpanel/internal/sysinfo"
	"vpanel/internal/validate"
)

// The health monitor: every minute it gathers what the health package needs,
// keeps a period of trouble as an incident, and stores one row of metrics
// for the history charts. Everything it reads is local (files under /proc,
// systemctl, the two databases over their sockets); it costs a few
// milliseconds a minute.

const (
	healthEvery   = time.Minute
	restartWindow = 15 * time.Minute
	counterWindow = 10 * time.Minute
	metricsKeep   = 30 * 24 * time.Hour
	incidentsKeep = 90 * 24 * time.Hour
	// A problem is closed only after this many good checks in a row, so a
	// value hovering at a threshold does not open an incident a minute.
	closeAfter = 2
)

type tick struct {
	t time.Time
	n int64
}

type counters struct {
	t time.Time
	v map[string]int64
}

type openIncident struct {
	id      int64
	level   string
	started int64
	signs   []string // all met during the incident
	now     []string // at the last check
	nowLvl  string
}

type monitor struct {
	runMu    sync.Mutex // one evaluation at a time
	ignoreMu sync.Mutex // one change of the ignored problems at a time

	mu       sync.Mutex
	last     *rpc.HealthResp
	restarts map[string][]tick
	cpu      map[string][]tick            // CPUUsageNSec of each project
	appRes   map[string]appRes            // what each project used at the last check
	phpProcs map[string]map[int]time.Time // programs seen in each PHP website, by pid
	phpCPU   map[string][]tick            // CPUUsageNSec of each PHP website
	phpRes   map[string]appRes            // what each PHP website used at the last check
	appUp    map[string]bool              // projects that should run: whether they do
	svcCPU   map[string][]tick            // CPUUsageNSec of MariaDB, Redis and nginx
	svcRes   map[string]appRes            // what they used at the last check
	useHist  map[string][]useAt           // each project's use over the last half hour; under runMu
	oom      []tick
	victims  []string
	victimAt time.Time
	maria    []counters
	redis    []counters
	disks    map[string][]tick // used MB
	open     map[string]openIncident
	okRuns   map[string]int
	loaded   bool
	sshPw    bool
	sshPwAt  time.Time
	// httpsClockAt: when the clock was last checked (and set) against
	// HTTPS sites because NTP does not get through; zero = never.
	httpsClockAt time.Time

	// SSH guard state.
	sshCursor       string
	sshCursorLoaded bool
	sshSeen         map[string]time.Time
}

// healthMaxAge: a page view gets an evaluation at most this old.
const healthMaxAge = 30 * time.Second

// invalidate makes the next page view evaluate afresh.
func (m *monitor) invalidate() {
	m.mu.Lock()
	m.last = nil
	m.mu.Unlock()
}

func newMonitor() *monitor {
	return &monitor{
		restarts: map[string][]tick{},
		cpu:      map[string][]tick{},
		appRes:   map[string]appRes{},
		phpProcs: map[string]map[int]time.Time{},
		phpCPU:   map[string][]tick{},
		phpRes:   map[string]appRes{},
		appUp:    map[string]bool{},
		svcCPU:   map[string][]tick{},
		svcRes:   map[string]appRes{},
		useHist:  map[string][]useAt{},
		disks:    map[string][]tick{},
		open:     map[string]openIncident{},
		okRuns:   map[string]int{},
		sshSeen:  map[string]time.Time{},
	}
}

// keep drops samples older than window, keeping the newest one before the
// window so a delta still covers all of it.
func keep[T any](s []T, at func(T) time.Time, from time.Time) []T {
	i := 0
	for i+1 < len(s) && !at(s[i+1]).After(from) {
		i++
	}
	return s[i:]
}

func tickAt(t tick) time.Time         { return t.t }
func countersAt(c counters) time.Time { return c.t }

// growth is how much a counter rose across the samples; a drop (restart,
// reboot) starts counting again from zero.
func growth(s []tick) int64 {
	if len(s) < 2 {
		return 0
	}
	d := s[len(s)-1].n - s[0].n
	if d < 0 {
		return s[len(s)-1].n
	}
	return d
}

func counterGrowth(s []counters, name string) int {
	if len(s) < 2 {
		return 0
	}
	a, b := s[0].v[name], s[len(s)-1].v[name]
	if b < a {
		return int(b)
	}
	return int(b - a)
}

// watchHealth runs the monitor and the SSH guard until ctx ends.
func (c *Core) watchHealth(ctx context.Context) {
	if !c.dev {
		c.sshScan(ctx)
	}
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	n := 0
	for {
		if n%3 == 0 {
			c.checkHealth(ctx, true)
		}
		n++
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if !c.dev {
			c.sshScan(ctx)
		}
	}
}

// ---- gathering ----

type watchedUnit struct {
	key, unit, where, link string
	critical               bool
}

func (c *Core) watchedUnits(ctx context.Context) []watchedUnit {
	us := []watchedUnit{
		{"svc:vpanel-web", "vpanel-web.service", "Panel (giao diện web)", "/", true},
		{"svc:vpanel-firewall", "vpanel-firewall.service", "Firewall", "/security", true},
	}
	if _, ok := c.maria.Installed(ctx); ok {
		us = append(us, watchedUnit{"svc:mariadb", mariadb.Unit, "MariaDB", "/apps/mariadb", false})
	}
	if u := c.redis.Unit(ctx); u != "" {
		us = append(us, watchedUnit{"svc:redis", u, "Redis", "/apps/redis", false})
	}
	if _, ok := c.web.Installed(ctx); ok {
		us = append(us, watchedUnit{"svc:nginx", nginx.Unit + ".service", "Nginx (website)", "/apps/nginx", false})
	}
	if all, err := c.allProjects(ctx); err == nil {
		for _, p := range all {
			for _, cp := range goapp.Copies(p.s) {
				u := watchedUnit{"app:" + p.s.Name, cp.Unit, "Project " + p.s.Name, "/projects/" + p.s.Name, false}
				if cp.N > 1 {
					u.key, u.where = u.key+":"+strconv.Itoa(cp.N), u.where+" (bản "+strconv.Itoa(cp.N)+")"
				}
				us = append(us, u)
			}
		}
	}
	if all, err := c.allSites(ctx); err == nil {
		for _, r := range all {
			if r.s.Kind == nginx.KindPHP && c.sitePaused(ctx, r.s.Name) == 0 {
				us = append(us, watchedUnit{"svc:php:" + r.s.Name, phprt.UnitName(r.s.Name), "PHP của " + r.s.Domains[0], "/websites/" + r.s.Name, false})
			}
		}
	}
	return us
}

// unitStates reads several units with one systemctl call.
func (c *Core) unitStates(ctx context.Context, units []string) map[string]map[string]string {
	out := map[string]map[string]string{}
	if len(units) == 0 {
		return out
	}
	args := append([]string{"show", "-p", "Id,LoadState,ActiveState,SubState,NRestarts,UnitFileState,ExecMainCode,ExecMainStatus,CPUUsageNSec,MemoryCurrent"}, units...)
	res, err := c.run.Run(ctx, "systemctl", args...)
	if err != nil {
		return out
	}
	return goapp.ParseShowUnits(res.Stdout)
}

func unitState(m map[string]string) string {
	switch {
	case m == nil || m["LoadState"] == "not-found":
		return "absent"
	case m["SubState"] == "auto-restart" || m["ActiveState"] == "activating":
		return "starting"
	case m["ActiveState"] == "active" || m["ActiveState"] == "reloading":
		return "running"
	case m["ActiveState"] == "failed":
		return "failed"
	}
	return "stopped"
}

var reOOMVictim = regexp.MustCompile(`Killed process [0-9]+ \(([^)]{1,40})\)`)

func (c *Core) gather(ctx context.Context, now time.Time) (health.Snapshot, float64, float64) {
	m := c.mon
	ov := c.sampler.Overview(nil)
	avg10 := c.sampler.Average(counterWindow)
	s := health.Snapshot{
		Cores:       ov.Host.Cores,
		MemTotalMB:  ov.Mem.TotalMB,
		MemAvailMB:  ov.Mem.AvailableMB,
		SwapTotalMB: ov.Mem.SwapTotalMB,
		SwapUsedMB:  ov.Mem.SwapUsedMB,
		Load5:       ov.CPU.Load5,
		CPU10m:      avg10.CPU,
	}
	if synced, known := sysinfo.ClockSynced(); known {
		s.TimeSynced = &synced
		if !synced && !c.dev {
			s.TimeCause = c.clockCause(ctx)
			m.mu.Lock()
			s.TimeByHTTPS = !m.httpsClockAt.IsZero() && now.Sub(m.httpsClockAt) < httpsClockFresh
			m.mu.Unlock()
		}
	}
	if _, err := os.Stat("/var/run/reboot-required"); err == nil {
		s.RebootRequired = true
	}
	s.PanelUpdate, s.PanelUpdateFailed = c.panelUpdateHealth()
	if !c.dev {
		s.SecurityUpdates = c.pendingUpdates(ctx)
		if s.SwapTotalMB == 0 {
			s.SwapSuggestMB = c.swapSuggest(ctx)
		}
	}
	if sites, err := c.allSites(ctx); err == nil {
		for _, r := range sites {
			if at := c.sitePaused(ctx, r.s.Name); at > 0 {
				p := health.Paused{Site: r.s.Name, Domain: r.s.Domains[0], Days: int(now.Sub(time.Unix(at, 0)).Hours() / 24)}
				if c.sitePausedAt(ctx, r.s.Name) == 0 {
					p.Project = r.s.Project
				}
				s.Paused = append(s.Paused, p)
			}
			if r.cert.Mode == "" || r.cert.NotAfter == 0 {
				continue
			}
			s.Certs = append(s.Certs, health.Cert{Site: r.s.Name, Domain: r.s.Domains[0], Auto: r.cert.Mode == "letsencrypt",
				DaysLeft: float64(r.cert.NotAfter-now.Unix()) / 86400, LastError: r.cert.LastError})
		}
		s.Cloudflare = c.cloudflareWatch(sites)
		s.Down, s.SitesChecked = c.sitesDown(ctx, sites)
	}
	s.Tasks = c.taskWatch(ctx, now)
	s.AlertsError = c.alertsError()
	s.CloudflareError = c.cloudflareError()

	// The history kept below is only touched here, under runMu; m.mu
	// guards what other goroutines read (last, open, sshPw, the SSH guard).

	// Disks, and how fast each is filling (over up to six hours).
	for _, d := range ov.Disks {
		hist := append(m.disks[d.Mount], tick{now, int64(d.UsedGB * 1024)})
		hist = keep(hist, tickAt, now.Add(-6*time.Hour))
		m.disks[d.Mount] = hist
		hd := health.Disk{Mount: d.Mount, UsedPct: d.UsedPct, TotalGB: d.TotalGB, FreeGB: d.FreeGB, InodesUsedPct: d.InodesUsedPct}
		if first := hist[0]; now.Sub(first.t) >= 30*time.Minute {
			grewGB := float64(hist[len(hist)-1].n-first.n) / 1024
			if h := now.Sub(first.t).Hours(); grewGB > 0.05 && h > 0 {
				hd.HoursToFull = d.FreeGB / (grewGB / h)
			}
		}
		s.Disks = append(s.Disks, hd)
	}

	// Processes killed for lack of memory in the last hour.
	if n, ok := sysinfo.OOMKills(); ok {
		m.oom = keep(append(m.oom, tick{now, int64(n)}), tickAt, now.Add(-time.Hour))
		s.OOMKills = int(growth(m.oom))
		if s.OOMKills > 0 {
			if now.Sub(m.victimAt) > 5*time.Minute {
				m.victimAt, m.victims = now, nil
				if res, err := c.run.Run(ctx, "journalctl", "-k", "--since=-1h", "-o", "cat", "--no-pager", "-n", "2000"); err == nil {
					seen := map[string]bool{}
					for _, mm := range reOOMVictim.FindAllStringSubmatch(res.Stdout, -1) {
						if !seen[mm[1]] && len(m.victims) < 5 {
							seen[mm[1]] = true
							m.victims = append(m.victims, mm[1])
						}
					}
				}
			}
			s.OOMVictims = m.victims
		}
	}

	// Services.
	if !c.dev {
		units := c.watchedUnits(ctx)
		names := make([]string, len(units))
		for i, u := range units {
			names[i] = u.unit
		}
		states := c.unitStates(ctx, names)
		alive := map[string]bool{}
		for _, u := range units {
			st := states[u.unit]
			n, _ := strconv.ParseInt(st["NRestarts"], 10, 64)
			hist := keep(append(m.restarts[u.unit], tick{now, n}), tickAt, now.Add(-restartWindow))
			m.restarts[u.unit] = hist
			alive[u.unit] = true
			ufs := st["UnitFileState"]
			s.Units = append(s.Units, health.Unit{
				Key: u.key, Where: u.where, Link: u.link, Critical: u.critical,
				State:    unitState(st),
				Wanted:   ufs == "enabled" || ufs == "enabled-runtime" || ufs == "static" || ufs == "alias",
				Restarts: int(growth(hist)),
				LastExit: goapp.ExitText(st["ExecMainCode"], st["ExecMainStatus"]),
			})
		}
		for k := range m.restarts {
			if !alive[k] {
				delete(m.restarts, k)
			}
		}
		for i, d := range s.Down {
			if st, ok := states[goapp.UnitName(d.Project)]; ok && d.Project != "" {
				s.Down[i].Off = unitState(st) == "stopped" && !strings.HasPrefix(st["UnitFileState"], "enabled")
			}
		}
		c.noteUnits(now, s.Units, states)
		c.noteServices(now, units, states)
		s.Apps = c.watchApps(ctx, now, states, ov.Host.Cores)
		s.PHPSites = c.watchPHP(ctx, now)
		s.Traffic = c.trafficWatch(ctx)
	}

	// MariaDB.
	dbConns := -1.0
	if _, ok := c.maria.Installed(ctx); ok {
		md := &health.MariaDB{Running: c.maria.Running(ctx), WindowMin: int(counterWindow.Minutes()), LastBackupAge: -1}
		if t := c.maria.NewestBackup(); !t.IsZero() {
			md.LastBackupAge = now.Sub(t).Hours()
		}
		if md.Running {
			if v, err := c.maria.Counters(ctx); err == nil {
				if len(m.maria) > 0 && v["UPTIME"] < m.maria[len(m.maria)-1].v["UPTIME"] {
					m.maria = nil // restarted: the counters began again
				}
				m.maria = keep(append(m.maria, counters{now, v}), countersAt, now.Add(-counterWindow))
				md.Conns, md.MaxConns, md.MaxUsed = int(v["THREADS_CONNECTED"]), int(v["MAX_CONNECTIONS"]), int(v["MAX_USED_CONNECTIONS"])
				md.RefusedConns = counterGrowth(m.maria, "CONNECTION_ERRORS_MAX_CONNECTIONS")
				// A wrong password fails the connection (Aborted_connects, less
				// those dropped before the handshake); Access_denied_errors also
				// counts a logged-in user refused a database or table it lacks
				// rights to, which phpMyAdmin causes on every page.
				md.DeniedLogins = max(counterGrowth(m.maria, "ABORTED_CONNECTS")-counterGrowth(m.maria, "ABORTED_CONNECTS_PREAUTH"), 0)
				md.DeniedQueries = max(counterGrowth(m.maria, "ACCESS_DENIED_ERRORS")-md.DeniedLogins, 0)
				md.SlowQueries = counterGrowth(m.maria, "SLOW_QUERIES")
				md.HasDatabases = v["APP_DATABASES"] > 0
				md.ConfigApplied = v["PANEL_CONFIG"] == 1
				md.LocalInfile = v["LOCAL_INFILE"] == 1
				dbConns = float64(md.Conns)
			}
		} else {
			m.maria = nil
		}
		s.MariaDB = md
	}

	// Redis.
	redisMem := -1.0
	if _, ok := c.redis.Installed(ctx); ok {
		rd := &health.Redis{WindowMin: int(counterWindow.Minutes())}
		state, _ := c.unitInfo(ctx, c.redis.Unit(ctx))
		rd.Running = state == "active"
		if set, err := c.redisSettings(ctx); err == nil && rd.Running {
			if info, err := c.redis.Info(set); err == nil {
				num := func(k string) int64 { n, _ := strconv.ParseInt(info[k], 10, 64); return n }
				v := map[string]int64{
					"evicted": num("evicted_keys"), "rejected": num("rejected_connections"),
					"denied": num("acl_access_denied_auth"), "uptime": num("uptime_in_seconds"),
				}
				if len(m.redis) > 0 && v["uptime"] < m.redis[len(m.redis)-1].v["uptime"] {
					m.redis = nil
				}
				m.redis = keep(append(m.redis, counters{now, v}), countersAt, now.Add(-counterWindow))
				rd.UsedMB = float64(num("used_memory")) / (1 << 20)
				rd.MaxMB = float64(num("maxmemory")) / (1 << 20)
				rd.Policy = info["maxmemory_policy"]
				rd.Evicted = counterGrowth(m.redis, "evicted")
				rd.Rejected = counterGrowth(m.redis, "rejected")
				rd.DeniedAuth = counterGrowth(m.redis, "denied")
				rd.RDBStatus = info["rdb_last_bgsave_status"]
				rd.AOFEnabled = info["aof_enabled"] == "1"
				rd.AOFStatus = info["aof_last_write_status"]
				if rd.MaxMB > 0 {
					redisMem = math.Round(1000*rd.UsedMB/rd.MaxMB) / 10
				}
			}
		}
		s.Redis = rd
	}

	// Security.
	since := now.Add(-counterWindow).Unix()
	_ = c.db.QueryRowContext(ctx, "SELECT COUNT(*), COUNT(DISTINCT ipkey) FROM login_attempts WHERE ok = 0 AND ts > ?", since).
		Scan(&s.Security.PanelFails, &s.Security.PanelFailIPs)
	_ = c.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM security_events WHERE kind = 'ban' AND ts > ?", now.Add(-time.Hour).Unix()).
		Scan(&s.Security.NewBans1h)
	_ = c.db.QueryRowContext(ctx,
		"SELECT COALESCE(SUM(count), 0), COUNT(DISTINCT ipkey) FROM security_events WHERE kind = 'ssh_fail' AND ts > ?", since).
		Scan(&s.Security.SSHFails, &s.Security.SSHFailIPs)
	if !c.dev && now.Sub(m.sshPwAt) > 10*time.Minute {
		pw := c.sshPasswordAuth(ctx)
		m.mu.Lock()
		m.sshPwAt, m.sshPw = now, pw
		m.mu.Unlock()
	}
	m.mu.Lock()
	s.Security.SSHPassword = m.sshPw
	m.mu.Unlock()
	s.Security.FirewallUp = c.dev || c.fw.Active(ctx)
	return s, dbConns, redisMem
}

// sshPasswordAuth reports whether sshd accepts passwords.
func (c *Core) sshPasswordAuth(ctx context.Context) bool {
	res, err := c.run.Run(ctx, "sshd", "-T")
	if err != nil {
		return false
	}
	for _, l := range strings.Split(res.Stdout, "\n") {
		f := strings.Fields(strings.ToLower(l))
		if len(f) == 2 && (f[0] == "passwordauthentication" || f[0] == "kbdinteractiveauthentication") && f[1] == "yes" {
			return true
		}
	}
	return false
}

// ---- evaluation, incidents, metrics ----

// checkHealth evaluates everything; with store, the minute's metrics row is
// written too.
func (c *Core) checkHealth(ctx context.Context, store bool) *rpc.HealthResp {
	m := c.mon
	m.runMu.Lock()
	defer m.runMu.Unlock()
	now := c.now()
	snap, dbConns, redisMem := c.gather(ctx, now)
	checks := append(health.Evaluate(snap), c.ruleChecks(ctx, now, snap)...)
	c.trackIncidents(ctx, checks, now)
	c.markIgnored(ctx, checks, now)
	resp := &rpc.HealthResp{CheckedAt: now.Unix(), Level: health.WorstLevel(checks), Checks: checks}
	m.mu.Lock()
	m.last = resp
	m.mu.Unlock()
	if store {
		c.storeMetrics(ctx, now, snap, dbConns, redisMem)
		c.storeWatch(ctx, now)
	}
	return resp
}

func (c *Core) trackIncidents(ctx context.Context, checks []rpc.HealthCheck, now time.Time) {
	m := c.mon
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.loaded {
		rows, err := c.db.QueryContext(ctx, "SELECT id, key, level, started, signs FROM incidents WHERE ended = 0")
		if err != nil {
			return
		}
		for rows.Next() {
			var o openIncident
			var key, signs string
			if rows.Scan(&o.id, &key, &o.level, &o.started, &signs) == nil {
				_ = json.Unmarshal([]byte(signs), &o.signs)
				m.open[key] = o
			}
		}
		rows.Close()
		m.loaded = true
	}
	problem := map[string]bool{}
	for i := range checks {
		ch := &checks[i]
		if !health.Problem(ch.Level) {
			continue
		}
		problem[ch.Key] = true
		delete(m.okRuns, ch.Key)
		if o, ok := m.open[ch.Key]; ok {
			ch.Since, ch.Incident = o.started, o.id
			signs := slices.Clone(o.signs)
			for _, s := range health.Signs(*ch) {
				if !slices.Contains(signs, s) && len(signs) < 500 {
					signs = append(signs, s)
				}
			}
			worse, more := health.Worse(ch.Level, o.level), len(signs) > len(o.signs)
			if worse || (more && ch.Level == o.level) {
				b, _ := json.Marshal(signs)
				if _, err := c.db.ExecContext(ctx, "UPDATE incidents SET level = ?, title = ?, value = ?, signs = ?, detail = ?, hint = ?, fresh = 1 WHERE id = ?",
					ch.Level, ch.Title, ch.Value, string(b), ch.Detail, ch.Hint, o.id); err == nil {
					o.level, o.signs = ch.Level, signs
				}
			}
			o.now, o.nowLvl = health.Signs(*ch), ch.Level
			m.open[ch.Key] = o
			continue
		}
		signs := health.Signs(*ch)
		b, _ := json.Marshal(signs)
		res, err := c.db.ExecContext(ctx,
			"INSERT INTO incidents(key, level, place, title, value, started, signs, link, detail, hint) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			ch.Key, ch.Level, ch.Where, ch.Title, ch.Value, now.Unix(), string(b), ch.Link, ch.Detail, ch.Hint)
		if err != nil {
			if ctx.Err() == nil {
				c.log.Warn("record incident failed", "err", err)
			}
			continue
		}
		id, _ := res.LastInsertId()
		m.open[ch.Key] = openIncident{id: id, level: ch.Level, started: now.Unix(), signs: signs, now: signs, nowLvl: ch.Level}
		ch.Since, ch.Incident = now.Unix(), id
		c.log.Warn("health problem", "where", ch.Where, "title", ch.Title, "value", ch.Value, "level", ch.Level)
	}
	for key, o := range m.open {
		if problem[key] {
			continue
		}
		if m.okRuns[key]++; m.okRuns[key] < closeAfter {
			continue
		}
		if _, err := c.db.ExecContext(ctx, "UPDATE incidents SET ended = ? WHERE id = ?", now.Unix(), o.id); err != nil {
			continue
		}
		delete(m.open, key)
		delete(m.okRuns, key)
		c.log.Info("health problem resolved", "key", key)
	}
}

func (c *Core) storeMetrics(ctx context.Context, now time.Time, s health.Snapshot, dbConns, redisMem float64) {
	a := c.sampler.Average(time.Minute)
	swap := 0.0
	if s.SwapTotalMB > 0 {
		swap = math.Round(1000*float64(s.SwapUsedMB)/float64(s.SwapTotalMB)) / 10
	}
	disk := 0.0
	for _, d := range s.Disks {
		if d.Mount == "/" {
			disk = math.Round(d.UsedPct*10) / 10
		}
	}
	minute := now.Add(-time.Minute)
	var fails int
	_ = c.db.QueryRowContext(ctx,
		`SELECT (SELECT COUNT(*) FROM login_attempts WHERE ok = 0 AND ts > ?1)
		      + (SELECT COALESCE(SUM(count), 0) FROM security_events WHERE kind = 'ssh_fail' AND ts > ?1)`,
		minute.Unix()).Scan(&fails)
	if _, err := c.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO metrics(t, cpu, mem, swap, load, disk, rx, tx, dread, dwrite, db_conns, redis_mem, fails)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		now.Unix()/60*60, a.CPU, a.Mem, swap, a.Load, disk, a.Rx, a.Tx, a.DRead, a.DWrite, dbConns, redisMem, fails); err != nil && ctx.Err() == nil {
		c.log.Warn("store metrics failed", "err", err)
	}
}

// ---- RPC ----

func (c *Core) healthStatus(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.HealthResp, error) {
	c.mon.mu.Lock()
	last := c.mon.last
	c.mon.mu.Unlock()
	if last == nil || c.now().Unix()-last.CheckedAt > int64(healthMaxAge.Seconds()) {
		last = c.checkHealth(ctx, false)
	}
	out := *last
	out.Checks = append([]rpc.HealthCheck(nil), last.Checks...)
	out.Attacks = c.attacks(ctx)
	return &out, nil
}

func (c *Core) attacks(ctx context.Context) rpc.Attacks {
	now := c.now().Unix()
	day := now - 86400
	a := rpc.Attacks{Top: []rpc.Attacker{}}
	_ = c.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM login_attempts WHERE ok = 0 AND ts > ?", day).Scan(&a.PanelFails)
	var ssh, probes sql.NullInt64
	_ = c.db.QueryRowContext(ctx,
		`SELECT SUM(CASE WHEN kind = 'ssh_fail' THEN count END), SUM(CASE WHEN kind = 'entrance_probe' THEN count END)
		 FROM security_events WHERE ts > ?`, day).Scan(&ssh, &probes)
	a.SSHFails, a.Probes = int(ssh.Int64), int(probes.Int64)
	_ = c.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bans WHERE until > ? AND soft = 0", now).Scan(&a.Bans)
	_ = c.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM security_events WHERE kind = 'ban' AND ts > ?", day).Scan(&a.NewBans)
	c.mon.mu.Lock()
	a.SSHPasswordAuth = c.mon.sshPw
	c.mon.mu.Unlock()

	rows, err := c.db.QueryContext(ctx, `
SELECT ip, SUM(p), SUM(s), SUM(r), MAX(ts) FROM (
  SELECT ip, 1 AS p, 0 AS s, 0 AS r, ts FROM login_attempts WHERE ok = 0 AND ts > ?1
  UNION ALL SELECT ip, 0, count, 0, ts FROM security_events WHERE kind = 'ssh_fail' AND ts > ?1
  UNION ALL SELECT ip, 0, 0, count, ts FROM security_events WHERE kind = 'entrance_probe' AND ts > ?1
) GROUP BY ip ORDER BY SUM(p) + SUM(s) + SUM(r) DESC LIMIT 10`, day)
	if err != nil {
		return a
	}
	for rows.Next() {
		var x rpc.Attacker
		if rows.Scan(&x.IP, &x.Panel, &x.SSH, &x.Probes, &x.LastSeen) == nil {
			a.Top = append(a.Top, x)
		}
	}
	rows.Close()
	for i := range a.Top {
		a.Top[i].Banned = c.firewalled(ctx, a.Top[i].IP)
	}
	return a
}

// firewalled reports whether an address is under a firewall ban now.
func (c *Core) firewalled(ctx context.Context, ip string) bool {
	var one int
	return c.db.QueryRowContext(ctx, "SELECT 1 FROM bans WHERE ip = ? AND until > ? AND soft = 0",
		validate.KeyOf(ip), c.now().Unix()).Scan(&one) == nil
}

func (c *Core) healthIncidents(ctx context.Context, _ *rpc.Call, req *rpc.IncidentsReq) (*rpc.IncidentsResp, error) {
	limit := req.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	before := req.Before
	if before <= 0 {
		before = math.MaxInt64
	}
	rows, err := c.db.QueryContext(ctx,
		"SELECT id, key, level, place, title, value, started, ended FROM incidents WHERE id < ? ORDER BY id DESC LIMIT ?", before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &rpc.IncidentsResp{Incidents: []rpc.Incident{}}
	for rows.Next() {
		var x rpc.Incident
		if err := rows.Scan(&x.ID, &x.Key, &x.Level, &x.Where, &x.Title, &x.Value, &x.Started, &x.Ended); err != nil {
			return nil, err
		}
		out.Incidents = append(out.Incidents, x)
	}
	return out, rows.Err()
}

// historyRanges: how far back, and how many seconds each point covers.
var historyRanges = map[string][2]int64{
	"6h":  {6 * 3600, 60},
	"24h": {86400, 300},
	"7d":  {7 * 86400, 1800},
	"30d": {30 * 86400, 7200},
}

func (c *Core) healthHistory(ctx context.Context, _ *rpc.Call, req *rpc.HealthHistoryReq) (*rpc.HealthHistory, error) {
	r := req.Range
	if r == "" {
		r = "24h"
	}
	spec, ok := historyRanges[r]
	if !ok {
		return nil, rpc.Invalid("Khoảng thời gian phải là 6h, 24h, 7d hoặc 30d")
	}
	span, step := spec[0], spec[1]
	rows, err := c.db.QueryContext(ctx, `
SELECT (t / ?1) * ?1 AS b, AVG(cpu), AVG(mem), AVG(swap), AVG(load), MAX(disk), AVG(rx), AVG(tx), AVG(dread), AVG(dwrite),
       MAX(db_conns), MAX(redis_mem), SUM(fails)
FROM metrics WHERE t >= ?2 GROUP BY b ORDER BY b`, step, c.now().Unix()-span)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	h := &rpc.HealthHistory{StepSec: int(step), T: []int64{}, CPU: []float64{}, Mem: []float64{}, Swap: []float64{},
		Load: []float64{}, Disk: []float64{}, Rx: []float64{}, Tx: []float64{}, DiskRead: []float64{}, DiskWrite: []float64{},
		DBConns: []float64{}, RedisMem: []float64{}, Fails: []float64{}}
	r1 := func(v float64) float64 { return math.Round(v*10) / 10 }
	for rows.Next() {
		var t int64
		var v [12]float64
		if err := rows.Scan(&t, &v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &v[7], &v[8], &v[9], &v[10], &v[11]); err != nil {
			return nil, err
		}
		h.T = append(h.T, t)
		h.CPU = append(h.CPU, r1(v[0]))
		h.Mem = append(h.Mem, r1(v[1]))
		h.Swap = append(h.Swap, r1(v[2]))
		h.Load = append(h.Load, math.Round(v[3]*100)/100)
		h.Disk = append(h.Disk, r1(v[4]))
		h.Rx = append(h.Rx, math.Round(v[5]))
		h.Tx = append(h.Tx, math.Round(v[6]))
		h.DiskRead = append(h.DiskRead, math.Round(v[7]))
		h.DiskWrite = append(h.DiskWrite, math.Round(v[8]))
		h.DBConns = append(h.DBConns, v[9])
		h.RedisMem = append(h.RedisMem, r1(v[10]))
		h.Fails = append(h.Fails, v[11])
	}
	return h, rows.Err()
}
