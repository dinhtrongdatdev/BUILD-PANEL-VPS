package core

import (
	"context"
	"testing"
	"time"

	"vpanel/internal/health"
	"vpanel/internal/rpc"
	"vpanel/internal/traffic"
)

func TestWatchKeepsWebsitesAndProjects(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()
	ctx := context.Background()
	c := h.core
	h.now = time.Unix(h.now.Unix()/900*900, 0)
	c.traffic.SetClock(func() time.Time { return h.now })
	for _, q := range []string{
		`INSERT INTO sites(name, settings, created_at) VALUES ('shopweb', '{"name":"shopweb","domains":["shop.vn"],"kind":"project","project":"shop"}', 1)`,
		`INSERT INTO sites(name, settings, created_at) VALUES ('idle', '{"name":"idle","domains":["*.idle.vn"],"kind":"static"}', 1)`,
		`INSERT INTO projects(name, settings, created_at) VALUES ('shop', '{"name":"shop","port":8101,"memory_max_mb":512}', 1)`,
		`INSERT INTO projects(name, settings, created_at) VALUES ('off', '{"name":"off","port":8102,"runtime":"node"}', 1)`,
	} {
		if _, err := h.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	units := func(shop string) []health.Unit {
		return []health.Unit{{Key: "app:shop", State: shop, Wanted: true}, {Key: "app:off", State: "stopped"}}
	}
	c.mon.appRes["shop"] = appRes{memMB: 300, cpuPct: 20}
	start := h.now
	// Twenty minutes: ten requests in each, two of them fail; for the last
	// five the website does not answer and its project is down.
	for i := range 20 {
		h.now = start.Add(time.Duration(i) * time.Minute)
		for n := range 10 {
			e := traffic.Entry{Time: h.now, IP: "203.0.113.9", Status: 200, Bytes: 100, Dur: 0.1}
			if n < 2 {
				e.Status = 502
			}
			c.traffic.Add("shopweb", e)
		}
		if i < 15 {
			c.sites.set("shopweb", "", h.now)
			c.noteUnits(h.now, units("running"), nil)
		} else {
			c.sites.set("shopweb", "lỗi 502", h.now)
			c.sites.set("shopweb", "lỗi 502", h.now)
			c.noteUnits(h.now, units("failed"), nil)
		}
		c.storeMetrics(ctx, h.now, health.Snapshot{}, -1, -1)
		c.storeWatch(ctx, h.now)
		c.storeWatch(ctx, h.now) // the same minute again adds nothing
	}
	var req, s5, rows int
	var ms, mem, cpu float64
	if err := h.db.QueryRow("SELECT SUM(req), SUM(s5), COUNT(*), SUM(ms) FROM watch_points WHERE step = 60 AND kind = 0").Scan(&req, &s5, &rows, &ms); err != nil {
		t.Fatal(err)
	}
	if rows != 18 || req != 180 || s5 != 36 || ms < 17999 || ms > 18001 {
		t.Fatalf("minutes: rows %d, req %d, s5 %d, ms %v", rows, req, s5, ms)
	}
	if err := h.db.QueryRow("SELECT SUM(req) FROM watch_points WHERE step = 900 AND kind = 0").Scan(&req); err != nil || req != 180 {
		t.Fatalf("quarters: %d (%v)", req, err)
	}
	if err := h.db.QueryRow("SELECT AVG(mem), AVG(cpu) FROM watch_points WHERE step = 900 AND kind = 1 AND name = 'shop'").Scan(&mem, &cpu); err != nil || mem != 300 || cpu != 20 {
		t.Fatalf("project: mem %v, cpu %v (%v)", mem, cpu, err)
	}

	for _, r := range []string{"", "1h", "24h", "7d", "30d"} {
		b, err := call[rpc.BoardReq, rpc.Board](h, rpc.MBoard, m, &rpc.BoardReq{Range: r})
		if err != nil {
			t.Fatal(r, err)
		}
		if len(b.T) != len(b.Req) || len(b.T) != len(b.CPU) || len(b.Items) != 4 || b.Since == 0 {
			t.Fatalf("%q: %d points, %d req, %d items, since %d", r, len(b.T), len(b.Req), len(b.Items), b.Since)
		}
		if b.Req[0] != nil {
			t.Fatalf("%q: a figure from before anything was kept: %v", r, *b.Req[0])
		}
	}
	b, err := call[rpc.BoardReq, rpc.Board](h, rpc.MBoard, m, &rpc.BoardReq{Range: "1h"})
	if err != nil {
		t.Fatal(err)
	}
	full := 0
	for _, v := range b.Req {
		if v != nil && *v == 10 {
			full++
		}
	}
	if full < 17 || b.Now.Req == nil || *b.Now.Req != 10 || *b.Now.Err != 20 || *b.Now.MS != 100 {
		t.Fatalf("1h: %d full minutes, now %+v", full, b.Now)
	}
	items := map[string]rpc.BoardItem{}
	for _, it := range b.Items {
		items[it.Kind+":"+it.Name] = it
	}
	web, shop, off, idle := items["site:shopweb"], items["project:shop"], items["project:off"], items["site:idle"]
	// 15 of the minutes stored were up; the first ones wait for the log.
	if len(web.Days) != 30 || web.Days[29] <= 0 || web.Days[29] >= 100 || web.Up != web.Days[29] || web.Days[28] != -1 {
		t.Fatalf("website's days: %+v", web)
	}
	if web.Title != "shop.vn" || web.Err != 20 || web.MS != 100 || web.Req != 10 {
		t.Fatalf("website: %+v", web)
	}
	if shop.Up != web.Up || shop.MemMax != 512 || len(shop.Domains) != 1 || shop.Domains[0] != "shop.vn" || shop.Type != "go" {
		t.Fatalf("project: %+v", shop)
	}
	if off.State != "stopped" || off.Up != -1 || idle.State != "unknown" || idle.Up != -1 {
		t.Fatalf("stopped %+v, wildcard only %+v", off, idle)
	}

	// Restarting the panel does not count what is stored already.
	c.watch = watchState{}
	c.storeWatch(ctx, h.now)
	if err := h.db.QueryRow("SELECT SUM(req) FROM watch_points WHERE step = 900 AND kind = 0").Scan(&req); err != nil || req != 180 {
		t.Fatalf("after a restart: %d (%v)", req, err)
	}

	c.dropSiteState(ctx, "shopweb")
	if err := h.db.QueryRow("SELECT (SELECT COUNT(*) FROM watch_points WHERE kind = 0) + (SELECT COUNT(*) FROM watch_days WHERE kind = 0)").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("history of a deleted website: %d rows (%v)", rows, err)
	}
}

