package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"vpanel/internal/health"
	"vpanel/internal/rpc"
	"vpanel/internal/store"
)

// seedWatch: the project "shop" with its website, and the PHP website "blog".
func seedWatch(t *testing.T, h *harness) {
	t.Helper()
	for _, q := range []string{
		`INSERT INTO sites(name, settings, created_at) VALUES ('shopweb', '{"name":"shopweb","domains":["shop.vn"],"kind":"project","project":"shop"}', 1)`,
		`INSERT INTO sites(name, settings, created_at) VALUES ('blog', '{"name":"blog","domains":["blog.vn"],"kind":"php"}', 1)`,
		`INSERT INTO projects(name, settings, created_at) VALUES ('shop', '{"name":"shop","port":8101,"memory_max_mb":512}', 1)`,
	} {
		if _, err := h.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMonitorItemUsageIncident(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()
	ctx, c := context.Background(), h.core
	h.now = time.Unix(h.now.Unix()/3600*3600, 0)
	seedWatch(t, h)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := h.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	now := h.now.Unix()
	exec("INSERT INTO settings(key, value) VALUES (?, ?)", store.KeyWatchSince, now-10*86400)
	// Two hours by the minute; in the last twenty minutes the project
	// works hard and its website fails.
	for i := int64(120); i > 2; i-- {
		at, cpu, s5 := now-i*60, 20.0, 0
		if i <= 20 {
			cpu, s5 = 90, 5
		}
		exec("INSERT INTO metrics(t, cpu, mem, swap, load, disk, rx, tx, dread, dwrite, db_conns, redis_mem, fails) VALUES (?, ?, 50, 0, 1, 40, 0, 0, 0, 0, 0, 0, 0)", at, cpu)
		for _, step := range []int64{60, 900} {
			for _, x := range []struct {
				kind     int
				name     string
				req, s5  int
				cpu, mem float64
			}{{0, "shopweb", 10, s5, -1, -1}, {0, "blog", 2, 0, 5, 80}, {1, "shop", 0, 0, cpu, 300}, {2, "mariadb", 0, 0, 7, 900}} {
				exec(`INSERT INTO watch_points(step, t, kind, name, n, req, s4, s5, bytes, ms, timed, cpu, mem) VALUES (?, ?, ?, ?, 1, ?, 0, ?, 0, ?, ?, ?, ?)
ON CONFLICT(step, t, kind, name) DO UPDATE SET cpu = (cpu * n + excluded.cpu) / (n + 1), n = n + 1, req = req + excluded.req, s5 = s5 + excluded.s5, ms = ms + excluded.ms, timed = timed + excluded.timed`,
					step, at/step*step, x.kind, x.name, x.req, x.s5, x.req*200, x.req, x.cpu, x.mem)
			}
		}
	}
	today := dayOf(h.now)
	exec("INSERT INTO watch_days(kind, name, day, minutes, down) VALUES (0, 'shopweb', ?, 100, 10), (0, 'shopweb', ?, 1000, 0)", today, today-3)

	call2 := &rpc.Call{Meta: rpc.Meta{ClientIP: adminIP}}
	h.now = time.Unix(now-25*60, 0)
	c.trackIncidents(ctx, []rpc.HealthCheck{{Key: "ssl:blog", Where: "Website blog.vn", Title: "Chứng chỉ sắp hết hạn", Level: health.Warn, Link: "/websites/blog"}}, h.now)
	h.now = time.Unix(now-20*60, 0)
	ssl := rpc.HealthCheck{Key: "ssl:blog", Where: "Website blog.vn", Title: "Chứng chỉ sắp hết hạn", Level: health.Warn, Link: "/websites/blog"}
	down := rpc.HealthCheck{Key: "web:down:shopweb", Where: "Website shop.vn", Title: "Website không hoạt động", Level: health.Crit, Link: "/websites/shopweb", Hint: "Xem nhật ký"}
	checks := []rpc.HealthCheck{ssl, down}
	c.trackIncidents(ctx, checks, h.now)
	if checks[1].Incident == 0 {
		t.Fatal("a problem does not say which incident it is")
	}
	h.now = time.Unix(now, 0)

	it, err := call[rpc.WatchItemReq, rpc.WatchItem](h, rpc.MWatchItem, m, &rpc.WatchItemReq{Kind: "site", Name: "shopweb", Range: "1h"})
	if err != nil {
		t.Fatal(err)
	}
	if it.UsedBy != "shop" || !it.HasUse || it.MemMax != 512 || it.Item.Title != "shop.vn" || len(it.Incidents) != 1 || len(it.Uptime) != 3 {
		t.Fatalf("item: %+v", it)
	}
	if u := it.Uptime; u[0].Up != 90 || u[0].Down != 10 || u[1].Down != 10 || u[1].Up < 99 || u[2].Days != 30 {
		t.Fatalf("uptime: %+v", u)
	}
	i := len(it.T) - 10
	if *it.Req[i] != 10 || *it.Err5[i] != 50 || *it.MS[i] != 200 || *it.CPU[i] != 90 || *it.Mem[i] != 300 || *it.CPU[5] != 20 {
		t.Fatalf("lines at %d: %v %v %v %v %v", i, *it.Req[i], *it.Err5[i], *it.MS[i], *it.CPU[i], *it.Mem[i])
	}
	// The last week is made of quarters of an hour.
	it, err = call[rpc.WatchItemReq, rpc.WatchItem](h, rpc.MWatchItem, m, &rpc.WatchItemReq{Kind: "project", Name: "shop", Range: "7d"})
	if err != nil || len(it.T) != 169 || it.Req[167] == nil || *it.Req[167] != 10 || it.UsedBy != "" {
		t.Fatalf("project over a week: %d points, %+v (%v)", len(it.T), it.Item, err)
	}
	for _, req := range []rpc.WatchItemReq{{Kind: "site", Name: "nope"}, {Kind: "project", Name: "shopweb"}, {Kind: "x", Name: "shop"}} {
		_, err := call[rpc.WatchItemReq, rpc.WatchItem](h, rpc.MWatchItem, m, &req)
		wantCode(t, err, 404, "not_found")
	}
	_, err = call[rpc.WatchItemReq, rpc.WatchItem](h, rpc.MWatchItem, m, &rpc.WatchItemReq{Kind: "site", Name: "blog", Range: "1y"})
	wantCode(t, err, 400, "invalid")

	// Who made the server busy in the last twenty minutes.
	u, err := call[rpc.WatchUsageReq, rpc.WatchUsage](h, rpc.MWatchUsage, m, &rpc.WatchUsageReq{From: now - 20*60, To: now - 3*60})
	if err != nil || len(u.Items) != 4 || u.CPU == nil || *u.CPU != 90 {
		t.Fatalf("usage: %+v (%v)", u, err)
	}
	if a := u.Items; a[0].Name != "shop" || a[0].CPU != 90 || a[0].Domains[0] != "shop.vn" || a[1].Title != "MariaDB" || a[2].Name != "blog" || a[2].CPU != 5 ||
		a[3].Name != "shopweb" || a[3].CPU != -1 || a[3].Err != 50 || a[3].WorkSec != 34 {
		t.Fatalf("usage in order: %+v", a)
	}
	for _, req := range []rpc.WatchUsageReq{{}, {From: now, To: now - 60}, {From: now - 40*86400, To: now}} {
		_, err := call[rpc.WatchUsageReq, rpc.WatchUsage](h, rpc.MWatchUsage, m, &req)
		wantCode(t, err, 400, "invalid")
	}

	// The incident: what was changed before it, who was busy, what failed.
	c.record(ctx, call2, "project.update", "shop", "RAM 512 MB → 256 MB; chạy", true)
	c.record(ctx, call2, "project.update", "other", "không liên quan", true)
	c.record(ctx, call2, "site.rate_limit", "blog, shopweb", "60/phút", true)
	exec("DROP TRIGGER IF EXISTS audit_no_update")
	exec("UPDATE audit SET ts = ? WHERE action IN ('project.update', 'site.rate_limit')", now-30*60)
	d, err := call[rpc.IncidentReq, rpc.IncidentDetail](h, rpc.MIncident, m, &rpc.IncidentReq{ID: checks[1].Incident})
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != "site" || d.Name != "shopweb" || d.Project != "shop" || d.Resolved || d.BadReq != 90 || d.Hint != "Xem nhật ký" || len(d.Sites) != 1 {
		t.Fatalf("incident: %+v", d)
	}
	if len(d.Changes) != 2 || len(d.Usage.Items) != 4 || len(d.Series.T) != len(d.HostCPU) || len(d.Events) != 1 {
		t.Fatalf("around it: changes %+v, events %+v, %d users", d.Changes, d.Events, len(d.Usage.Items))
	}
	_, err = call[rpc.IncidentReq, rpc.IncidentDetail](h, rpc.MIncident, m, &rpc.IncidentReq{ID: 999})
	wantCode(t, err, 404, "not_found")
	if _, err := call[rpc.IncidentReq, rpc.IncidentLogResp](h, rpc.MIncidentLog, m, &rpc.IncidentReq{ID: checks[1].Incident}); err != nil {
		t.Fatal(err)
	}
}

func TestTargetOf(t *testing.T) {
	for _, x := range [][4]string{
		{"/websites/a", "rule:1:site:a", "site", "a"},
		{"/health/traffic?site=a", "traffic:a", "site", "a"},
		{"/projects/p", "app:p:2", "project", "p"},
		{"", "app:p:2", "project", "p"},
		{"", "web:down:a", "site", "a"},
		{"/websites", "web:down", "", ""},
		{"/system?tab=info", "sys:cpu", "", ""},
		{"", "sys:cpu", "", ""},
	} {
		if k, n := targetOf(x[0], x[1]); k != x[2] || n != x[3] {
			t.Errorf("%v: %q %q", x, k, n)
		}
	}
}

func TestFileLogTimes(t *testing.T) {
	p := filepath.Join(t.TempDir(), "log")
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local)
	php := at.UTC()
	os.WriteFile(p, []byte(
		"2026/12/24 09:00:00 [error] 1#1: too early\n"+
			"2026/12/24 10:00:05 [error] 1#1: upstream timed out\n"+
			"2026/12/24 10:00:06 [warn] 1#1: buffered\n"), 0o600)
	got := fileLog(p, "nginx", at.Unix(), at.Unix()+60, nginxLogTime)
	if len(got) != 2 || got[0].Priority != 3 || got[1].Priority != 4 || got[0].Time != (at.Unix()+5)*1000 {
		t.Fatalf("nginx: %+v", got)
	}
	os.WriteFile(p, []byte("["+php.Format("02-Jan-2006 15:04:05")+" UTC] PHP Fatal error:  x\nStack trace:\n#0 main\n"), 0o600)
	if got = fileLog(p, "PHP", at.Unix(), at.Unix()+60, phpLogTime); len(got) != 3 || got[0].Priority != 3 {
		t.Fatalf("php: %+v", got)
	}
	stamp := at.Format("[02/Jan/2006:15:04:05 -0700]")
	os.WriteFile(p, []byte("1.1.1.1 - - "+stamp+" \"GET / HTTP/2.0\" 200 5\n1.1.1.1 - - "+stamp+" \"GET /x HTTP/2.0\" 502 5\n"), 0o600)
	if got = fileLog(p, "nginx", at.Unix(), at.Unix()+60, badAccess); len(got) != 1 {
		t.Fatalf("access: %+v", got)
	}
}
