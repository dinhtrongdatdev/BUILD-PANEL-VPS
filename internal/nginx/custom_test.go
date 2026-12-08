package nginx

import (
	"strings"
	"testing"
)

var chk = Check{Name: "shop", Domains: []string{"shop.example.com", "www.shop.example.com"}}

func TestLex(t *testing.T) {
	ss, err := lex(`# comment
location /api/ {
	proxy_set_header X-A "a;b {c}"; # trailing
	return 301 https://${host}$request_uri;
}
rewrite ^/old/(.*)$ /new/$1 permanent;`)
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 4 || ss[0].name != "location" || !ss[0].block || ss[1].parent != "location" ||
		ss[1].args[1] != "a;b {c}" || ss[2].args[1] != "https://${host}$request_uri" || ss[3].line != 6 || ss[3].depth != 0 {
		t.Fatalf("%+v", ss)
	}
	for _, bad := range []string{"location / {", "}", "return 404", `add_header X "a;`, "listen 80 }"} {
		if _, err := lex(bad); err == nil {
			t.Errorf("%q should not parse", bad)
		}
	}
}

func TestCheckSnippet(t *testing.T) {
	good := []string{
		"",
		"location /static/ {\n\talias /www/wwwroot/shop/static/;\n\texpires 30d;\n}",
		"try_files $uri $uri/ /index.html;",
		"add_header X-Frame-Options SAMEORIGIN always;\nlocation = /robots.txt { return 200 \"User-agent: *\\n\"; }",
		"access_log /var/log/nginx/shop.api.log;",
		"error_log off;",
		"root /www/wwwroot/$host;",
		"auth_basic \"Riêng\";\nauth_basic_user_file /etc/nginx/htpasswd-shop;",
	}
	for _, g := range good {
		if err := CheckSnippet(g, chk); err != nil {
			t.Errorf("%q: %v", g, err)
		}
	}
	bad := map[string]string{
		"include /etc/shadow;":                          "include",
		"access_log /etc/cron.d/x;":                     "access_log",
		"access_log /var/log/nginx/$arg_x;":             "biến",
		"access_log /var/log/nginx/../../etc/x;":        "..",
		"root /etc;":                                    "root",
		"alias /var/lib/vpanel/;":                       "alias",
		"location / { root /root; }":                    "root",
		"perl_set $x 'sub { 1 }';":                      "perl_set",
		"js_import /x.js;":                              "js_import",
		"content_by_lua \"os.execute('id')\";":          "lua",
		"listen 8090;":                                  "listen",
		"server_name evil.example;":                     "server_name",
		"ssl_certificate /etc/vpanel/certs/shop/a.pem;": "chứng chỉ",
		"dav_methods PUT;":                              "WebDAV",
		"root relative/path;":                           "tuyệt đối",
		"client_body_temp_path /tmp;":                   "client_body_temp_path",
	}
	for text, want := range bad {
		err := CheckSnippet(text, chk)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want an error about %q", text, err, want)
		}
	}
}

const fullOK = `server {
	listen 80;
	listen [::]:80;
	server_name shop.example.com www.shop.example.com;
	location ^~ /.well-known/acme-challenge/ {
		root /var/lib/vpanel-acme;
	}
	location / {
		return 301 https://$host$request_uri;
	}
}
server {
	listen 443 ssl;
	http2 on;
	server_name shop.example.com;
	ssl_certificate /etc/vpanel/certs/shop/fullchain.pem;
	ssl_certificate_key /etc/vpanel/certs/shop/privkey.pem;
	location / {
		proxy_pass http://127.0.0.1:8090;
	}
}
`

func TestCheckFull(t *testing.T) {
	w, err := CheckFull(fullOK, chk, true)
	if err != nil || len(w) != 0 {
		t.Fatalf("%v %v", w, err)
	}
	// No ACME location: warned, not refused.
	noACME := strings.Replace(fullOK, "/.well-known/acme-challenge/", "/x/", 1)
	if w, err := CheckFull(noACME, chk, true); err != nil || len(w) != 1 || !strings.Contains(w[0], "acme-challenge") {
		t.Fatalf("no acme: %v %v", w, err)
	}
	// No 443 block while the site has a certificate.
	only80 := fullOK[:strings.Index(fullOK, "server {\n\tlisten 443")]
	if w, _ := CheckFull(only80, chk, true); len(w) != 1 || !strings.Contains(w[0], "443") {
		t.Fatalf("only 80: %v", w)
	}
	if w, _ := CheckFull(only80, chk, false); len(w) != 0 {
		t.Fatalf("only 80 without a certificate: %v", w)
	}
	bad := map[string]string{
		"":              "trống",
		"location / {}": "server",
		strings.Replace(fullOK, "listen 80;", "listen 8090;", 1):                                                "80 và 443",
		strings.Replace(fullOK, "listen 80;", "listen 80 default_server;", 1):                                   "default_server",
		strings.Replace(fullOK, "server_name shop.example.com;", "server_name other.example;", 1):               "other.example",
		strings.Replace(fullOK, "/etc/vpanel/certs/shop/privkey.pem", "/etc/vpanel/tls/key.pem", 1):             "chứng chỉ của website này",
		strings.Replace(fullOK, "/etc/vpanel/certs/shop/privkey.pem", "/etc/vpanel/certs/other/privkey.pem", 1): "chứng chỉ của website này",
		"log_format x '$host';\n" + fullOK:                                                                      "ngoài cùng",
		strings.Replace(fullOK, "http2 on;", "include /etc/nginx/snippets/x.conf;", 1):                          "include",
	}
	for text, want := range bad {
		_, err := CheckFull(text, chk, true)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q…: got %v, want an error about %q", firstLine(text), err, want)
		}
	}
	// upstream and limit_req_zone may sit beside the server blocks.
	extra := "upstream shop_app {\n\tserver 127.0.0.1:8090;\n}\nlimit_req_zone $binary_remote_addr zone=shop:10m rate=10r/s;\n" + fullOK
	if _, err := CheckFull(extra, chk, true); err != nil {
		t.Fatal(err)
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func TestRenderSnippets(t *testing.T) {
	s := Site{Name: "shop", Domains: []string{"shop.example.com"}, Kind: KindProxy, Upstream: "http://127.0.0.1:8090", HTTPS: true,
		CustomServer: "location /static/ {\n\talias /www/wwwroot/shop/static/;\n}", CustomLocation: "proxy_set_header X-App shop;"}
	out, err := RenderSite(s, Options{})
	if err != nil {
		t.Fatal(err)
	}
	// In both server blocks (no forced redirect), the location one inside location /.
	if strings.Count(out, "\tlocation /static/ {\n\t\talias /www/wwwroot/shop/static/;\n\t}") != 2 {
		t.Fatalf("server snippet:\n%s", out)
	}
	if strings.Count(out, "\t\tproxy_set_header X-App shop;\n\t\t# Hết cấu hình bổ sung\n\t}") != 2 {
		t.Fatalf("location snippet:\n%s", out)
	}
	// With HTTPS forced, the port 80 block only redirects.
	s.ForceHTTPS = true
	out, _ = RenderSite(s, Options{})
	if strings.Count(out, "location /static/") != 1 {
		t.Fatalf("redirect block got the snippet:\n%s", out)
	}
	if _, err := CheckFull(out, chk, true); err != nil {
		t.Fatalf("the panel's own file must pass the full-file check: %v", err)
	}
}
