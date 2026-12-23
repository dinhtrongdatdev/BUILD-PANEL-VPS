package nginx

import (
	"regexp"
	"strings"
	"testing"
)

func render(t *testing.T, s Site) string {
	t.Helper()
	s.Name, s.Domains = "shop", []string{"shop.vn"}
	out, err := RenderSite(s, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out, "{") != strings.Count(out, "}") {
		t.Errorf("unbalanced braces:\n%s", out)
	}
	return out
}

func wants(t *testing.T, out string, lines ...string) {
	t.Helper()
	for _, l := range lines {
		if !strings.Contains(out, l) {
			t.Errorf("missing %q in\n%s", l, out)
		}
	}
}

func TestUpstreamPool(t *testing.T) {
	v := apiVar("shop")
	out := render(t, Site{Kind: KindProxy, Upstream: "http://127.0.0.1:3000/base/"})
	wants(t, out, "upstream "+v+"_app {", "\tserver 127.0.0.1:3000;", "keepalive 32;", "proxy_pass http://"+v+"_app/base/;",
		"proxy_redirect http://127.0.0.1:3000/base/ /;", "proxy_set_header Connection $"+v+"_conn;")
	if strings.Contains(out, "least_conn") || strings.Contains(out, "next_upstream") {
		t.Error("one copy needs no balancing")
	}
	// The administrator's own lines keep working.
	out = render(t, Site{Kind: KindProxy, Upstream: "http://127.0.0.1:3000", CustomLocation: "proxy_redirect off;"})
	if strings.Count(out, "proxy_redirect") != 1 {
		t.Error("proxy_redirect set twice")
	}
	for _, s := range []Site{
		{Kind: KindProxy, Upstream: "https://127.0.0.1:3000"}, {Kind: KindProxy, Upstream: "http://api.example.com"}, {Kind: KindProxy, Upstream: "http://localhost:3000"},
		{Kind: KindProxy, Upstream: "http://127.0.0.1:3000", CustomLocation: "proxy_set_header Host $proxy_host;"},
	} {
		if out = render(t, s); strings.Contains(out, "upstream ") || !strings.Contains(out, "proxy_pass "+s.Upstream+";") {
			t.Errorf("%s is not left as it was:\n%s", s.Upstream, out)
		}
	}

	out = render(t, Site{Kind: KindProject, Upstream: "http://127.0.0.1:8081", CopyPorts: []int{20001, 20002}})
	wants(t, out, "least_conn;", "server 127.0.0.1:8081 max_fails=0;", "server 127.0.0.1:20002 max_fails=0;", "proxy_next_upstream error;",
		"proxy_redirect http://127.0.0.1:20001/ /;")
	out = render(t, Site{Kind: KindProject, Upstream: "http://127.0.0.1:8081", CopyPorts: []int{20001}, Sticky: true})
	wants(t, out, "hash $binary_remote_addr consistent;")
	if out = render(t, Site{Kind: KindProxy, Upstream: "http://127.0.0.1:8081", CopyPorts: []int{20001}}); strings.Contains(out, "20001") {
		t.Error("only a project has copies")
	}
}

func TestAPICache(t *testing.T) {
	v := apiVar("shop")
	rules := []APIRule{{Path: "/api/products", CacheSec: 5}, {Path: "/api/item/*", CacheSec: 60, Conns: 9}, {Path: "/api/x", PerMin: 9}}
	out := render(t, Site{Kind: KindProxy, Upstream: "http://127.0.0.1:3000/", Streaming: true, APIRules: rules, CustomLocation: "add_header X-A b;"})
	wants(t, out, "proxy_cache_path /var/cache/nginx/vpanel/shop.api ", "inactive=120s", `location ~* "^/api/products/?$" {`,
		"proxy_cache_valid 200 5s;", "proxy_cache_valid 200 60s;", "proxy_pass http://"+v+"_app;", "add_header X-Cache $upstream_cache_status;",
		"proxy_cache_bypass $"+v+"_ck $"+v+"_id $"+v+"_ev;", "$http_authorization", "proxy_ignore_headers Cache-Control Expires;")
	if strings.Contains(out, `location ~* "^/api/x`) || strings.Count(out, "add_header X-A b;") != 3 || strings.Count(out, "proxy_buffering off;") != 1 {
		t.Errorf("wrong locations:\n%s", out)
	}

	// Who counts as nobody in particular.
	re := regexp.MustCompile(`(?s)map \$http_cookie .*?"~(\^.*?)" '';`)
	m := re.FindStringSubmatch(out)
	if m == nil {
		t.Fatal("no cookie map")
	}
	ck := regexp.MustCompile(m[1])
	for c, anonymous := range map[string]bool{
		"_ga=GA1.1.2; _ga_AB12=GS1; _fbp=fb.1": true, "_ga=1;": true, "__cf_bm=x": true,
		"session=1": false, "_ga=1; token=2": false, "token=2; _ga=1": false, "my_ga=1": false, "_ga": false, "_ga=1; x": false,
	} {
		if ck.MatchString(c) != anonymous {
			t.Errorf("cookie %q: anonymous should be %v", c, anonymous)
		}
	}

	out = render(t, Site{Kind: KindPHP, Root: "/www/wwwroot/shop", PHPSocket: "/run/vpanel-php-shop/fpm.sock", FastCGICache: true,
		APIRules: []APIRule{{Path: "/api/products", CacheSec: 5}, {Path: "/api/list.php", CacheSec: 5}}})
	wants(t, out, "fastcgi_cache_path /var/cache/nginx/vpanel/shop.api ", "fastcgi_param SCRIPT_FILENAME $realpath_root/index.php;",
		"fastcgi_param SCRIPT_NAME /index.php;", "fastcgi_cache vpanel_shop_api;", "fastcgi_cache vpanel_shop;")
	if strings.Count(out, "add_header X-Cache") != 1 {
		t.Error("X-Cache twice")
	}
	if strings.Index(out, "Upload folders") > strings.Index(out, `"^/api/products`) {
		t.Error("what is refused must come first")
	}

	for _, s := range []Site{
		{Kind: KindProxy, Upstream: "http://127.0.0.1:3000/base"},
		{Kind: KindProxy, Upstream: "http://127.0.0.1:3000", CustomServer: "location /api/ {\n\tproxy_pass http://127.0.0.1:4000;\n}"},
	} {
		s.Name, s.Domains, s.APIRules = "shop", []string{"shop.vn"}, rules[:1]
		if _, err := RenderSite(s, Options{}); err == nil {
			t.Errorf("accepted %+v", s)
		}
	}
	if out = render(t, Site{Kind: KindProxy, Upstream: "http://127.0.0.1:3000", CustomServer: "location = /ping {\n\treturn 200;\n}", APIRules: rules[:1]}); !strings.Contains(out, "proxy_cache ") {
		t.Error("another location is no obstacle")
	}
}
