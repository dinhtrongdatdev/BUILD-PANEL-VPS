package core

import (
	"context"
	"strings"
	"testing"

	"vpanel/internal/rpc"
)

// A website taken off its project stays, with what it has; the project gets
// no visitors through it, can be deleted, and the website can come back.
func TestSiteDetach(t *testing.T) {
	h := newHarness(t)
	ctx, c := context.Background(), h.core
	by := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}
	for _, s := range []*rpc.ProjectSettings{
		{Name: "shop", Exec: "/www/wwwroot/shop/server", Port: 8081},
		{Name: "blog", Exec: "/www/wwwroot/blog/server", Port: 8082},
	} {
		if _, err := c.projectsCreate(ctx, by, s); err != nil {
			t.Fatal(err)
		}
	}
	web := rpc.SiteSettings{Name: "web", Domains: []string{"shop.vn", "www.shop.vn"}, Kind: "project", Project: "shop", MaxBodyMB: 99}
	if _, err := c.sitesCreate(ctx, by, &web); err != nil {
		t.Fatal(err)
	}
	if _, err := c.sitesCreate(ctx, by, &rpc.SiteSettings{Name: "plain", Domains: []string{"plain.vn"}, Kind: "static"}); err != nil {
		t.Fatal(err)
	}
	conf := func() string {
		t.Helper()
		out, err := c.renderSite(ctx, mustSite(t, c, "web"))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	set := func(name string, on bool) (*rpc.Site, error) {
		return c.sitesDetach(ctx, by, &rpc.SiteDetachReq{Name: name, On: on})
	}
	before := conf()

	if _, err := set("plain", true); err == nil {
		t.Error("a website without a project was detached")
	}
	v, err := set("web", true)
	if err != nil || v.DetachedAt == 0 || v.PausedAt != 0 || v.Project != "shop" || len(v.Domains) != 2 || v.MaxBodyMB != 99 {
		t.Fatalf("detach: %+v %v", v, err)
	}
	if s := conf(); !strings.Contains(s, "return 503") || !strings.Contains(s, "server_name shop.vn www.shop.vn;") || strings.Contains(s, "8081") {
		t.Fatalf("visitors still reach the project:\n%s", s)
	}
	if used := c.sitesForProject(ctx, "shop"); len(used) != 0 {
		t.Errorf("still counted as the project's: %v", used)
	}

	// Paused and resumed meanwhile, or saved as it is: still off the project.
	for _, on := range []bool{true, false} {
		if v, err = c.sitesPause(ctx, by, &rpc.SitePauseReq{Name: "web", On: on}); err != nil || v.DetachedAt == 0 || (v.PausedAt > 0) != on {
			t.Fatalf("pause %v: %+v %v", on, v, err)
		}
	}
	if v, err = c.sitesUpdate(ctx, by, &web); err != nil || v.DetachedAt == 0 {
		t.Fatalf("saved: %+v %v", v, err)
	}

	// Back as it was.
	if v, err = set("web", false); err != nil || v.DetachedAt != 0 || conf() != before {
		t.Fatalf("attach: %+v %v", v, err)
	}

	// The project goes: the website stays, and only another target revives it.
	if _, err := c.projectsDelete(ctx, by, &rpc.ProjectNameReq{Name: "shop"}); err == nil {
		t.Fatal("a project in use was deleted")
	}
	if _, err := set("web", true); err != nil {
		t.Fatal(err)
	}
	if _, err := c.projectsDelete(ctx, by, &rpc.ProjectNameReq{Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	_, err = set("web", false)
	wantCode(t, err, 409, "no_project")
	if c.siteDetached(ctx, "web") == 0 {
		t.Fatal("a refused attach changed the website")
	}
	bad := web
	bad.Project = "nope"
	if _, err := c.sitesUpdate(ctx, by, &bad); err == nil || c.siteDetached(ctx, "web") == 0 {
		t.Fatalf("refused settings changed the website: %v", err)
	}
	moved := web
	moved.Project = "blog"
	if v, err = c.sitesUpdate(ctx, by, &moved); err != nil || v.DetachedAt != 0 || !strings.Contains(conf(), "8082") {
		t.Fatalf("another project: %+v %v", v, err)
	}

	// A new website of the same name starts clean.
	if _, err := set("web", true); err != nil {
		t.Fatal(err)
	}
	if _, err := c.sitesDelete(ctx, by, &rpc.SiteDeleteReq{Name: "web"}); err != nil {
		t.Fatal(err)
	}
	if c.siteDetached(ctx, "web") != 0 {
		t.Fatal("a new website of this name would start detached")
	}
}
