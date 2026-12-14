package core

import (
	"context"
	"strings"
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
		"wildcard TLD":    {Domains: []string{"*.com"}, Kind: "static"},
		"two wildcards":   {Domains: []string{"*.*.a.com"}, Kind: "static"},
		"root outside":    {Domains: []string{"b.com"}, Kind: "static", Root: "/etc"},
		"bad upstream":    {Domains: []string{"b.com"}, Kind: "proxy", Upstream: "file:///etc/passwd"},
		"unknown project": {Domains: []string{"b.com"}, Kind: "project", Project: "nope"},
		"unknown kind":    {Domains: []string{"b.com"}, Kind: "perl"},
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

// A site may hold "*.example.com" (SaaS subdomains behind Cloudflare): it
// takes an uploaded certificate, Let's Encrypt is refused up front.
func TestWildcardSite(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}
	s, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{"*.App.example.com", "app.example.com"}, Kind: "static"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "wildcard-app-example-com" || s.Root != "/www/wwwroot/wildcard.app.example.com" ||
		len(s.Domains) != 2 || s.Domains[0] != "*.app.example.com" {
		t.Fatalf("defaults: %+v", s)
	}
	v, err := c.sitesNginx(ctx, call, &rpc.SiteNameReq{Name: s.Name})
	if err != nil || !strings.Contains(v.Generated, "server_name *.app.example.com app.example.com;") {
		t.Fatalf("nginx: %v\n%s", err, v.Generated)
	}
	if _, err := c.sitesSSL(ctx, call, &rpc.SiteSSLReq{Name: s.Name, Mode: "letsencrypt", AgreeTOS: true}); err == nil ||
		!strings.Contains(err.Error(), "wildcard") {
		t.Fatalf("Let's Encrypt for a wildcard: %v", err)
	}
	if err := c.issueCert(ctx, nopLog{}, s.Name, "", ""); err == nil || !strings.Contains(err.Error(), "wildcard") {
		t.Fatalf("renewal for a wildcard: %v", err)
	}
	cert, key, _ := acme.SelfSigned([]string{"app.example.com", "*.app.example.com"})
	res, err := c.sitesSSL(ctx, call, &rpc.SiteSSLReq{Name: s.Name, Mode: "custom", Cert: string(cert), Key: string(key)})
	if err != nil || res.Site.Cert.Mode != "custom" {
		t.Fatalf("upload: %+v %v", res, err)
	}
	// The exact name is still free for another site; the wildcard is not.
	if _, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{"*.app.example.com"}, Kind: "static", Name: "dup"}); err == nil {
		t.Fatal("a wildcard was given to two sites")
	}
	if _, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{"shop.app.example.com"}, Kind: "static"}); err != nil {
		t.Fatalf("an exact name under the wildcard: %v", err)
	}
}

type nopLog struct{}

func (nopLog) Printf(string, ...any)       {}
func (nopLog) Write(p []byte) (int, error) { return len(p), nil }

