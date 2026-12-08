package nginx

import (
	"strings"
	"testing"

	"vpanel/internal/tuner"
)

func TestDomains(t *testing.T) {
	good := map[string]string{
		"Example.COM":            "example.com",
		"www.example.com.":       "www.example.com",
		"xn--bcher-kva.example":  "xn--bcher-kva.example",
		"a-b.c-d.example.vn":     "a-b.c-d.example.vn",
		"  app.histay.tech  ":    "app.histay.tech",
		"1.example.com":          "1.example.com",
		"localhost.localdomain1": "localhost.localdomain1",
	}
	for in, want := range good {
		got, err := NormalizeDomain(in)
		if err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "example", "*.example.com", "exa mple.com", "-a.com", "a-.com", "a..com",
		"1.2.3.4", "::1", "a.com;", "a.com\nb", "bücher.example", "a.123", strings.Repeat("a", 64) + ".com"} {
		if got, err := NormalizeDomain(bad); err == nil {
			t.Errorf("%q accepted as %q", bad, got)
		}
	}
}

func TestUpstreams(t *testing.T) {
	good := map[string]string{
		"http://127.0.0.1:8080":         "http://127.0.0.1:8080",
		"http://localhost:3000/":        "http://localhost:3000/",
		"https://api.example.com/v1":    "https://api.example.com/v1",
		"http://[::1]:9000":             "http://[::1]:9000",
		"HTTP://Backend.Example.com:81": "http://backend.example.com:81",
		"http://a.com/{x}":              "http://a.com/%7Bx%7D", // escaped, never raw braces
	}
	for in, want := range good {
		got, err := NormalizeUpstream(in)
		if err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "ftp://a.com", "http://", "http://a.com:99999", "http://user:pw@a.com",
		"http://a.com/x;evil", "http://a.com/?q=1", "http://a.com/$host", "unix:/run/x.sock", "http://a b.com",
		"http://a.com:0"} {
		if got, err := NormalizeUpstream(bad); err == nil {
			t.Errorf("%q accepted as %q", bad, got)
		}
	}
}

func TestRenderSites(t *testing.T) {
	old := Options{Version: Version{1, 24, 0}, IPv6: true}
	newer := Options{Version: Version{1, 28, 0}}

	static := Site{Name: "blog", Domains: []string{"Blog.Example.com", "blog.example.com", "www.blog.example.com"},
		Kind: KindStatic, Root: "/www/wwwroot/blog.example.com"}
	out, err := RenderSite(static, old)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"server_name blog.example.com www.blog.example.com;", "listen [::]:80;",
		"root /www/wwwroot/blog.example.com;", "/var/log/nginx/blog.access.log", "location ^~ /.well-known/acme-challenge/",
		"deny all;"} {
		if !strings.Contains(out, want) {
			t.Errorf("static: missing %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "443") {
		t.Error("a site without a certificate must not listen on 443")
	}

	proxy := Site{Name: "shop", Domains: []string{"shop.example.com"}, Kind: KindProject, Upstream: "http://127.0.0.1:8081",
		HTTPS: true, ForceHTTPS: true, HSTS: true, MaxBodyMB: 200, Streaming: true}
	out, err = RenderSite(proxy, old)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"listen 443 ssl http2;", "return 301 https://$host$request_uri;",
		"ssl_certificate /etc/vpanel/certs/shop/fullchain.pem;", "proxy_pass http://127.0.0.1:8081;",
		"Strict-Transport-Security", "client_max_body_size 200m;", "proxy_buffering off;", "proxy_set_header Upgrade $http_upgrade;"} {
		if !strings.Contains(out, want) {
			t.Errorf("proxy: missing %q", want)
		}
	}
	// The challenge must be reachable over plain HTTP, before the redirect.
	if i, j := strings.Index(out, "acme-challenge"), strings.Index(out, "return 301"); i < 0 || i > j {
		t.Error("the ACME location must come before the HTTPS redirect")
	}
	out, _ = RenderSite(proxy, newer)
	if !strings.Contains(out, "http2 on;") || strings.Contains(out, "ssl http2") || strings.Contains(out, "[::]") {
		t.Errorf("nginx 1.28 without IPv6:\n%s", out)
	}

	for name, bad := range map[string]Site{
		"bad name":        {Name: "Blog_1", Domains: []string{"a.com"}, Kind: KindStatic, Root: "/www/wwwroot/a"},
		"no domain":       {Name: "a", Kind: KindStatic, Root: "/www/wwwroot/a"},
		"root outside":    {Name: "a", Domains: []string{"a.com"}, Kind: KindStatic, Root: "/etc"},
		"root traversal":  {Name: "a", Domains: []string{"a.com"}, Kind: KindStatic, Root: "/www/wwwroot/../../etc"},
		"root injection":  {Name: "a", Domains: []string{"a.com"}, Kind: KindStatic, Root: "/www/wwwroot/a;include /etc/shadow"},
		"bad upstream":    {Name: "a", Domains: []string{"a.com"}, Kind: KindProxy, Upstream: "http://a.com;evil"},
		"unknown kind":    {Name: "a", Domains: []string{"a.com"}, Kind: "php"},
		"huge body limit": {Name: "a", Domains: []string{"a.com"}, Kind: KindStatic, Root: "/www/wwwroot/a", MaxBodyMB: 99999},
	} {
		if _, err := RenderSite(bad, old); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRenderMainAndDefault(t *testing.T) {
	m := RenderMain(tuner.Nginx{WorkerProcesses: 2, WorkerConnections: 2048, RlimitNofile: 8192, SSLSessionCacheMB: 10})
	for _, want := range []string{"worker_processes 2;", "worker_connections 2048;", "server_tokens off;",
		"include /etc/nginx/vpanel/*.conf;", "ssl_protocols TLSv1.2 TLSv1.3;", "map $http_upgrade $connection_upgrade"} {
		if !strings.Contains(m, want) {
			t.Errorf("main: missing %q", want)
		}
	}
	if strings.Contains(m, "sites-enabled") {
		t.Error("the distribution's default site must not be included")
	}
	d := RenderDefault(Options{IPv6: false})
	if !strings.Contains(d, "return 444;") || !strings.Contains(d, "ssl_reject_handshake on;") || strings.Contains(d, "[::]") {
		t.Errorf("default:\n%s", d)
	}
}

func TestParseVersion(t *testing.T) {
	v, ok := ParseVersion("nginx version: nginx/1.24.0 (Ubuntu)")
	if !ok || v != (Version{1, 24, 0}) || v.http2Directive() {
		t.Fatalf("%v %v", v, ok)
	}
	if v, _ := ParseVersion("nginx version: nginx/1.25.1"); !v.http2Directive() {
		t.Fatal("1.25.1 uses http2 on")
	}
}
