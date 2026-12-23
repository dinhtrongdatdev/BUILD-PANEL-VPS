package core

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
	"vpanel/internal/traffic"
)

// An attack from a thousand addresses: found in one round, read by page and
// by filter, banned with one request.
func TestThousandSuspects(t *testing.T) {
	h := newHarness(t)
	ctx, c := context.Background(), h.core
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "10.7.0.3"}}
	t.Cleanup(func() { nginx.SetBlocked(nil) })
	var names []string
	for _, d := range []string{"shop.vn", "blog.vn"} {
		s, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{d}, Kind: "static"})
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, s.Name)
	}
	// 1,000 at shop.vn, half of them through Cloudflare; the first 40 went to
	// blog.vn as well. 100 of the thousand are a week-old, weaker lot.
	now := c.now().Unix()
	put := func(site string, i, peak int) {
		level, last := 2, now
		if i >= 900 {
			level, last = 1, now-4000
		}
		if _, err := c.db.ExecContext(ctx, `INSERT INTO traffic_suspects(site, ipkey, ip, proxied, first, last, peak, ip_limit, level, reason)
			VALUES(?1, ?2, ?2, ?3, ?4, ?4, ?5, 300, ?6, ?7)`, site, fmt.Sprintf("10.7.%d.%d", i/250, i%250), i%2 == 0, last, peak, level, "vì "+site); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 1000 {
		put(names[0], i, 1000+i)
		if i < 40 {
			put(names[1], i, 5000)
		}
	}
	get := func(f rpc.SuspectsFilter, limit, offset int) *rpc.TrafficSuspectsResp {
		t.Helper()
		r, err := c.trafficSuspects(ctx, call, &rpc.TrafficSuspectsReq{SuspectsFilter: f, Limit: limit, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := get(rpc.SuspectsFilter{}, 0, 0)
	if r.Total != 1000 || len(r.Items) != suspectsPage || r.Counts != (rpc.SuspectCounts{Now: 900, Open: 1000, All: 1000}) || len(r.Sites) != 2 || r.Sites[0].N != 1000 {
		t.Fatalf("total %d, page %d, %+v, %+v", r.Total, len(r.Items), r.Counts, r.Sites)
	}
	// One row for an address at two websites: the worst first, both named.
	if x := r.Items[0]; x.Peak != 5000 || x.Domain != "blog.vn" || x.MoreSites != 1 || strings.Join(x.Sites, " ") != "blog.vn shop.vn" || x.Reason != "vì "+names[1] {
		t.Errorf("%+v", x)
	}
	seen := map[string]bool{}
	for from := 0; from < 1000; from += 200 {
		for _, x := range get(rpc.SuspectsFilter{}, 200, from).Items {
			seen[x.IP] = true
		}
	}
	if len(seen) != 1000 {
		t.Errorf("%d addresses over the pages", len(seen))
	}
	if r := get(rpc.SuspectsFilter{}, 20, 5000); len(r.Items) != 0 || r.Total != 1000 {
		t.Errorf("past the end: %d of %d", len(r.Items), r.Total)
	}
	for _, x := range []struct {
		f    rpc.SuspectsFilter
		want int
	}{
		{rpc.SuspectsFilter{State: "now"}, 900},
		{rpc.SuspectsFilter{State: "banned"}, 0},
		{rpc.SuspectsFilter{Site: names[1]}, 40},
		{rpc.SuspectsFilter{Via: "direct"}, 500},
		{rpc.SuspectsFilter{Via: "cf", Site: names[1]}, 20},
		{rpc.SuspectsFilter{Query: "10.7.2."}, 250},
		{rpc.SuspectsFilter{Query: "10.7.%"}, 0},
	} {
		if r := get(x.f, 0, 0); r.Total != x.want {
			t.Errorf("%+v: %d, want %d", x.f, r.Total, x.want)
		}
	}
	if _, err := c.trafficSuspects(ctx, call, &rpc.TrafficSuspectsReq{SuspectsFilter: rpc.SuspectsFilter{State: "x"}}); err == nil {
		t.Error("an unknown state was taken")
	}

	// Everything that is attacking now, but not the caller (10.7.0.3) nor who
	// is never to be banned.
	if _, err := c.trafficNever(ctx, call, &rpc.TrafficNeverReq{Items: []rpc.NeverBan{{IP: "10.7.1.7", Note: "đối tác"}}}); err != nil {
		t.Fatal(err)
	}
	b, err := c.trafficBanAll(ctx, call, &rpc.TrafficBanAllReq{SuspectsFilter: rpc.SuspectsFilter{State: "now"}, Hours: 2, Reason: "tấn công"})
	if err != nil {
		t.Fatal(err)
	}
	if b.Done != 898 && b.Done != 899 || b.Failed == 0 || len(b.Refused) != b.Failed {
		t.Fatalf("%+v", b)
	}
	if c.isBanned(ctx, "10.7.0.3") || c.isBanned(ctx, "10.7.1.7") || !c.isBanned(ctx, "10.7.0.0") {
		t.Error("who is banned")
	}
	r = get(rpc.SuspectsFilter{State: "banned"}, 0, 0)
	if r.Total != b.Done || r.Items[0].Until != now+7200 || !r.Items[0].Banned || r.Counts.Open != r.Counts.All-b.Done {
		t.Errorf("banned: %d %+v %+v", r.Total, r.Counts, r.Items[0])
	}
	if _, err := c.trafficBanAll(ctx, call, &rpc.TrafficBanAllReq{SuspectsFilter: rpc.SuspectsFilter{Query: "192.0.2."}, Hours: 2}); err == nil {
		t.Error("banned nobody without saying so")
	}
}

// One round keeps more than the fifty it once did, and one attacker at two
// websites is banned once: each ban lasts longer than the one before.
func TestRoundKeepsMany(t *testing.T) {
	h := newHarness(t)
	ctx, c := context.Background(), h.core
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "198.51.100.200"}}
	t.Cleanup(func() { nginx.SetBlocked(nil) })
	now := c.now()
	c.traffic.SetClock(c.now)
	for _, d := range []string{"shop.vn", "blog.vn"} {
		s, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{d}, Kind: "static"})
		if err != nil {
			t.Fatal(err)
		}
		for i := range int64(170) {
			if _, err := c.db.ExecContext(ctx, "INSERT INTO site_hours(site, hour, minutes, req_med, req_p95, ip_p95) VALUES(?, ?, 58, 50, 90, 30)",
				s.Name, now.Unix()/3600-1-i); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := c.trafficGuard(ctx, call, &rpc.TrafficGuardReq{Names: []string{s.Name}, Auto: true}); err != nil {
			t.Fatal(err)
		}
		add := func(n int, ip string, status int) {
			for range n {
				c.traffic.Add(s.Name, traffic.Entry{Time: now, IP: ip, Path: "/login", Status: status, UA: "curl/8", Proxied: true})
			}
		}
		add(3000, "203.0.113.5", 401)
		if d == "shop.vn" {
			for i := range 120 {
				add(310, fmt.Sprintf("192.0.2.%d", i+1), 200)
			}
		}
	}
	c.judgeTraffic(ctx)
	r, err := c.trafficSuspects(ctx, call, &rpc.TrafficSuspectsReq{Limit: 200})
	if err != nil || r.Total != 121 {
		t.Fatalf("%d suspects, %v", r.Total, err)
	}
	var count int
	if err := c.db.QueryRowContext(ctx, "SELECT count FROM bans WHERE ip = '203.0.113.5'").Scan(&count); err != nil || count != 1 {
		t.Errorf("banned %d times: %v", count, err)
	}
}
