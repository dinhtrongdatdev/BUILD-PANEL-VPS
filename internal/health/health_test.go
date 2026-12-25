package health

import (
	"strings"
	"testing"

	"vpanel/internal/rpc"
)

func find(cs []rpc.HealthCheck, key string) rpc.HealthCheck {
	for _, c := range cs {
		if c.Key == key {
			return c
		}
	}
	return rpc.HealthCheck{}
}

func healthy() Snapshot {
	yes := true
	return Snapshot{
		Cores: 2, MemTotalMB: 4000, MemAvailMB: 2000, SwapTotalMB: 1000, SwapUsedMB: 10,
		Load5: 0.4, CPU10m: 12,
		Disks: []Disk{{Mount: "/", UsedPct: 40, TotalGB: 50, FreeGB: 30, InodesUsedPct: 10}, {Mount: "/boot", UsedPct: 20, TotalGB: 1, FreeGB: 0.8}},
		Units: []Unit{
			{Key: "svc:vpanel-firewall", Where: "Firewall", State: "running", Wanted: true, Critical: true},
			{Key: "svc:mariadb", Where: "MariaDB", State: "running", Wanted: true},
			{Key: "app:shop", Where: "Project shop", State: "stopped", Wanted: false},
		},
		MariaDB:    &MariaDB{Running: true, Conns: 5, MaxConns: 100, MaxUsed: 9, WindowMin: 10, LastBackupAge: 5, HasDatabases: true, ConfigApplied: true},
		Redis:      &Redis{Running: true, UsedMB: 10, MaxMB: 256, Policy: "allkeys-lru", RDBStatus: "ok", WindowMin: 10},
		Security:   Security{FirewallUp: true},
		TimeSynced: &yes,
	}
}

func TestHealthyIsAllOK(t *testing.T) {
	cs := Evaluate(healthy())
	if lvl := WorstLevel(cs); lvl != Info { // the stopped project is info
		for _, c := range cs {
			t.Logf("%s %s %s", c.Level, c.Key, c.Title)
		}
		t.Fatalf("worst level = %s, want info", lvl)
	}
	if c := find(cs, "app:shop"); c.Level != Info {
		t.Errorf("a project the user stopped should be info, got %s", c.Level)
	}
}

