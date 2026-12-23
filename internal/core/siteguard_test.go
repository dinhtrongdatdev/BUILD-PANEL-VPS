package core

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"vpanel/internal/cloudflare"
	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
	"vpanel/internal/traffic"
)

func learned(t *testing.T, c *Core, site string) {
	t.Helper()
	for i := range int64(170) {
		if _, err := c.db.ExecContext(context.Background(), "INSERT INTO site_hours(site, hour, minutes, req_med, req_p95, ip_p95) VALUES(?, ?, 58, 50, 90, 30)",
			site, c.now().Unix()/3600-1-i); err != nil {
			t.Fatal(err)
		}
	}
}

func tellTo(t *testing.T, c *Core) *[]string {
	t.Helper()
	var said []string
	old := sendTelegram
	t.Cleanup(func() { sendTelegram = old })
	sendTelegram = func(_ context.Context, _ *http.Client, _, _, text string) error {
		said = append(said, text)
		return nil
	}
	sealed, err := c.sealSecret("alerts:telegram", "123456:"+strings.Repeat("a", 30))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.db.SetSettingJSON(context.Background(), keyAlerts, alertsConf{AlertsConf: rpc.AlertsConf{TelegramOn: true, TelegramChat: "1"}, Token: sealed}); err != nil {
		t.Fatal(err)
	}
	return &said
}

