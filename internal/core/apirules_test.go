package core

import (
	"context"
	"strings"
	"testing"

	"vpanel/internal/rpc"
	"vpanel/internal/traffic"
)

func TestSitesAPIRule(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}
	s, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{"a.example.com"}, Kind: "static"})
	if err != nil {
		t.Fatal(err)
	}
	set := func(r rpc.SiteAPIReq) {
		t.Helper()
		r.Name = s.Name
		if _, err := c.sitesAPIRule(ctx, call, &r); err != nil {
			t.Fatal(err)
		}
	}
	view := func() (*rpc.TrafficAPIs, map[string]rpc.TrafficAPI) {
		t.Helper()
		v, err := c.trafficAPIs(ctx, call, &rpc.TrafficReq{Name: s.Name, Window: 5})
		if err != nil {
			t.Fatal(err)
		}
		by := map[string]rpc.TrafficAPI{}
		for _, a := range v.APIs {
			by[a.Path] = a
		}
		return v, by
	}
	c.traffic.SetClock(c.now)
	c.traffic.Add(s.Name, traffic.Entry{Time: c.now(), IP: "203.0.113.9", Path: "/api/user/5", Status: 200, Dur: 0.25})
	set(rpc.SiteAPIReq{Path: "/api/user/*", Level: "limit", PerMin: 60, Conns: 5})
	set(rpc.SiteAPIReq{Path: "/api/pay", Level: "first", Others: 80})
	v, by := view()
	if a := by["/api/user/*"]; a.N != 1 || a.AvgMs != 250 || a.Level != "limit" || a.PerMin != 60 || a.Conns != 5 {
		t.Errorf("%+v", a)
	}
	if a := by["/api/pay"]; a.Level != "first" || a.AvgMs != -1 || v.Others != 80 || v.OthersDefault != 200 {
		t.Errorf("a rule nobody called is listed: %+v %+v", a, v)
	}
	// Saving the website keeps the levels.
	upd := s.SiteSettings
	upd.HSTS = true
	if _, err := c.sitesUpdate(ctx, call, &upd); err != nil {
		t.Fatal(err)
	}
	if conf, err := c.renderSite(ctx, mustSite(t, c, s.Name)); err != nil || !strings.Contains(conf, `"~*^/api/pay/?$" first;`) {
		t.Errorf("not rendered: %v", err)
	}
	// Changed in place; the reserve goes with the last important API.
	set(rpc.SiteAPIReq{Path: "/api/user/*", Level: "limit", Conns: 9})
	set(rpc.SiteAPIReq{Path: "/api/pay"})
	if v, by = view(); len(by) != 1 || by["/api/user/*"].PerMin != 0 || by["/api/user/*"].Conns != 9 || v.Others != 0 {
		t.Errorf("%+v", v)
	}
	for _, bad := range []rpc.SiteAPIReq{
		{Path: "/x", Level: "limit"}, {Path: "/x", Level: "limit", PerMin: -1, Conns: 5}, {Path: "/x", Level: "first"},
		{Path: "/x", Level: "fast"}, {Path: `/x";}`, Level: "limit", Conns: 1}, {Path: "/x.css", Level: "limit", Conns: 1},
	} {
		bad.Name = s.Name
		if _, err := c.sitesAPIRule(ctx, call, &bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if _, err := c.sitesDelete(ctx, call, &rpc.SiteDeleteReq{Name: s.Name}); err != nil {
		t.Fatal(err)
	}
	if len(c.siteAPIs(ctx, s.Name).Rules) != 0 {
		t.Error("levels left behind")
	}
}