func TestProblems(t *testing.T) {
	cases := []struct {
		name  string
		edit  func(*Snapshot)
		key   string
		level string
	}{
		{"disk nearly full", func(s *Snapshot) { s.Disks[0].UsedPct, s.Disks[0].FreeGB = 96, 1 }, "disk:/", Crit},
		{"small disk, little left", func(s *Snapshot) { s.Disks[0].UsedPct, s.Disks[0].FreeGB = 70, 0.3 }, "disk:/", Crit},
		{"disk filling", func(s *Snapshot) { s.Disks[0].UsedPct, s.Disks[0].FreeGB = 87, 5 }, "disk:/", Warn},
		{"disk filling fast", func(s *Snapshot) { s.Disks[0].HoursToFull = 5 }, "disk:/", Warn},
		{"inodes", func(s *Snapshot) { s.Disks[0].InodesUsedPct = 98 }, "disk:/", Crit},
		{"RAM", func(s *Snapshot) { s.MemAvailMB = 150 }, "sys:mem", Crit},
		{"RAM low", func(s *Snapshot) { s.MemAvailMB = 350 }, "sys:mem", Warn},
		{"swap", func(s *Snapshot) { s.SwapUsedMB = 950 }, "sys:swap", Crit},
		{"OOM", func(s *Snapshot) { s.OOMKills, s.OOMVictims = 2, []string{"mariadbd"} }, "sys:oom", Crit},
		{"CPU", func(s *Snapshot) { s.Load5 = 9 }, "sys:cpu", Crit},
		{"clock", func(s *Snapshot) { no := false; s.TimeSynced = &no }, "sys:time", Warn},
		{"crash loop", func(s *Snapshot) { s.Units[1].Restarts = 5 }, "svc:mariadb", Crit},
		{"restarted once", func(s *Snapshot) { s.Units[1].Restarts = 1 }, "svc:mariadb", Warn},
		{"service failed", func(s *Snapshot) { s.Units[1].State = "failed" }, "svc:mariadb", Crit},
		{"service stopped", func(s *Snapshot) { s.Units[1].State = "stopped" }, "svc:mariadb", Warn},
		{"panel firewall stopped", func(s *Snapshot) { s.Units[0].State = "stopped" }, "svc:vpanel-firewall", Crit},
		{"project crash loop", func(s *Snapshot) { s.Units[2].Restarts, s.Units[2].State = 4, "starting" }, "app:shop", Crit},
		{"a small /boot with room left is fine", func(s *Snapshot) {}, "disk:/boot", OK},
		{"a small /boot that is full is not", func(s *Snapshot) { s.Disks[1].UsedPct, s.Disks[1].FreeGB = 96, 0.04 }, "disk:/boot", Crit},
		{"DB running without the panel's config", func(s *Snapshot) { s.MariaDB.ConfigApplied = false }, "mdb:config", Warn},
		{"LOAD DATA LOCAL on", func(s *Snapshot) { s.MariaDB.LocalInfile = true }, "mdb:config", Warn},
		{"project runs a shell", func(s *Snapshot) { s.Apps = []AppWatch{{Name: "shop", Strangers: []string{"sh"}}} }, "sec:app:shop", Crit},
		{"project opens a backdoor", func(s *Snapshot) { s.Apps = []AppWatch{{Name: "shop", ExtraPorts: []string{"4444"}}} }, "sec:app:shop", Crit},
		{"project binary swapped", func(s *Snapshot) { s.Apps = []AppWatch{{Name: "shop", BinaryChanged: "abc"}} }, "sec:app:shop", Crit},
		{"project mines", func(s *Snapshot) { s.Apps = []AppWatch{{Name: "shop", Mining: []string{"1.2.3.4:3333"}}} }, "sec:app:shop", Crit},
		{"project scans", func(s *Snapshot) { s.Apps = []AppWatch{{Name: "shop", Outbound: 500, OutboundIPs: 300}} }, "sec:app:shop", Warn},
		{"project pinned at its CPU", func(s *Snapshot) { s.Apps = []AppWatch{{Name: "shop", CPUPct: 97}} }, "sec:app:shop", Warn},
		{"project ignores PORT", func(s *Snapshot) {
			s.Apps = []AppWatch{{Name: "shop", WrongPort: []string{"8081"}, ConfigPort: 8082}}
		}, "sec:app:shop", Warn},
		{"quiet project", func(s *Snapshot) { s.Apps = []AppWatch{{Name: "shop", Outbound: 3, OutboundIPs: 2, CPUPct: 12}} }, "sec:app:shop", OK},
		{"Cloudflare only, domain elsewhere", func(s *Snapshot) {
			s.Cloudflare = []CloudflareWatch{{Site: "shop", Domain: "shop.vn", Direct: []string{"shop.vn"}}}
		}, "web:cloudflare:shop", Crit},
		{"quiet PHP website", func(s *Snapshot) { s.PHPSites = []PHPWatch{{Site: "blog", Outbound: 4, OutboundIPs: 3, MailIPs: 1}} }, "sec:php:blog", OK},
		{"PHP website with too many files", func(s *Snapshot) { s.PHPSites = []PHPWatch{{Site: "blog", Partial: true}} }, "sec:php:blog", OK},
		{"PHP in an upload folder", func(s *Snapshot) {
			s.PHPSites = []PHPWatch{{Site: "blog", Uploads: []string{"/www/wwwroot/blog/uploads/x.php"}, UploadsAll: 1}}
		}, "sec:php:blog", Warn},
		{"PHP website runs a shell", func(s *Snapshot) { s.PHPSites = []PHPWatch{{Site: "blog", Strangers: []string{"sh"}, MailIPs: 40}} }, "sec:php:blog", Crit},
		{"PHP website opens a port", func(s *Snapshot) { s.PHPSites = []PHPWatch{{Site: "blog", Ports: []string{"5566"}}} }, "sec:php:blog", Crit},
		{"PHP website mines", func(s *Snapshot) { s.PHPSites = []PHPWatch{{Site: "blog", Mining: []string{"1.2.3.4:3333"}}} }, "sec:php:blog", Crit},
		{"PHP website sends spam", func(s *Snapshot) { s.PHPSites = []PHPWatch{{Site: "blog", MailIPs: 25}} }, "sec:php:blog", Warn},
		{"PHP website scans", func(s *Snapshot) { s.PHPSites = []PHPWatch{{Site: "blog", OutboundIPs: 150}} }, "sec:php:blog", Warn},
		{"no swap", func(s *Snapshot) { s.SwapTotalMB, s.SwapSuggestMB = 0, 2048 }, "sys:swap", Info},
		{"no swap possible", func(s *Snapshot) { s.SwapTotalMB = 0 }, "sys:swap", ""},
		{"DB refused connections", func(s *Snapshot) { s.MariaDB.RefusedConns = 3 }, "mdb:conns", Crit},
		{"DB connections high", func(s *Snapshot) { s.MariaDB.Conns = 85 }, "mdb:conns", Warn},
		{"DB password guessing", func(s *Snapshot) { s.MariaDB.DeniedLogins = 40 }, "mdb:auth", Warn},
		{"DB rights refused", func(s *Snapshot) { s.MariaDB.DeniedQueries = 148 }, "mdb:auth", Info},
		{"slow queries", func(s *Snapshot) { s.MariaDB.SlowQueries = 50 }, "mdb:slow", Warn},
		{"no backup", func(s *Snapshot) { s.MariaDB.LastBackupAge = -1 }, "mdb:backup", Warn},
		{"old backup", func(s *Snapshot) { s.MariaDB.LastBackupAge = 80 }, "mdb:backup", Warn},
		{"redis full, noeviction", func(s *Snapshot) { s.Redis.Policy, s.Redis.UsedMB = "noeviction", 250 }, "redis:mem", Crit},
		{"redis evicting", func(s *Snapshot) { s.Redis.UsedMB, s.Redis.Evicted = 250, 100 }, "redis:mem", Info},
		{"redis rejected", func(s *Snapshot) { s.Redis.Rejected = 1 }, "redis:conns", Crit},
		{"redis cannot save", func(s *Snapshot) { s.Redis.RDBStatus = "err" }, "redis:persist", Crit},
		{"redis auth guessing", func(s *Snapshot) { s.Redis.DeniedAuth = 25 }, "redis:auth", Warn},
		{"firewall down", func(s *Snapshot) { s.Security.FirewallUp = false }, "sec:firewall", Crit},
		{"panel guessing", func(s *Snapshot) { s.Security.PanelFails, s.Security.PanelFailIPs = 12, 2 }, "sec:panel", Warn},
		{"ssh scanning, keys only", func(s *Snapshot) { s.Security.SSHFails = 200 }, "sec:ssh", Info},
		{"task fine", func(s *Snapshot) { s.Tasks = []TaskWatch{{ID: 7, Name: "Ping", LastState: "ok"}} }, "task:7", OK},
		{"task never ran", func(s *Snapshot) { s.Tasks = []TaskWatch{{ID: 7, Name: "Ping"}} }, "task:7", OK},
		{"task failed", func(s *Snapshot) {
			s.Tasks = []TaskWatch{{ID: 7, Name: "Ping", LastState: "failed", LastError: "Máy chủ trả về 502"}}
		}, "task:7", Warn},
		{"scheduler stuck", func(s *Snapshot) { s.Tasks = []TaskWatch{{ID: 7, Name: "Ping", LastState: "ok", LateMin: 45}} }, "task:7", Crit},
		{"ssh guessing, passwords on", func(s *Snapshot) { s.Security.SSHFails, s.Security.SSHPassword = 200, true }, "sec:ssh", Warn},
	}
	for _, tc := range cases {
		s := healthy()
		tc.edit(&s)
		cs := Evaluate(s)
		c := find(cs, tc.key)
		if c.Level != tc.level {
			t.Errorf("%s: %s is %s (%s), want %s", tc.name, tc.key, c.Level, c.Title, tc.level)
		}
		if Problem(c.Level) && (c.Detail == "" || c.Hint == "") {
			t.Errorf("%s: a problem must say why and what to do: %+v", tc.name, c)
		}
		if cs[0].Level != WorstLevel(cs) {
			t.Errorf("%s: checks are not worst first", tc.name)
		}
	}
}

