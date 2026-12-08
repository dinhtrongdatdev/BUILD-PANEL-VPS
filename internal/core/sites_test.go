package core

import (
	"context"
	"testing"

	"vpanel/internal/acme"
	"vpanel/internal/rpc"
)

func TestSites(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}

	s, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{"Shop.Example.com", "www.shop.example.com", ""}, Kind: "static"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "shop-example-com" || s.Root != "/www/wwwroot/shop.example.com" || len(s.Domains) != 2 || s.Target != s.Root {
		t.Fatalf("defaults: %+v", s)
	}
	// A domain belongs to one site.
	if _, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{"www.shop.example.com"}, Kind: "static"}); err == nil {
		t.Fatal("a domain was given to two sites")
	}
	for name, bad := range map[string]rpc.SiteSettings{
		"no domain":       {Kind: "static"},
		"wildcard":        {Domains: []string{"*.a.com"}, Kind: "static"},
		"root outside":    {Domains: []string{"b.com"}, Kind: "static", Root: "/etc"},
		"bad upstream":    {Domains: []string{"b.com"}, Kind: "proxy", Upstream: "file:///etc/passwd"},
		"unknown project": {Domains: []string{"b.com"}, Kind: "project", Project: "nope"},
		"unknown kind":    {Domains: []string{"b.com"}, Kind: "php"},
		"bad name":        {Name: "Bad Name", Domains: []string{"b.com"}, Kind: "static"},
	} {
		if _, err := c.sitesCreate(ctx, call, &bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	p, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Name: "api", Domains: []string{"api.example.com"}, Kind: "proxy", Upstream: "http://127.0.0.1:9000"})
	if err != nil || p.Target != "http://127.0.0.1:9000" {
		t.Fatalf("proxy: %+v %v", p, err)
	}
	up, err := c.sitesUpdate(ctx, call, &rpc.SiteSettings{Name: "api", Domains: []string{"api.example.com", "api2.example.com"},
		Kind: "proxy", Upstream: "http://127.0.0.1:9001", Streaming: true, ForceHTTPS: true})
	if err != nil || len(up.Domains) != 2 || up.Target != "http://127.0.0.1:9001" {
		t.Fatalf("update: %+v %v", up, err)
	}

	// An uploaded certificate is checked against its key.
	cert, key, _ := acme.SelfSigned([]string{"api.example.com"})
	_, otherKey, _ := acme.SelfSigned([]string{"x.example.com"})
	if _, err := c.sitesSSL(ctx, call, &rpc.SiteSSLReq{Name: "api", Mode: "custom", Cert: string(cert), Key: string(otherKey)}); err == nil {
		t.Fatal("a key that does not match was accepted")
	}
	res, err := c.sitesSSL(ctx, call, &rpc.SiteSSLReq{Name: "api", Mode: "custom", Cert: string(cert), Key: string(key)})
	if err != nil || res.Site == nil || res.Site.Cert.Mode != "custom" || res.Site.Cert.NotAfter == 0 {
		t.Fatalf("custom: %+v %v", res, err)
	}
	if _, err := c.sitesSSL(ctx, call, &rpc.SiteSSLReq{Name: "api", Mode: "letsencrypt"}); err == nil {
		t.Fatal("Let's Encrypt without accepting its agreement")
	}
	if _, err := c.sitesSSL(ctx, call, &rpc.SiteSSLReq{Name: "api", Mode: "letsencrypt", AgreeTOS: true, Email: "not an email"}); err == nil {
		t.Fatal("a bad email was accepted")
	}
	if res, err := c.sitesSSL(ctx, call, &rpc.SiteSSLReq{Name: "api", Mode: "none"}); err != nil || res.Site.Cert.Mode != "" || res.Site.ForceHTTPS {
		t.Fatalf("none: %+v %v", res, err)
	}

	list, err := c.sitesList(ctx, call, &rpc.Empty{})
	if err != nil || len(list.Sites) != 2 {
		t.Fatalf("list: %+v %v", list, err)
	}
	if _, err := c.sitesDelete(ctx, call, &rpc.SiteDeleteReq{Name: "api"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.sitesGet(ctx, call, &rpc.SiteNameReq{Name: "api"}); err == nil {
		t.Fatal("deleted site still there")
	}
}
