package core

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
	"vpanel/internal/traffic"
)

func TestSuspectsAndBlocking(t *testing.T) {
	h := newHarness(t)
	ctx, c := context.Background(), h.core
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "198.51.100.200"}}
	t.Cleanup(func() { nginx.SetBlocked(nil) })
	s, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{"shop.vn"}, Kind: "static"})
	if err != nil {
		t.Fatal(err)
	}
	// The website has a week behind it: 50 requests a minute, 30 at most
	// from one visitor.
	now := c.now()
	for i := range int64(170) {
		if _, err := c.db.ExecContext(ctx, "INSERT INTO site_hours(site, hour, minutes, req_med, req_p95, ip_p95) VALUES(?, ?, 58, 50, 90, 30)",
			s.Name, now.Unix()/3600-1-i); err != nil {
			t.Fatal(err)
		}
	}
	c.traffic.SetClock(c.now)
	add := func(n int, ip, path string, status int, ua string) {
		for range n {
			c.traffic.Add(s.Name, traffic.Entry{Time: now, IP: ip, Path: path, Status: status, UA: ua, Proxied: true})
		}
	}
	old := dnsLookup
	t.Cleanup(func() { dnsLookup = old })
	dnsLookup.addr = func(_ context.Context, ip string) ([]string, error) {
		switch ip {
		case "66.249.66.1", "203.0.113.66": // the second one lies about its own name
			return []string{"crawl-66-249-66-1.googlebot.com."}, nil
		}
		return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
	}
	dnsLookup.host = func(_ context.Context, name string) ([]string, error) {
		if name != "crawl-66-249-66-1.googlebot.com" {
			return nil, errors.New("asked for " + name)
		}
		return []string{"66.249.66.1"}, nil
	}
	bot := "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"
	add(500, "203.0.113.5", "/login", 401, "curl/8")
	add(500, "66.249.66.1", "/", 200, bot)
	add(500, "203.0.113.66", "/", 200, bot)
	add(500, "192.0.2.10", "/pay", 200, "partner")
	add(500, "127.0.0.1", "/", 200, "")
	if _, err := c.trafficNever(ctx, call, &rpc.TrafficNeverReq{Items: []rpc.NeverBan{{IP: "192.0.2.0/24", Note: "cổng thanh toán"}}}); err != nil {
		t.Fatal(err)
	}
	c.judgeTraffic(ctx)
	r, err := c.trafficSuspects(ctx, call, &rpc.TrafficSuspectsReq{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]rpc.TrafficSuspect{}
	for _, x := range r.Items {
		got[x.IP] = x
	}
	x, ok := got["203.0.113.5"]
	if len(got) != 2 || !ok || got["203.0.113.66"].IP == "" {
		t.Fatalf("suspects: %+v", got)
	}
	if x.Level != 2 || x.Peak != 500 || x.IPLimit != 300 || !x.Proxied || x.Banned || x.Domain != "shop.vn" {
		t.Errorf("%+v", x)
	}
	for _, w := range []string{"khoảng 30", "/login", "lỗi 4xx", "cả website"} {
		if !strings.Contains(x.Reason, w) {
			t.Errorf("reason without %q: %s", w, x.Reason)
		}
	}
	if w := c.trafficWatch(ctx); len(w) != 1 || w[0].Suspects != 2 || w[0].SuspectRPM != 500 || w[0].Limit != 300 {
		t.Errorf("watch: %+v", w)
	}
	row, err := c.trafficSite(ctx, call, &rpc.TrafficReq{Name: s.Name})
	if err != nil || row.Usual != 50 || row.UsualIP != 30 || row.Limit != 300 || row.LimitIP != 300 || row.Learned != 170 {
		t.Errorf("%+v %v", row, err)
	}

	// Banning it: nginx refuses it, as it comes through Cloudflare; one that
	// does not is left to the firewall.
	if err := c.manualBan(ctx, call, "192.0.2.10", 1, ""); err == nil || !strings.Contains(err.Error(), "cổng thanh toán") {
		t.Errorf("banned a partner: %v", err)
	}
	for _, ip := range []string{"203.0.113.5", "198.51.100.9"} {
		if err := c.manualBan(ctx, call, ip, 1, ""); err != nil {
			t.Fatal(err)
		}
	}
	c.applyBlocked(ctx)
	if out := nginx.RenderBlocked(); !strings.Contains(out, "deny 203.0.113.5;") || strings.Contains(out, "198.51.100.9") {
		t.Errorf("block list:\n%s", out)
	}
	if !c.blocks.has("203.0.113.5") || c.blocks.has("198.51.100.9") {
		t.Error("blocked keys")
	}
	if n, _, _ := c.suspectsNow(ctx, s.Name); n != 1 {
		t.Errorf("a banned address is still news: %d", n)
	}
	if _, err := c.firewallUnban(ctx, call, &rpc.UnbanReq{IP: "203.0.113.5"}); err != nil {
		t.Fatal(err)
	}
	c.applyBlocked(ctx)
	if strings.Contains(nginx.RenderBlocked(), "203.0.113.5") {
		t.Error("still refused after the ban was lifted")
	}

	// On the list: its ban is lifted, and nothing bans it again.
	r, err = c.trafficNever(ctx, call, &rpc.TrafficNeverReq{Items: []rpc.NeverBan{{IP: "198.51.100.9"}, {IP: "198.51.100.9"}, {IP: "2001:db8:1::5"}, {IP: "203.0.113.66"}}})
	if err != nil || len(r.Never) != 3 || len(r.Items) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if c.isBanned(ctx, "198.51.100.9") {
		t.Error("still banned")
	}
	for _, ip := range []string{"198.51.100.9", "2001:db8:1::77"} {
		c.banScope(ctx, ip, "test", 1, time.Hour)
		if c.isBanned(ctx, ip) {
			t.Errorf("%s was banned", ip)
		}
	}
	for _, bad := range []string{"0.0.0.0/0", "10.0.0.0/8", "::/0", "x", "1.2.3.4; deny all"} {
		if _, err := c.trafficNever(ctx, call, &rpc.TrafficNeverReq{Items: []rpc.NeverBan{{IP: bad}}}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestLearnTraffic(t *testing.T) {
	h := newHarness(t)
	ctx, c := context.Background(), h.core
	s, err := c.sitesCreate(ctx, &rpc.Call{}, &rpc.SiteSettings{Domains: []string{"shop.vn"}, Kind: "static"})
	if err != nil {
		t.Fatal(err)
	}
	hour := c.now().Unix() / 3600
	start := time.Unix(hour*3600, 0)
	clock := start.Add(-2 * time.Minute)
	c.traffic.SetClock(func() time.Time { return clock })
	for m := range 60 {
		clock = start.Add(time.Duration(m) * time.Minute)
		for i := range 40 {
			c.traffic.Add(s.Name, traffic.Entry{Time: clock, IP: fmt.Sprintf("203.0.113.%d", i%4), Path: "/", Status: 200})
		}
	}
	clock = start.Add(60*time.Minute + 40*time.Second)
	h.now = clock
	for range 2 {
		c.learnTraffic(ctx)
	}
	rows := c.siteHours(ctx, s.Name)
	if len(rows) != 1 || rows[0].Hour != hour || rows[0].ReqMed != 40 || rows[0].IPP95 != 10 || rows[0].Attack {
		t.Fatalf("%+v", rows)
	}
	// Deleting the website forgets it all, its settings too.
	for _, k := range []string{rateKey(s.Name), cloudflareKey(s.Name), apiKey(s.Name), pausedKey(s.Name), siteRedisKey(s.Name)} {
		if err := c.db.SetSetting(ctx, k, "1"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.sitesDelete(ctx, &rpc.Call{}, &rpc.SiteDeleteReq{Name: s.Name}); err != nil {
		t.Fatal(err)
	}
	var left int
	_ = c.db.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM settings WHERE key LIKE '%.'||?1) + (SELECT COUNT(*) FROM site_hours)", s.Name).Scan(&left)
	if left != 0 {
		t.Errorf("%d rows left after the website was deleted", left)
	}
}