func TestClockAndFirewallFixes(t *testing.T) {
	no := false
	cases := []struct {
		cause, level, fix, cmd string
	}{
		{"", Warn, FixTimeSync, "timedatectl set-ntp true"},
		{ClockOff, Warn, FixTimeSync, "timedatectl set-ntp true"},
		// set-ntp alone fails without an NTP client: the fix installs one.
		{ClockNoService, Warn, FixTimeSync, "apt-get install systemd-timesyncd && timedatectl set-ntp true"},
		{ClockWaiting, Warn, FixTimeSync, "systemctl restart systemd-timesyncd"},
		// Nothing to do inside a container: not a problem to fix.
		{ClockContainer, Info, "", ""},
	}
	for _, tc := range cases {
		s := healthy()
		s.TimeSynced, s.TimeCause = &no, tc.cause
		c := find(Evaluate(s), "sys:time")
		if c.Level != tc.level {
			t.Errorf("%q: level %s, want %s", tc.cause, c.Level, tc.level)
		}
		switch {
		case tc.fix == "" && c.Fix != nil:
			t.Errorf("%q: unexpected fix %+v", tc.cause, c.Fix)
		case tc.fix != "" && (c.Fix == nil || c.Fix.ID != tc.fix || c.Fix.Command != tc.cmd):
			t.Errorf("%q: fix %+v, want %s %q", tc.cause, c.Fix, tc.fix, tc.cmd)
		}
	}
	// NTP blocked, the panel keeping the clock right over HTTPS: no warning.
	s := healthy()
	s.TimeSynced, s.TimeCause, s.TimeByHTTPS = &no, ClockWaiting, true
	if c := find(Evaluate(s), "sys:time"); c.Level != Info || c.Fix != nil {
		t.Errorf("clock kept over HTTPS: %+v", c)
	}
	// Once synchronised, the warning and its fix are gone.
	if c := find(Evaluate(healthy()), "sys:time"); c.Level != OK || c.Fix != nil {
		t.Errorf("synced clock: %+v", c)
	}

	s = healthy()
	s.Security.FirewallUp = false
	if c := find(Evaluate(s), "sec:firewall"); c.Fix == nil || c.Fix.ID != FixFirewallApply || c.Fix.Confirm == "" {
		t.Errorf("firewall down: fix %+v", c.Fix)
	}
	if c := find(Evaluate(healthy()), "sec:firewall"); c.Fix != nil {
		t.Errorf("firewall up still offers a fix")
	}
}

