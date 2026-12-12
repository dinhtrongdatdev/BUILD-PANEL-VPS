package core

import (
	"context"
	"strings"
	"testing"

	"vpanel/internal/rpc"
)

func TestPHPSites(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}

	s, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{"blog.example.com"}, Kind: "php", PHP: "8.3",
		NoExecDirs: []string{"wp-content/cache/", "uploads"}, FastCGICache: true})
	if err != nil {
		t.Fatal(err)
	}
	if s.Root != "/www/wwwroot/blog.example.com" || s.PHPState == nil || s.PHPState.User != "web-blog-example-com" ||
		s.PHPState.Unit != "vpanel-php-blog-example-com.service" || s.PHPState.Children <= 0 || s.PHPState.MemoryMaxMB <= 0 {
		t.Fatalf("php site: %+v %+v", s, s.PHPState)
	}
	if len(s.NoExecDirs) != 1 || s.NoExecDirs[0] != "wp-content/cache" {
		t.Fatalf("no-exec folders: %v (defaults are not stored again)", s.NoExecDirs)
	}
	r, _ := c.loadSite(ctx, s.Name)
	conf, err := c.renderSite(ctx, r)
	if err != nil || !strings.Contains(conf, "fastcgi_pass unix:/run/vpanel-php/blog-example-com/fpm.sock;") ||
		!strings.Contains(conf, "fastcgi_cache vpanel_blog_example_com;") {
		t.Fatalf("nginx: %v\n%s", err, conf)
	}

	for name, bad := range map[string]rpc.SiteSettings{
		"no version":     {Domains: []string{"p1.com"}, Kind: "php"},
		"bad version":    {Domains: []string{"p1.com"}, Kind: "php", PHP: "5.6"},
		"memory":         {Domains: []string{"p1.com"}, Kind: "php", PHP: "8.3", PHPMemoryMB: 8},
		"children":       {Domains: []string{"p1.com"}, Kind: "php", PHP: "8.3", PHPChildren: 1000},
		"timeout":        {Domains: []string{"p1.com"}, Kind: "php", PHP: "8.3", TimeoutSec: 2},
		"no-exec escape": {Domains: []string{"p1.com"}, Kind: "php", PHP: "8.3", NoExecDirs: []string{"../etc"}},
		"root outside":   {Domains: []string{"p1.com"}, Kind: "php", PHP: "8.3", Root: "/var/www"},
	} {
		if _, err := c.sitesCreate(ctx, call, &bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	// Becoming a static site drops every PHP setting.
	up, err := c.sitesUpdate(ctx, call, &rpc.SiteSettings{Name: s.Name, Domains: s.Domains, Kind: "static", PHP: "8.3", FastCGICache: true})
	if err != nil || up.PHP != "" || up.FastCGICache || up.PHPState != nil {
		t.Fatalf("to static: %+v %v", up, err)
	}
	if _, err := c.sitesPHPAction(ctx, call, &rpc.SitePHPActionReq{Name: s.Name, Action: "purge"}); err == nil {
		t.Fatal("purge on a static site")
	}

	// The defaults the form offers.
	list, err := c.sitesList(ctx, call, &rpc.Empty{})
	if err != nil || list.PHP.Children <= 0 || list.PHP.MemoryLimitMB <= 0 || len(list.PHP.NoExecDirs) == 0 {
		t.Fatalf("defaults: %+v %v", list.PHP, err)
	}

	// Nothing is installed on a development machine; versions are still offered.
	info, err := c.phpInfo(ctx, call, &rpc.Empty{})
	if err != nil || len(info.Installed) != 0 || len(info.Available) == 0 || info.Available[0] != "8.5" {
		t.Fatalf("info: %+v %v", info, err)
	}
	if _, err := c.phpInstall(ctx, call, &rpc.PHPVersionReq{Version: "5.6"}); err == nil {
		t.Fatal("PHP 5.6 offered")
	}
	if _, err := c.phpUninstall(ctx, call, &rpc.PHPVersionReq{Version: "8.3"}); err == nil {
		t.Fatal("uninstalled a version that is not there")
	}
	if _, err := c.phpConfigSet(ctx, call, &rpc.PHPConfigSetReq{Version: "8.3", Values: map[string]string{"opcache_mb": "1"}}); err == nil {
		t.Fatal("OPcache of 1 MB accepted")
	}
	if _, err := c.phpConfigSet(ctx, call, &rpc.PHPConfigSetReq{Version: "8.3", Custom: "disable_functions = "}); err == nil {
		t.Fatal("custom php.ini may not touch disable_functions")
	}
	if _, err := c.serviceUninstall(ctx, call, &rpc.ServiceUninstallReq{Name: "php"}); err == nil {
		t.Fatal("PHP removed as a whole")
	}
}

func TestPHPMethodsAreGuarded(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()
	_, err := call[rpc.PHPVersionReq, rpc.JobStartResp](h, rpc.MPHPUninstall, m, &rpc.PHPVersionReq{Version: "8.3"})
	wantCode(t, err, 403, "elevation_required")
	_, err = call[rpc.PHPConfigSetReq, rpc.ServiceConfig](h, rpc.MPHPConfigSet, m, &rpc.PHPConfigSetReq{Version: "8.3"})
	wantCode(t, err, 403, "elevation_required")
	_, err = call[rpc.SiteNameReq, rpc.Empty](h, rpc.MSitesFixPerms, m, &rpc.SiteNameReq{Name: "x"})
	wantCode(t, err, 403, "elevation_required")
}