func TestGuardBans(t *testing.T) {
	h := newHarness(t)
	ctx, c := context.Background(), h.core
	call := &rpc.Call{}
	t.Cleanup(func() { nginx.SetBlocked(nil) })
	said := tellTo(t, c)
	names := map[string]string{}
	for _, d := range []string{"auto.vn", "report.vn", "young.vn"} {
		s, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{d}, Kind: "static"})
		if err != nil {
			t.Fatal(err)
		}
		names[d] = s.Name
	}
	learned(t, c, names["auto.vn"])
	learned(t, c, names["report.vn"])
	if _, err := c.trafficGuard(ctx, call, &rpc.TrafficGuardReq{Names: []string{names["auto.vn"], names["young.vn"]}, Auto: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.trafficGuard(ctx, call, &rpc.TrafficGuardReq{Names: []string{"nobody"}, Auto: true}); err == nil {
		t.Error("a website that does not exist")
	}
	c.traffic.SetClock(c.now)
	flood := func(d, ip string, n int, path func(i int) string, status int) {
		for i := range n {
			c.traffic.Add(names[d], traffic.Entry{Time: c.now(), IP: ip, Path: path(i), Status: status, Proxied: true})
		}
	}
	login := func(int) string { return "/login" }
	pages := func(i int) string { return fmt.Sprintf("/p/%d", i) }
	flood("auto.vn", "203.0.113.5", 400, login, 200)
	flood("auto.vn", "203.0.113.6", 400, pages, 200) // a phone company's address on a busy day
	flood("auto.vn", "203.0.113.7", 1600, pages, 200)
	flood("report.vn", "203.0.113.8", 900, login, 200)
	flood("young.vn", "203.0.113.9", 900, login, 404)
	c.judgeTraffic(ctx)
	for ip, want := range map[string]bool{"203.0.113.5": true, "203.0.113.6": false, "203.0.113.7": true, "203.0.113.8": false, "203.0.113.9": false} {
		if got := c.isBanned(ctx, ip); got != want {
			t.Errorf("%s banned: %v", ip, got)
		}
	}
	until := func(ip string) time.Duration {
		var u int64
		_ = c.db.QueryRowContext(ctx, "SELECT until FROM bans WHERE ip = ?", ip).Scan(&u)
		return time.Unix(u, 0).Sub(c.now()).Round(time.Minute)
	}
	if d := until("203.0.113.5"); d != time.Hour {
		t.Errorf("first ban: %s", d)
	}
	if err := c.tellGuard(ctx); err != nil || len(*said) != 1 || !strings.Contains((*said)[0], "auto.vn: đã tự chặn 2 IP") {
		t.Fatalf("%v %q", err, *said)
	}
	// It comes back: longer, and told with the next message only.
	for i, want := range []time.Duration{6 * time.Hour, 24 * time.Hour, 7 * 24 * time.Hour, 7 * 24 * time.Hour} {
		if _, err := c.db.ExecContext(ctx, "UPDATE bans SET until = ? WHERE ip = '203.0.113.5'", c.now().Unix()-1); err != nil {
			t.Fatal(err)
		}
		c.judgeTraffic(ctx)
		if d := until("203.0.113.5"); d != want {
			t.Errorf("ban %d: %s", i+2, d)
		}
	}
	if err := c.tellGuard(ctx); err != nil || len(*said) != 1 {
		t.Errorf("told again at once: %v %q", err, *said)
	}
	h.now = h.now.Add(11 * time.Minute)
	if err := c.tellGuard(ctx); err != nil || len(*said) != 2 {
		t.Errorf("not told: %v %q", err, *said)
	}
	if err := c.tellGuard(ctx); err != nil || len(*said) != 2 {
		t.Errorf("told twice: %v %q", err, *said)
	}
}

func TestUnderAttack(t *testing.T) {
	h := newHarness(t)
	ctx, c, f := context.Background(), h.core, startCF(t)
	call := &rpc.Call{}
	t.Cleanup(func() { nginx.SetBlocked(nil) })
	said := tellTo(t, c)
	s, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{"shop.vn"}, Kind: "static"})
	if err != nil {
		t.Fatal(err)
	}
	learned(t, c, s.Name)
	if _, err := c.trafficAttack(ctx, call, &rpc.TrafficAttackReq{Name: s.Name, On: true}); err == nil {
		t.Error("switched on without Cloudflare")
	}
	r, err := c.cloudflareConnect(ctx, call, &rpc.CloudflareConnectReq{Token: strings.Repeat("t", 40)})
	if err != nil || !r.Conns[0].Levels {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := c.trafficGuard(ctx, call, &rpc.TrafficGuardReq{Names: []string{s.Name}, Attack: true}); err != nil {
		t.Fatal(err)
	}
	level := func() (l string) { f.set(func() { l = f.level["z1"] }); return l }
	c.traffic.SetClock(c.now)
	// From everywhere, nobody much.
	round := func(n int) {
		for i := range n {
			c.traffic.Add(s.Name, traffic.Entry{Time: c.now(), IP: fmt.Sprintf("203.0.%d.%d", i/250, i%250), Path: "/", Status: 200, Proxied: true})
		}
		c.watchAttack(ctx)
		c.pushCloudflare(ctx)
		h.now = h.now.Add(time.Minute)
	}
	round(1000)
	round(1000)
	if level() != "medium" {
		t.Fatal("on after a minute")
	}
	round(1000)
	round(1000)
	if level() != cloudflare.UnderAttack {
		t.Fatalf("not on: %s %+v", level(), c.cfAttacks(ctx))
	}
	row, err := c.trafficSite(ctx, call, &rpc.TrafficReq{Name: s.Name})
	if err != nil || !row.Attack || row.Auto || !row.Cloudflare || row.AttackUntil <= c.now().Unix() || row.AttackError != "" {
		t.Errorf("%+v %v", row, err)
	}
	for range 27 {
		round(5)
	}
	if level() != cloudflare.UnderAttack {
		t.Error("off too early")
	}
	for range 5 {
		round(5)
	}
	if level() != "medium" {
		t.Error("still on after half an hour of quiet")
	}
	_ = c.tellGuard(ctx)
	if len(*said) != 1 || !strings.Contains((*said)[0], "đã bật Under Attack") || !strings.Contains((*said)[0], "đã tắt") {
		t.Errorf("%q", *said)
	}

	// Switched off by hand while it goes on: it stays off.
	for range 5 {
		round(1000)
	}
	if level() != cloudflare.UnderAttack {
		t.Fatal("not on the second time")
	}
	if _, err := c.trafficAttack(ctx, call, &rpc.TrafficAttackReq{Name: s.Name}); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		round(1000)
	}
	if level() != "medium" {
		t.Error("back on against the administrator's will")
	}
	// By hand, on a domain the administrator changed at Cloudflare since.
	if _, err := c.trafficAttack(ctx, call, &rpc.TrafficAttackReq{Name: s.Name, On: true}); err != nil {
		t.Fatal(err)
	}
	c.pushCloudflare(ctx)
	if level() != cloudflare.UnderAttack {
		t.Error("not on by hand")
	}
	f.set(func() { f.level["z1"] = "high" })
	h.now = h.now.Add(61 * time.Minute)
	c.pushCloudflare(ctx)
	if level() != "high" || c.cfAttacks(ctx)[0].On {
		t.Errorf("%s %+v", level(), c.cfAttacks(ctx))
	}
	// Taking the connection away ends it.
	if _, err := c.trafficAttack(ctx, call, &rpc.TrafficAttackReq{Name: s.Name, On: true}); err != nil {
		t.Fatal(err)
	}
	c.pushCloudflare(ctx)
	if _, err := c.cloudflareRemove(ctx, call, &rpc.CloudflareRemoveReq{ID: c.cfConns(ctx)[0].ID}); err != nil {
		t.Fatal(err)
	}
	c.pushCloudflare(ctx)
	if level() != "high" || len(c.cfConns(ctx)) != 0 || len(c.cfAttacks(ctx)) != 0 {
		t.Errorf("%s %+v", level(), c.cfAttacks(ctx))
	}
}