func TestParseSSH(t *testing.T) {
	cases := []struct {
		msg        string
		ok, parsed bool
		ip, user   string
	}{
		{"Accepted publickey for root from 203.0.113.9 port 51234 ssh2: ED25519 SHA256:abc", true, true, "203.0.113.9", "root"},
		{"Accepted password for deploy from 2001:db8::7 port 40000 ssh2", true, true, "2001:db8::7", "deploy"},
		{"Failed password for root from 198.51.100.4 port 3022 ssh2", false, true, "198.51.100.4", "root"},
		{"Failed password for invalid user admin from 198.51.100.4 port 3022 ssh2", false, true, "198.51.100.4", "admin"},
		{"Invalid user oracle from 198.51.100.5 port 41000", false, true, "198.51.100.5", "oracle"},
		{"Connection closed by authenticating user root 198.51.100.6 port 5000 [preauth]", false, true, "198.51.100.6", "root"},
		{"Disconnected from invalid user x 198.51.100.7 port 5000 [preauth]", false, false, "", ""},
		{"Connection closed by invalid user ubnt 198.51.100.8 port 5000 [preauth]", false, true, "198.51.100.8", "ubnt"},
		{"error: maximum authentication attempts exceeded for root from 198.51.100.9 port 22 ssh2 [preauth]", false, true, "198.51.100.9", "root"},
		{"Invalid user  from 198.51.100.10 port 1", false, true, "198.51.100.10", ""},
		{"Server listening on 0.0.0.0 port 22.", false, false, "", ""},
		{"Failed password for root from not-an-ip port 22 ssh2", false, false, "", ""},
		{"Accepted publickey for root from ::ffff:203.0.113.1 port 1 ssh2", true, true, "203.0.113.1", "root"},
		// A login name is whatever the client sent, spaces included. One
		// that imitates the end of a log line must not move the blame: the
		// address is the one sshd appended, at the very end.
		{"Invalid user root from 8.8.8.8 port 1 from 198.51.100.9 port 43210", false, true, "198.51.100.9", "root from 8.8.8.8 port 1"},
		{"Failed password for invalid user root from 8.8.8.8 port 1 from 198.51.100.9 port 43210 ssh2", false, true, "198.51.100.9", "root from 8.8.8.8 port 1"},
		{"Failed none for invalid user a from 1.1.1.1 port 7 ssh2:  from 198.51.100.9 port 43210 ssh2", false, true, "198.51.100.9", "a from 1.1.1.1 port 7 ssh2: "},
		{"Connection closed by invalid user x 8.8.8.8 port 1 [preauth] 198.51.100.9 port 43210 [preauth]", false, true, "198.51.100.9", "x 8.8.8.8 port 1 [preauth]"},
		{"error: maximum authentication attempts exceeded for invalid user r from 8.8.8.8 port 1 ssh2 from 198.51.100.9 port 22 ssh2 [preauth]", false, true, "198.51.100.9", "r from 8.8.8.8 port 1 ssh2"},
		// A name cannot turn a failure into a success either: the line is
		// what its first word says it is.
		{"Invalid user Accepted password for root from 8.8.8.8 port 1 ssh2 from 198.51.100.9 port 5", false, true, "198.51.100.9", "Accepted password for root from 8.8.8.8 port 1 ssh2"},
		// Nothing may follow what sshd prints after the port.
		{"Invalid user oracle from 198.51.100.5 port 41000 and more", false, false, "", ""},
		{"Failed password for root from 198.51.100.4 port 3022 ssh2 trailing", false, false, "", ""},
		{"Accepted password for root from 8.8.8.8 port 1 ssh2x", true, false, "", ""},
	}
	for _, tc := range cases {
		ev, ok := ParseSSH(tc.msg)
		if ok != tc.parsed {
			t.Errorf("%q: parsed=%v, want %v", tc.msg, ok, tc.parsed)
			continue
		}
		if !ok {
			continue
		}
		if ev.OK != tc.ok || ev.Addr.String() != tc.ip || ev.User != tc.user {
			t.Errorf("%q: got %+v", tc.msg, ev)
		}
	}
}

