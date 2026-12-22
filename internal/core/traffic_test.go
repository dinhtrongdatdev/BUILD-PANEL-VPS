package core

import (
	"context"
	"testing"
	"time"

	"vpanel/internal/rpc"
	"vpanel/internal/traffic"
)

func TestTrafficPages(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}
	s, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{"shop.example.com"}, Kind: "static"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := 0; i < 30; i++ {
		ip := "198.51.100.7"
		if i%3 == 0 {
			ip = "192.0.2.4"
		}
		c.traffic.Add(s.Name, traffic.Entry{Time: now, IP: ip, Path: "/p", Status: 200 + 300*(i%10/9), Bytes: 10, Dur: 0.2})
	}
	if _, err := c.db.ExecContext(ctx, "INSERT INTO bans(ip, until, reason, created_at) VALUES(?, ?, 'x', ?)", "198.51.100.7", c.now().Unix()+3600, c.now().Unix()); err != nil {
		t.Fatal(err)
	}
	sum, err := c.trafficSummary(ctx, call, &rpc.TrafficReq{})
	if err != nil || sum.Window != 5 || len(sum.Sites) != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	r := sum.Sites[0]
	if r.Domain != "shop.example.com" || r.Req != 30 || r.S5 != 3 || r.AvgMs != 200 || r.TopIP != "198.51.100.7" || r.TopIPReq != 20 || len(r.Series) != 5 {
		t.Fatalf("row: %+v", r)
	}
	d, err := c.trafficSite(ctx, call, &rpc.TrafficReq{Name: s.Name, Window: 60})
	if err != nil || len(d.IPList) != 2 || !d.IPList[0].Banned || d.IPList[1].Banned || len(d.Series) != 60 || d.Paths[0].Value != "/p" {
		t.Fatalf("detail: %+v %v", d, err)
	}
	for _, w := range []int{2, 61, -1} {
		if _, err := c.trafficSummary(ctx, call, &rpc.TrafficReq{Window: w}); err == nil {
			t.Errorf("window %d accepted", w)
		}
	}
	if _, err := c.trafficSite(ctx, call, &rpc.TrafficReq{Name: "../x"}); err == nil {
		t.Error("unknown website")
	}
	if got := c.trafficWatch(ctx); len(got) != 1 || got[0].Req != 30 || got[0].Baseline != -1 {
		t.Fatalf("watch: %+v", got)
	}
}
