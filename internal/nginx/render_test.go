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
		"root /www/wwwroot/blog.example.com;", "/var/log/nginx/blog.access.log vpanel;", "location ^~ /.well-known/acme-challenge/",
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

	// Hidden paths never reach the application, in every server block, and
	// after the administrator's own locations; one switch lets them through.
	const hidden = "location ~ /\\.(?!well-known/) {"
	proxy.CustomServer = "location ~ ^/\\.auth/ {\n\treturn 204;\n}"
	for _, kind := range []string{KindProject, KindProxy} {
		proxy.Kind, proxy.ForceHTTPS, proxy.AllowHidden = kind, false, false
		out, err = RenderSite(proxy, old)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(out, hidden); n != 2 {
			t.Errorf("%s: hidden paths refused in %d of 2 server blocks\n%s", kind, n, out)
		}
		if strings.Index(out, `^/\.auth/`) > strings.Index(out, hidden) {
			t.Errorf("%s: the administrator's location must come first", kind)
		}
		proxy.AllowHidden = true
		if out, _ = RenderSite(proxy, old); strings.Contains(out, "deny all;") {
			t.Errorf("%s: hidden paths refused although allowed", kind)
		}
	}

	for name, bad := range map[string]Site{
		"bad name":        {Name: "Blog_1", Domains: []string{"a.com"}, Kind: KindStatic, Root: "/www/wwwroot/a"},
		"no domain":       {Name: "a", Kind: KindStatic, Root: "/www/wwwroot/a"},
		"root outside":    {Name: "a", Domains: []string{"a.com"}, Kind: KindStatic, Root: "/etc"},
		"root traversal":  {Name: "a", Domains: []string{"a.com"}, Kind: KindStatic, Root: "/www/wwwroot/../../etc"},
		"root injection":  {Name: "a", Domains: []string{"a.com"}, Kind: KindStatic, Root: "/www/wwwroot/a;include /etc/shadow"},
		"bad upstream":    {Name: "a", Domains: []string{"a.com"}, Kind: KindProxy, Upstream: "http://a.com;evil"},
		"unknown kind":    {Name: "a", Domains: []string{"a.com"}, Kind: "perl"},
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

func TestRenderPHPSite(t *testing.T) {
	s := Site{Name: "shop", Domains: []string{"shop.example.com"}, Kind: KindPHP, Root: "/www/wwwroot/shop",
		PHPSocket: "/run/vpanel-php/shop/fpm.sock", MaxBodyMB: 128, TimeoutSec: 120, HTTPS: true, HSTS: true,
		NoExecDirs: []string{"wp-content/cache", "uploads", "/data/"}}
	out, err := RenderSite(s, Options{Version: Version{1, 26, 0}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"root /www/wwwroot/shop;",
		"index index.php index.html index.htm;",
		"try_files $uri $uri/ /index.php$is_args$args;",
		"fastcgi_pass unix:/run/vpanel-php/shop/fpm.sock;",
		"fastcgi_param SCRIPT_FILENAME $realpath_root$fastcgi_script_name;",
		"fastcgi_param HTTP_PROXY \"\";",
		"fastcgi_read_timeout 120s;",
		"client_max_body_size 128m;",
		`location ~* ^/(?:wp-content/uploads|uploads|storage|files|media|wp-content/cache|data)/.*\.(?:php[0-9]?|phtml|phar|pht)$ {`,
		"expires 30d;",
		"location ~ /\\.(?!well-known/) {",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "fastcgi_cache") {
		t.Error("cache rendered while off")
	}
	// The upload-folder rule must come before the PHP location (regex
	// locations match in order).
	if strings.Index(out, "/.*\\.(?:php[0-9]?") > strings.Index(out, "location ~ \\.php$") {
		t.Error("upload folders are checked after the PHP location")
	}

	s.FastCGICache, s.CacheMinutes = true, 30
	out, err = RenderSite(s, Options{Version: Version{1, 26, 0}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"fastcgi_cache_path /var/cache/nginx/vpanel/shop levels=1:2 keys_zone=vpanel_shop:16m",
		"fastcgi_cache vpanel_shop;",
		"fastcgi_cache_valid 200 301 302 30m;",
		"fastcgi_cache_bypass $vpanel_nocache;",
		"wordpress_logged_in",
		"add_header X-Cache $upstream_cache_status;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Count(out, "fastcgi_cache_path") != 1 {
		t.Error("the cache zone must be declared once per file")
	}

	for name, bad := range map[string]Site{
		"socket outside /run": {Name: "a", Domains: []string{"a.com"}, Kind: KindPHP, Root: "/www/wwwroot/a", PHPSocket: "/tmp/x.sock"},
		"socket escape":       {Name: "a", Domains: []string{"a.com"}, Kind: KindPHP, Root: "/www/wwwroot/a", PHPSocket: "/run/../etc/x.sock"},
		"root outside":        {Name: "a", Domains: []string{"a.com"}, Kind: KindPHP, Root: "/etc", PHPSocket: "/run/vpanel-php/a/fpm.sock"},
		"noexec escape":       {Name: "a", Domains: []string{"a.com"}, Kind: KindPHP, Root: "/www/wwwroot/a", PHPSocket: "/run/vpanel-php/a/fpm.sock", NoExecDirs: []string{"../x"}},
		"noexec regex":        {Name: "a", Domains: []string{"a.com"}, Kind: KindPHP, Root: "/www/wwwroot/a", PHPSocket: "/run/vpanel-php/a/fpm.sock", NoExecDirs: []string{"a|b"}},
	} {
		if _, err := RenderSite(bad, Options{}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRenderCustomDomains(t *testing.T) {
	base := Site{Name: "app", Domains: []string{"app.saas.test"}, Kind: KindProxy, Upstream: "http://127.0.0.1:9000", HTTPS: true,
		Custom: []CustomDomain{{Name: "A.customer.test", HasCert: true}, {Name: "b.customer.test"}, {Name: "app.saas.test"}}}
	out, err := RenderSite(base, Options{Version: Version{1, 26, 0}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"\tserver_name app.saas.test a.customer.test b.customer.test;\n", // port 80: every name
		"\tserver_name app.saas.test b.customer.test;\n",                 // the site's certificate
		"\tserver_name a.customer.test;\n\tssl_certificate " + CustomCertDir("a.customer.test") + "/fullchain.pem;\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if n := strings.Count(out, "location ^~ /.well-known/acme-challenge/"); n != 3 {
		t.Errorf("ACME challenge in %d server blocks, want 3", n)
	}
	// Without a certificate of its own, a site still serves its customers'
	// certified names over HTTPS.
	base.HTTPS = false
	out, _ = RenderSite(base, Options{})
	if strings.Count(out, "listen 443") != 1 || strings.Contains(out, CertDir+"/app/") {
		t.Errorf("no site certificate:\n%s", out)
	}
	base.Custom = []CustomDomain{{Name: "bad domain"}}
	if _, err := RenderSite(base, Options{}); err == nil {
		t.Error("a bad customer's domain was rendered")
	}
}

func TestRenderTraffic(t *testing.T) {
	c := RenderTraffic()
	for _, want := range []string{"log_format vpanel '$remote_addr - $remote_user [$time_local] \"$request\" $status $body_bytes_sent \"$http_referer\" \"$http_user_agent\" $request_time $realip_remote_addr';",
		"set_real_ip_from 173.245.48.0/20;", "set_real_ip_from 2606:4700::/32;", "real_ip_header CF-Connecting-IP;"} {
		if !strings.Contains(c, want) {
			t.Errorf("traffic conf lacks %q:\n%s", want, c)
		}
	}
	if strings.Contains(c, "0.0.0.0/0") || strings.Contains(c, "set_real_ip_from ::/0") {
		t.Error("everyone may set the visitor's address")
	}
}

func TestRenderRateLimit(t *testing.T) {
	s := Site{Name: "shop-vn", Domains: []string{"shop.vn"}, Kind: KindStatic, Root: "/www/wwwroot/shop.vn", HTTPS: true,
		RateLimit: 20, RateBurst: 100}
	conf, err := RenderSite(s, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(strings.SplitN(conf, "\n", 3)[1], "limit_req_zone $binary_remote_addr zone=vpanel_rl_shop_vn:10m rate=20r/s;") {
		t.Errorf("zone is not at the top:\n%s", conf)
	}
	// Every server block (plain HTTP and HTTPS) is limited.
	if n := strings.Count(conf, "limit_req zone=vpanel_rl_shop_vn burst=100 nodelay;"); n != strings.Count(conf, "server {") || n < 2 {
		t.Errorf("%d limited of %d servers:\n%s", n, strings.Count(conf, "server {"), conf)
	}
	if !strings.Contains(conf, "limit_req_status 429;") {
		t.Error("no 429")
	}
	// Refusals must reach the site's error log, whose level is the default
	// "error": the panel bans from them.
	if !strings.Contains(conf, "limit_req_log_level error;") || !strings.Contains(conf, "error_log /var/log/nginx/shop-vn.error.log;") {
		t.Errorf("refusals would not be logged:\n%s", conf)
	}
	s.RateLimit = 0
	if conf, _ := RenderSite(s, Options{}); strings.Contains(conf, "limit_req") {
		t.Error("a site without a limit is limited")
	}
	for _, bad := range []Site{{RateLimit: -1}, {RateLimit: MaxRate + 1}, {RateLimit: 5, RateBurst: MaxBurst + 1}} {
		b := s
		b.RateLimit, b.RateBurst = bad.RateLimit, bad.RateBurst
		if _, err := RenderSite(b, Options{}); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