func TestTextIsVietnamese(t *testing.T) {
	s := healthy()
	s.Disks[0].UsedPct = 99
	c := find(Evaluate(s), "disk:/")
	if !strings.Contains(c.Title, "đầy") {
		t.Errorf("title %q", c.Title)
	}
}

func TestTrafficChecks(t *testing.T) {
	get := func(tw TrafficWatch) string {
		for _, c := range trafficChecks([]TrafficWatch{tw}) {
			if c.Key == "traffic:shop" && c.Level == Warn {
				return c.Title
			}
		}
		return ""
	}
	base := TrafficWatch{Site: "shop", Domain: "shop.vn", Req: 600, TopIP: "203.0.113.9", TopIPReq: 50, Baseline: 100}
	if got := get(base); got != "" {
		t.Errorf("normal traffic: %q", got)
	}
	one := base
	one.Req, one.TopIPReq = 3000, 2000
	if got := get(one); !strings.Contains(got, "Một địa chỉ IP") {
		t.Errorf("one address: %q", got)
	}
	spike := base
	spike.Req = 2600 // 520/min against 100
	if got := get(spike); !strings.Contains(got, "đột biến") {
		t.Errorf("spike: %q", got)
	}
	spike.Usual, spike.Limit = 300, 900 // learned: evenings are like that
	if got := get(spike); got != "" {
		t.Errorf("a usual evening: %q", got)
	}
	spike.Limit = 500
	if got := get(spike); !strings.Contains(got, "đột biến") {
		t.Errorf("spike over the learned limit: %q", got)
	}
	spike.Suspects, spike.SuspectIP, spike.SuspectRPM = 1, "203.0.113.9", 700
	if got := get(spike); !strings.Contains(got, "nghi tấn công") {
		t.Errorf("suspect: %q", got)
	}
	spike.Suspects, spike.Limit = 0, 0
	spike.Baseline = -1 // not known yet
	if got := get(spike); got != "" {
		t.Errorf("spike without a baseline: %q", got)
	}
	errs := base
	errs.S5 = 200
	if got := get(errs); !strings.Contains(got, "5xx") {
		t.Errorf("errors: %q", got)
	}
	cs := trafficChecks(nil)
	if len(cs) != 1 || cs[0].Key != "traffic" || cs[0].Level != OK {
		t.Errorf("all normal: %+v", cs)
	}
	if cs := Evaluate(Snapshot{}); func() bool {
		for _, c := range cs {
			if c.Key == "traffic" {
				return true
			}
		}
		return false
	}() {
		t.Error("a traffic check without nginx")
	}
}