func TestSiteNginxConfig(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}
	if _, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Name: "shop", Domains: []string{"shop.example.com"}, Kind: "proxy", Upstream: "http://127.0.0.1:9000"}); err != nil {
		t.Fatal(err)
	}
	v, err := c.sitesNginx(ctx, call, &rpc.SiteNameReq{Name: "shop"})
	if err != nil || v.Mode != "panel" || v.Server != "" || len(v.History) != 0 || len(v.Warnings) != 0 {
		t.Fatalf("fresh: %+v %v", v, err)
	}
	// Snippets go into the file the panel writes.
	set := func(ng rpc.SiteNginx) (*rpc.SiteNginxResp, error) {
		return c.sitesNginxSet(ctx, call, &rpc.SiteNginxSetReq{Name: "shop", SiteNginx: ng})
	}
	v, err = set(rpc.SiteNginx{Server: "location /static/ {\r\n\talias /www/wwwroot/shop/static/;\r\n}\r\n\r\n", Location: "proxy_set_header X-App shop;"})
	if err != nil || v.Server != "location /static/ {\n\talias /www/wwwroot/shop/static/;\n}" || len(v.History) != 1 {
		t.Fatalf("snippets: %+v %v", v, err)
	}
	if !strings.Contains(v.Generated, "\t\talias /www/wwwroot/shop/static/;") || !strings.Contains(v.Generated, "\t\tproxy_set_header X-App shop;") {
		t.Fatalf("generated:\n%s", v.Generated)
	}
	// Refused: nothing changes.
	if _, err := set(rpc.SiteNginx{Server: "access_log /etc/cron.d/x;"}); err == nil {
		t.Fatal("a log file outside /var/log/nginx was accepted")
	}
	if _, err := set(rpc.SiteNginx{Mode: "full", Full: "server {\n\tlisten 8090;\n\tserver_name shop.example.com;\n}"}); err == nil {
		t.Fatal("a full file listening on another port was accepted")
	}
	// A full file that forgets the ACME challenge is saved, with a warning;
	// updating the site's settings does not overwrite it.
	full := "server {\n\tlisten 80;\n\tserver_name shop.example.com;\n\tlocation / {\n\t\tproxy_pass http://127.0.0.1:9000;\n\t}\n}"
	v, err = set(rpc.SiteNginx{Mode: "full", Full: full, Server: v.Server})
	if err != nil || v.Mode != "full" || len(v.Warnings) != 1 || !strings.Contains(v.Warnings[0], "acme-challenge") || v.Server == "" {
		t.Fatalf("full: %+v %v", v, err)
	}
	r, _ := c.loadSite(ctx, "shop")
	if conf, _ := c.renderSite(ctx, r); conf != full+"\n" {
		t.Fatalf("the full file is not what nginx gets:\n%s", conf)
	}
	if _, err := c.sitesUpdate(ctx, call, &rpc.SiteSettings{Name: "shop", Domains: []string{"shop.example.com"}, Kind: "proxy", Upstream: "http://127.0.0.1:9001"}); err != nil {
		t.Fatal(err)
	}
	v, _ = c.sitesNginx(ctx, call, &rpc.SiteNameReq{Name: "shop"})
	if len(v.Warnings) != 2 || !strings.Contains(v.Warnings[1], "127.0.0.1:9001") {
		t.Fatalf("after moving the upstream: %v", v.Warnings)
	}
	// Earlier versions come back; only the last ten are kept.
	old, err := c.sitesNginxVersion(ctx, call, &rpc.SiteNginxVersionReq{Name: "shop", ID: v.History[1].ID})
	if err != nil || old.Mode != "panel" || old.Location != "proxy_set_header X-App shop;" {
		t.Fatalf("version: %+v %v", old, err)
	}
	for i := 0; i < 12; i++ {
		if _, err := set(rpc.SiteNginx{Location: "proxy_set_header X-N " + strings.Repeat("a", i+1) + ";"}); err != nil {
			t.Fatal(err)
		}
	}
	v, _ = c.sitesNginx(ctx, call, &rpc.SiteNameReq{Name: "shop"})
	var n int
	_ = h.db.QueryRow("SELECT COUNT(*) FROM site_nginx_history WHERE site = 'shop'").Scan(&n)
	if len(v.History) != 10 || n != 10 || v.Mode != "panel" || v.Full != "" {
		t.Fatalf("history: %d listed, %d kept, mode %s", len(v.History), n, v.Mode)
	}
	p, err := c.sitesNginxPreview(ctx, call, &rpc.SiteNginxSetReq{Name: "shop", SiteNginx: rpc.SiteNginx{Location: "proxy_set_header X-Preview 1;"}})
	if err != nil || !strings.Contains(p.File, "X-Preview") {
		t.Fatalf("preview: %+v %v", p, err)
	}
	if _, err := c.sitesDelete(ctx, call, &rpc.SiteDeleteReq{Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	_ = h.db.QueryRow("SELECT COUNT(*) FROM site_nginx_history WHERE site = 'shop'").Scan(&n)
	if n != 0 {
		t.Fatal("history outlived its site")
	}
}
