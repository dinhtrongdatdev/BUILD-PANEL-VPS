package core

import (
	"context"
	"strings"
	"testing"

	"vpanel/internal/rpc"
)

func TestProjectCopies(t *testing.T) {
	h := newHarness(t)
	ctx, c := context.Background(), h.core
	by := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}
	for _, s := range []*rpc.ProjectSettings{
		{Name: "shop", Exec: "/www/wwwroot/shop/server", Port: 8081, CopyPorts: []int{4444}, Sticky: true},
		{Name: "blog", Exec: "/www/wwwroot/blog/server", Port: 20001},
		{Name: "flask", Runtime: "python", Python: "3.13", Dir: "/www/wwwroot/flask", App: "app:app", Port: 8083},
	} {
		p, err := c.projectsCreate(ctx, by, s)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.CopyPorts) != 0 || p.Sticky {
			t.Error("only Projects.Copies makes copies")
		}
	}
	if _, err := c.sitesCreate(ctx, by, &rpc.SiteSettings{Name: "shop", Domains: []string{"shop.vn"}, Kind: "project", Project: "shop"}); err != nil {
		t.Fatal(err)
	}
	conf := func() string {
		t.Helper()
		out, err := c.renderSite(ctx, mustSite(t, c, "shop"))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	set := func(name string, n int, sticky bool) (*rpc.Project, error) {
		return c.projectsCopies(ctx, by, &rpc.ProjectCopiesReq{Name: name, Copies: n, Sticky: sticky})
	}

	p, err := set("shop", 3, false)
	if err != nil {
		t.Fatal(err)
	}
	// 20001 is another project's.
	if len(p.CopyPorts) != 2 || p.CopyPorts[0] != 20002 || p.CopyPorts[1] != 20003 {
		t.Fatalf("ports %v", p.CopyPorts)
	}
	if s := conf(); !strings.Contains(s, "least_conn;") || !strings.Contains(s, "server 127.0.0.1:20003 ") {
		t.Errorf("visitors are not shared:\n%s", s)
	}
	// The settings form does not know about copies and keeps them.
	if p, err = c.projectsUpdate(ctx, by, &rpc.ProjectSettings{Name: "shop", Exec: "/www/wwwroot/shop/server", Port: 8085}); err != nil || len(p.CopyPorts) != 2 {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := c.projectsUpdate(ctx, by, &rpc.ProjectSettings{Name: "shop", Exec: "/www/wwwroot/shop/server", Port: 20002}); err == nil {
		t.Error("took the port of its own copy")
	}
	if _, err := c.projectsUpdate(ctx, by, &rpc.ProjectSettings{Name: "blog", Exec: "/www/wwwroot/blog/server", Port: 20003}); err == nil {
		t.Error("took the port of another project's copy")
	}
	if p, err = set("shop", 2, true); err != nil || len(p.CopyPorts) != 1 || !p.Sticky {
		t.Fatalf("%+v %v", p, err)
	}
	if s := conf(); !strings.Contains(s, "hash $binary_remote_addr") || strings.Contains(s, "20003") {
		t.Errorf("fewer copies:\n%s", s)
	}
	if p, err = set("shop", 1, true); err != nil || len(p.CopyPorts) != 0 || p.Sticky {
		t.Fatalf("%+v %v", p, err)
	}
	if s := conf(); strings.Contains(s, "2000") {
		t.Errorf("a copy is left:\n%s", s)
	}
	for name, n := range map[string]int{"shop": 17, "blog": 0, "flask": 2, "nobody": 2} {
		if _, err := set(name, n, false); err == nil {
			t.Errorf("%s: accepted %d copies", name, n)
		}
	}
	// A website whose nginx lines rule out sharing: nothing changes.
	if _, err := c.sitesNginxSet(ctx, by, &rpc.SiteNginxSetReq{Name: "shop", SiteNginx: rpc.SiteNginx{Mode: "panel", Location: "proxy_set_header Host $proxy_host;"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := set("shop", 2, false); err == nil || !strings.Contains(err.Error(), "$proxy_host") {
		t.Errorf("accepted: %v", err)
	}
	if s, _, _ := c.loadProject(ctx, "shop"); len(s.CopyPorts) != 0 {
		t.Error("the failed change was kept")
	}
}

func TestAPIKept(t *testing.T) {
	h := newHarness(t)
	ctx, c := context.Background(), h.core
	by := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}
	if _, err := c.sitesCreate(ctx, by, &rpc.SiteSettings{Name: "app", Domains: []string{"app.vn"}, Kind: "proxy", Upstream: "http://127.0.0.1:3000"}); err != nil {
		t.Fatal(err)
	}
	rule := func(level string, conns, sec int) error {
		_, err := c.sitesAPIRule(ctx, by, &rpc.SiteAPIReq{Name: "app", Path: "/api/list", Level: level, Conns: conns, CacheSec: sec})
		return err
	}
	if err := rule("", 0, 5); err != nil {
		t.Fatal(err)
	}
	v, err := c.trafficAPIs(ctx, by, &rpc.TrafficReq{Name: "app", Window: 5})
	if err != nil || len(v.APIs) != 1 || v.APIs[0].Level != "" || v.APIs[0].CacheSec != 5 {
		t.Fatalf("%+v %v", v, err)
	}
	if err := rule("limit", 9, 5); err != nil {
		t.Fatal(err)
	}
	if v, _ = c.trafficAPIs(ctx, by, &rpc.TrafficReq{Name: "app", Window: 5}); v.APIs[0].Level != "limit" || v.APIs[0].CacheSec != 5 {
		t.Errorf("%+v", v.APIs[0])
	}
	if err := rule("", 0, 0); err != nil || len(c.siteAPIs(ctx, "app").Rules) != 0 {
		t.Errorf("left behind %v", err)
	}
	if rule("", 0, 301) == nil || rule("", 0, -1) == nil {
		t.Error("accepted a wrong time")
	}
}