func TestSigns(t *testing.T) {
	find := func(s Snapshot, key string) rpc.HealthCheck {
		t.Helper()
		for _, c := range Evaluate(s) {
			if c.Key == key {
				return c
			}
		}
		t.Fatalf("no %s", key)
		return rpc.HealthCheck{}
	}
	a := find(Snapshot{Apps: []AppWatch{{Name: "x", Strangers: []string{"sh"}, ExtraPorts: []string{"4444", "40001", "50002"}, Outbound: 400, OutboundIPs: 3}}}, "sec:app:x")
	if got := strings.Join(Signs(a), " "); got != "run:sh port:4444 port:any outbound:" {
		t.Errorf("project: %s", got)
	}
	p := find(Snapshot{PHPSites: []PHPWatch{{Site: "w", Domain: "w.vn", Mining: []string{"1.2.3.4:3333"}, Uploads: []string{"/a.php", "/b.php"}, UploadsAll: 5}}}, "sec:php:w")
	if got := strings.Join(Signs(p), " "); got != "mining: upload:/a.php upload:/b.php uploads:5" {
		t.Errorf("php: %s", got)
	}
	if got := Signs(rpc.HealthCheck{Title: "T"}); len(got) != 1 || got[0] != "T" {
		t.Errorf("plain: %v", got)
	}
}

func TestSiteDown(t *testing.T) {
	level := map[string]string{}
	for _, c := range Evaluate(Snapshot{SitesChecked: 3, Down: []SiteDown{{Site: "a", Domain: "a.vn", What: "lỗi 502", PHP: true}, {Site: "b", Domain: "b.vn", Project: "p", Off: true}}}) {
		level[c.Key] = c.Level
	}
	if level["web:down:a"] != Crit || level["web:down:b"] != Info {
		t.Errorf("%v", level)
	}
	if _, ok := level["web:down"]; ok {
		t.Error("says all websites answer")
	}
}