func TestBoardProblemsAndEvents(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()
	ctx := context.Background()
	if _, err := h.db.Exec(`INSERT INTO sites(name, settings, created_at) VALUES ('blog', '{"name":"blog","domains":["blog.vn"],"kind":"static"}', 1)`); err != nil {
		t.Fatal(err)
	}
	h.core.record(ctx, nil, "project.restart", "shop", "", true)
	h.core.record(ctx, nil, "project.restart", "shop", "không chạy", false)
	h.core.record(ctx, nil, "auth.login", "admin", "", true)
	if _, err := h.db.Exec("UPDATE audit SET ts = ?", h.now.Unix()-30); err != nil { // the log has a clock of its own
		t.Fatal(err)
	}
	if _, err := h.db.Exec(`INSERT INTO incidents(key, level, place, title, value, started, ended) VALUES
		('a', 'crit', 'Website blog.vn', 'Website không hoạt động', '', ?1 - 600, ?1 - 60), ('b', 'warn', 'Ổ đĩa /', 'Sắp đầy', '', ?1 - 9000, 0)`, h.now.Unix()); err != nil {
		t.Fatal(err)
	}
	h.core.mon.mu.Lock()
	h.core.mon.last = &rpc.HealthResp{CheckedAt: h.now.Unix(), Checks: []rpc.HealthCheck{
		{Key: "x", Level: "warn", Title: "Chậm", Link: "/health/traffic?site=blog"},
		{Key: "y", Level: "crit", Title: "Không hoạt động", Link: "/websites/blog"},
	}}
	h.core.mon.mu.Unlock()
	b, err := call[rpc.BoardReq, rpc.Board](h, rpc.MBoard, m, &rpc.BoardReq{Range: "1h"})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Items) != 1 || b.Items[0].State != "crit" || b.Items[0].Problem != "Không hoạt động" {
		t.Fatalf("items: %+v", b.Items)
	}
	if len(b.Events) != 3 || b.Events[0].Kind != "audit" || b.Events[0].Action != "project.restart" || b.Events[1].Kind != "solved" || b.Events[2].Kind != "problem" {
		t.Fatalf("events: %+v", b.Events)
	}
	_, err = call[rpc.BoardReq, rpc.Board](h, rpc.MBoard, m, &rpc.BoardReq{Range: "1y"})
	wantCode(t, err, 400, "invalid")
}
