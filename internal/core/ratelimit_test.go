package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"vpanel/internal/rpc"
)

func TestParseRefusal(t *testing.T) {
	loc := time.FixedZone("ICT", 7*3600)
	at, ip, ok := parseRefusal(`2026/12/22 10:15:02 [error] 1234#1234: *88 limiting requests, excess: 20.950 by zone "vpanel_rl_shop", client: 203.0.113.9, server: shop.vn, request: "GET / HTTP/1.1", host: "shop.vn"`, loc)
	if !ok || ip != "203.0.113.9" || at.UTC().Hour() != 3 || at.Minute() != 15 {
		t.Fatalf("%v %q %v", at, ip, ok)
	}
	if _, ip, ok := parseRefusal(`2026/12/22 10:15:02 [warn] 1#1: *2 limiting requests, excess: 1.000 by zone "z", client: 2001:db8::7, server: x`, loc); !ok || ip != "2001:db8::7" {
		t.Fatalf("v6: %q %v", ip, ok)
	}
	for _, l := range []string{"", `2026/12/22 10:15:02 [error] 1#1: *1 open() "/x" failed, client: 1.2.3.4`, `bad date limiting requests, client: 1.2.3.4`} {
		if _, _, ok := parseRefusal(l, loc); ok {
			t.Errorf("accepted %q", l)
		}
	}
}

func TestSitesRateLimit(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}
	var names []string
	for _, d := range []string{"a.example.com", "b.example.com"} {
		s, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{d}, Kind: "static"})
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, s.Name)
	}
	resp, err := c.sitesRateLimit(ctx, call, &rpc.SiteRateReq{Names: names, SiteRateLimit: rpc.SiteRateLimit{Rate: 20, Burst: 100, BanAfter: 300}})
	if err != nil || resp.Done != 2 {
		t.Fatalf("%+v %v", resp, err)
	}
	got, _ := c.sitesGet(ctx, call, &rpc.SiteNameReq{Name: names[1]})
	if got.RateLimit != (rpc.SiteRateLimit{Rate: 20, Burst: 100, BanAfter: 300, BanHours: 1}) {
		t.Fatalf("view: %+v", got.RateLimit)
	}
	// Saving the website's settings keeps its rule.
	set := got.SiteSettings
	set.HSTS = true
	if _, err := c.sitesUpdate(ctx, call, &set); err != nil {
		t.Fatal(err)
	}
	if c.siteRate(ctx, names[1]).Rate != 20 {
		t.Fatal("the rule was lost when the settings were saved")
	}
	conf, err := c.renderSite(ctx, mustSite(t, c, names[1]))
	if err != nil || !strings.Contains(conf, "limit_req zone=vpanel_rl_") {
		t.Fatalf("not rendered: %v", err)
	}
	// Off clears everything.
	if _, err := c.sitesRateLimit(ctx, call, &rpc.SiteRateReq{Names: names[:1], SiteRateLimit: rpc.SiteRateLimit{Burst: 9, BanAfter: 5}}); err != nil {
		t.Fatal(err)
	}
	if r := c.siteRate(ctx, names[0]); r != (rpc.SiteRateLimit{}) {
		t.Fatalf("off: %+v", r)
	}
	for _, bad := range []rpc.SiteRateReq{
		{Names: names, SiteRateLimit: rpc.SiteRateLimit{Rate: -1}},
		{Names: names, SiteRateLimit: rpc.SiteRateLimit{Rate: 10, BanAfter: 5, BanHours: 9999}},
		{Names: nil, SiteRateLimit: rpc.SiteRateLimit{Rate: 10}},
		{Names: []string{"nope"}, SiteRateLimit: rpc.SiteRateLimit{Rate: 10}},
	} {
		if _, err := c.sitesRateLimit(ctx, call, &bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	// A deleted website takes its rule with it.
	if _, err := c.sitesDelete(ctx, call, &rpc.SiteDeleteReq{Name: names[1]}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := c.db.SettingJSON(ctx, rateKey(names[1]), &rpc.SiteRateLimit{}); ok {
		t.Fatal("rule left behind")
	}
}

func mustSite(t *testing.T, c *Core, name string) siteRow {
	t.Helper()
	r, err := c.loadSite(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
