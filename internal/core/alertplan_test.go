package core

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vpanel/internal/health"
	"vpanel/internal/notify"
	"vpanel/internal/rpc"
	"vpanel/internal/store"
	"vpanel/internal/traffic"
)

func TestAlertPlan(t *testing.T) {
	h := newHarness(t)
	seedWatch(t, h)
	c, ctx, who := h.core, context.Background(), &rpc.Call{Meta: rpc.Meta{ClientIP: adminIP}}
	y, mo, d := h.now.Date()
	h.now = time.Date(y, mo, d, 12, 0, 0, 0, time.Local)
	c.traffic.SetClock(func() time.Time { return h.now })
	oldT, oldE, oldB := sendTelegram, sendEmail, bootIDPath
	t.Cleanup(func() { sendTelegram, sendEmail, bootIDPath = oldT, oldE, oldB })
	bootIDPath = filepath.Join(t.TempDir(), "none")
	var tele, mail []string
	sendTelegram = func(_ context.Context, _ *http.Client, _, _, text string) error {
		tele = append(tele, text)
		return nil
	}
	sendEmail = func(_ context.Context, _ *net.Dialer, _ notify.EmailConf, _, text string) error {
		mail = append(mail, text)
		return nil
	}
	if _, err := c.alertsSet(ctx, who, &rpc.AlertsConf{TelegramOn: true, TelegramToken: testToken, TelegramChat: "42", Level: "crit", Resolved: true,
		EmailOn: true, EmailTo: "a@example.com", EmailFrom: "b@example.com", SMTPHost: "smtp.example.com", SMTPPort: 587}); err != nil {
		t.Fatal(err)
	}
	set := func(f func(p *rpc.AlertPlan)) *rpc.AlertPlan {
		t.Helper()
		p := c.loadPlan(ctx)
		f(&p)
		out, err := c.planSet(ctx, who, &p)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for name, bad := range map[string]func(p *rpc.AlertPlan){
		"unknown site": func(p *rpc.AlertPlan) {
			p.Rules = []rpc.AlertRule{{Metric: "ms", Scope: "site:nope", Value: 2000, Minutes: 5}}
		},
		"wrong metric": func(p *rpc.AlertPlan) {
			p.Rules = []rpc.AlertRule{{Metric: "ms", Scope: "projects", Value: 2000, Minutes: 5}}
		},
		"too much": func(p *rpc.AlertPlan) {
			p.Rules = []rpc.AlertRule{{Metric: "err", Scope: "sites", Value: 101, Minutes: 5}}
		},
		"too long": func(p *rpc.AlertPlan) {
			p.Rules = []rpc.AlertRule{{Metric: "err", Scope: "sites", Value: 5, Minutes: 61}}
		},
		"quiet":         func(p *rpc.AlertPlan) { p.Quiet = rpc.QuietHours{On: true, From: "25:00", To: "06:00"} },
		"quiet all day": func(p *rpc.AlertPlan) { p.Quiet = rpc.QuietHours{On: true, From: "06:00", To: "06:00"} },
		"hour":          func(p *rpc.AlertPlan) { p.Hour = 24 },
		"maintenance of": func(p *rpc.AlertPlan) {
			p.Maintenance = []rpc.Maintenance{{Targets: []string{"site:x"}, Until: h.now.Unix() + 60}}
		},
		"for a year": func(p *rpc.AlertPlan) { p.Maintenance = []rpc.Maintenance{{Until: h.now.Unix() + 365*86400}} },
	} {
		p := c.loadPlan(ctx)
		bad(&p)
		if _, err := c.planSet(ctx, who, &p); err == nil {
			t.Errorf("%s accepted", name)
		}
	}

	v := set(func(p *rpc.AlertPlan) {
		p.Rules = []rpc.AlertRule{
			{On: true, Metric: "ms", Scope: "site:shopweb", Value: 2000, Minutes: 5, Level: "warn", Channel: "telegram"},
			{On: true, Metric: "none", Scope: "site:blog", Minutes: 10, Level: "warn"},
			{On: true, Metric: "mem", Scope: "projects", Value: 80, Minutes: 3, Level: "crit"},
			{Metric: "err", Scope: "sites", Value: 5, Minutes: 5},
		}
	})
	if len(v.Rules) != 4 || v.Rules[0].ID == "" || len(v.Channels) != 2 || v.Zone == "" {
		t.Fatalf("plan: %+v", v)
	}
	// tick is one minute: a request to each website, slow or not.
	tick := func(slow float64, blog bool, mem float64) []rpc.HealthCheck {
		h.now = h.now.Add(time.Minute)
		at := h.now.Add(-time.Minute)
		c.traffic.Add("shopweb", traffic.Entry{Time: at, IP: "203.0.113.9", Status: 200, Dur: slow})
		if blog {
			c.traffic.Add("blog", traffic.Entry{Time: at, IP: "203.0.113.9", Status: 200, Dur: 0.1})
		}
		c.mon.mu.Lock()
		c.mon.appUp["shop"], c.mon.appRes["shop"] = true, appRes{cpuPct: 10, memMB: mem}
		c.mon.mu.Unlock()
		out := c.ruleChecks(ctx, h.now, health.Snapshot{})
		c.trackIncidents(ctx, out, h.now)
		return out
	}
	for range 12 {
		if got := tick(0.2, true, 100); len(got) != 0 {
			t.Fatalf("nothing is wrong: %+v", got)
		}
	}
	var got []rpc.HealthCheck
	for range 6 {
		got = tick(3.4, true, 100)
	}
	if len(got) != 1 || got[0].Link != "/websites/shopweb" || got[0].Level != "warn" || !strings.Contains(got[0].Value, "3,4 giây trong 5 phút") {
		t.Fatalf("slow website: %+v", got)
	}
	run := func(wantT, wantM int, what string) {
		t.Helper()
		tele, mail = nil, nil
		if err := c.runAlerts(ctx); err != nil {
			t.Fatal(what, err)
		}
		if len(tele) != wantT || len(mail) != wantM {
			t.Fatalf("%s: telegram %q, email %q", what, tele, mail)
		}
	}
	// Told at once, on its own channel, although only the critical is wanted
	// otherwise.
	run(1, 0, "rule")
	var told int64
	if h.db.QueryRow("SELECT told FROM incidents WHERE key LIKE 'rule:%'").Scan(&told); told != h.now.Unix() {
		t.Fatalf("told %d", told)
	}

	// After a restart of the panel what is open stays open until enough is known.
	c.traffic.SetClock(func() time.Time { return h.now })
	if got = c.ruleChecks(ctx, h.now, health.Snapshot{}); len(got) != 1 || !strings.Contains(got[0].Value, "2,1 giây") {
		t.Fatalf("just restarted: %+v", got)
	}
	for range 12 {
		got = tick(0.2, true, 100)
	}
	if len(got) != 0 {
		t.Fatalf("fast again: %+v", got)
	}
	run(1, 0, "solved, on the same channel")

	// Quiet hours keep the warnings back, not the critical.
	h.now = time.Date(y, mo, d, 23, 0, 0, 0, time.Local)
	c.traffic.SetClock(func() time.Time { return h.now })
	set(func(p *rpc.AlertPlan) { p.Quiet = rpc.QuietHours{On: true, From: "23:00", To: "06:00"} })
	for range 13 {
		got = tick(0.2, false, 100)
	}
	if len(got) != 1 || got[0].Title != "Không có ai truy cập" {
		t.Fatalf("nobody comes: %+v", got)
	}
	run(0, 0, "quiet")
	for range 5 {
		got = tick(0.2, false, 500)
	}
	if len(got) != 2 || !strings.Contains(got[1].Value, "97,7% của mức 512 MB") {
		t.Fatalf("project's memory: %+v", got)
	}
	run(1, 1, "critical in quiet hours")
	h.now = time.Date(y, mo, d+1, 6, 0, 0, 0, time.Local)
	run(1, 1, "morning")
	if !strings.Contains(tele[0], "blog.vn") || strings.Contains(tele[0], "Project shop") {
		t.Fatalf("morning: %q", tele)
	}

	// Maintenance of a project covers its website; both are told after it.
	set(func(p *rpc.AlertPlan) {
		p.Rules, p.Quiet.On = nil, false
		p.Maintenance = []rpc.Maintenance{{Targets: []string{"project:shop"}, Until: h.now.Unix() + 3600, Note: "nâng cấp"}}
	})
	rest := c.maintained(ctx, h.now)
	if rest("project:shop") == 0 || rest("site:shopweb") == 0 || rest("site:blog") != 0 || rest("") != 0 {
		t.Fatal("what is under maintenance")
	}
	down := []rpc.HealthCheck{{Key: "web:down:shopweb", Where: "Website shop.vn", Title: "Website không hoạt động", Level: health.Crit, Link: "/websites/shopweb"}}
	for range 3 {
		h.now = h.now.Add(time.Minute)
		c.trackIncidents(ctx, down, h.now)
	}
	tele = nil
	if err := c.runAlerts(ctx); err != nil || strings.Contains(strings.Join(tele, ""), "shop.vn") {
		t.Fatalf("under maintenance: %q (%v)", tele, err)
	}
	h.now = h.now.Add(time.Hour)
	run(1, 1, "after it")
	if len(c.loadPlan(ctx).Maintenance) != 0 {
		t.Fatal("maintenance that is over is still there")
	}

	// A deleted website takes its thresholds along.
	set(func(p *rpc.AlertPlan) {
		p.Rules = []rpc.AlertRule{{On: true, Metric: "ms", Scope: "site:blog", Value: 100, Minutes: 1}, {On: true, Metric: "ms", Scope: "sites", Value: 100, Minutes: 1}}
		p.Maintenance = []rpc.Maintenance{{Targets: []string{"site:blog"}, Until: h.now.Unix() + 600}}
	})
	c.dropWatch(ctx, watchSite, "blog")
	if p := c.loadPlan(ctx); len(p.Rules) != 1 || p.Rules[0].Scope != "sites" || len(p.Maintenance) != 0 {
		t.Fatalf("after deleting: %+v", p)
	}
}

func TestReports(t *testing.T) {
	h := newHarness(t)
	seedWatch(t, h)
	c, ctx, who := h.core, context.Background(), &rpc.Call{Meta: rpc.Meta{ClientIP: adminIP}}
	// a Wednesday
	h.now = time.Date(2026, 12, 23, 10, 7, 0, 0, time.Local)
	oldT := sendTelegram
	t.Cleanup(func() { sendTelegram = oldT })
	var sent []string
	sendTelegram = func(_ context.Context, _ *http.Client, _, _, text string) error {
		sent = append(sent, text)
		return nil
	}
	for i := 0; i < 16*96; i++ {
		at := (h.now.Unix()/900 - int64(i)) * 900
		req := 10
		if i < 96 {
			req = 20
		}
		if _, err := h.db.Exec(`INSERT INTO watch_points(step, t, kind, name, n, req, s4, s5, bytes, ms, timed, cpu, mem) VALUES (900, ?, 0, 'shopweb', 15, ?, 0, 1, 0, ?, ?, -1, -1),
(900, ?, 1, 'shop', 15, 0, 0, 0, 0, 0, 0, 40, 100)`, at, req, req*150, req, at); err != nil {
			t.Fatal(err)
		}
		if _, err := h.db.Exec("INSERT INTO metrics(t, cpu, mem, swap, load, disk, rx, tx, dread, dwrite, db_conns, redis_mem, fails) VALUES (?, 30, 50, 0, 1, ?, 0, 0, 0, 0, 0, 0, 0)", at, 60-float64(i)/100); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.db.SetSetting(ctx, store.KeyWatchSince, "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec("INSERT INTO incidents(key, level, place, title, value, started, ended) VALUES ('web:down:shopweb', 'crit', 'Website shop.vn', 'Website không hoạt động', '', ?, ?)",
		h.now.Unix()-7200, h.now.Unix()-6600); err != nil {
		t.Fatal(err)
	}
	r, err := c.report(ctx, "daily")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"báo cáo ngày 23/12", "shop.vn: gián đoạn 10 phút", "1 sự cố, 1 nghiêm trọng", "+100% so với hôm trước", "Tăng mạnh: shop.vn +100%",
		"CPU trung bình 30%", "Ổ đĩa đã dùng 60% (+1 điểm % trong 24 giờ)"} {
		if !strings.Contains(r.Text, want) {
			t.Errorf("daily report lacks %q:\n%s", want, r.Text)
		}
	}
	if r, err = c.report(ctx, "weekly"); err != nil || !strings.Contains(r.Text, "so với tuần trước") || !strings.Contains(r.Text, "Dùng CPU nhiều nhất: shop") {
		t.Fatalf("weekly: %v (%v)", r, err)
	}
	if _, err := c.reportSend(ctx, who, &rpc.ReportReq{Kind: "daily"}); err == nil {
		t.Fatal("sent to nobody")
	}

	if _, err := c.alertsSet(ctx, who, &rpc.AlertsConf{TelegramOn: true, TelegramToken: testToken, TelegramChat: "42", Level: "warn"}); err != nil {
		t.Fatal(err)
	}
	p := c.loadPlan(ctx)
	p.Daily, p.Weekly, p.Hour, p.Weekday = true, true, 8, 5
	if _, err := c.planSet(ctx, who, &p); err != nil {
		t.Fatal(err)
	}
	run := func(want int, what string) {
		t.Helper()
		sent = nil
		if err := c.runReports(ctx); err != nil {
			t.Fatal(what, err)
		}
		if len(sent) != want {
			t.Fatalf("%s: %d sent, want %d", what, len(sent), want)
		}
	}
	run(0, "just switched on")
	h.now = time.Date(2026, 12, 24, 7, 59, 0, 0, time.Local)
	run(0, "not yet")
	h.now = time.Date(2026, 12, 24, 8, 0, 0, 0, time.Local)
	run(1, "Thursday")
	run(0, "again")
	h.now = time.Date(2026, 12, 25, 8, 1, 0, 0, time.Local)
	run(2, "Friday, both")
	h.now = time.Date(2026, 12, 27, 7, 0, 0, 0, time.Local)
	run(0, "missed for too long")
	h.now = time.Date(2026, 12, 27, 8, 0, 0, 0, time.Local)
	run(1, "Sunday")
}

func TestQuietNow(t *testing.T) {
	at := func(s string) time.Time { x, _ := time.Parse("15:04", s); return x }
	night, noon := rpc.QuietHours{On: true, From: "23:00", To: "06:00"}, rpc.QuietHours{On: true, From: "12:00", To: "13:30"}
	for _, x := range []struct {
		q    rpc.QuietHours
		at   string
		want bool
	}{{night, "22:59", false}, {night, "23:00", true}, {night, "05:59", true}, {night, "06:00", false}, {noon, "12:30", true}, {noon, "13:30", false}, {rpc.QuietHours{From: "00:00", To: "23:00"}, "12:00", false}} {
		if quietNow(x.q, at(x.at)) != x.want {
			t.Errorf("%+v at %s", x.q, x.at)
		}
	}
}

func TestViNum(t *testing.T) {
	for v, want := range map[float64]string{0: "0", 1234567: "1.234.567", 97.66: "97,7", -12.5: "−12,5", 999.96: "1.000", 100: "100"} {
		if got := viNum(v); got != want {
			t.Errorf("%v: %s, want %s", v, got, want)
		}
	}
}
