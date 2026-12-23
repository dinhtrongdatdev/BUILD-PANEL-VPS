package nginx

import (
	"regexp"
	"strings"
	"testing"
)

func TestAPIRegex(t *testing.T) {
	for _, x := range []struct {
		rule, path string
		want       bool
	}{
		{"/", "/", true}, {"/", "/a", false},
		{"/api/user/*", "/api/user/17", true}, {"/api/user/*", "/API/User/17/", true},
		{"/api/user/*", "/api/user", false}, {"/api/user/*", "/api/user/17/orders", false},
		{"/a.b", "/a.b", true}, {"/a.b", "/axb", false},
	} {
		if got := regexp.MustCompile("(?i)" + apiRegex(x.rule)).MatchString(x.path); got != x.want {
			t.Errorf("%s ~ %s: %v", x.rule, x.path, got)
		}
	}
	for _, bad := range []string{"", "api", "/a//b", `/a"b`, `/a\b`, "/a;b", "/a{b", "/a\nb", "/logo.png", "/" + strings.Repeat("a", 200)} {
		if _, err := NormalizeAPIPath(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if p, err := NormalizeAPIPath("/tìm/"); err != nil || p != "/tìm" {
		t.Errorf("%q %v", p, err)
	}
}

func TestRenderAPIRules(t *testing.T) {
	name := strings.Repeat("a", 63)
	s := Site{Name: name, Domains: []string{"shop.vn"}, Kind: KindProxy, Upstream: "http://127.0.0.1:3000", HTTPS: true, ForceHTTPS: true,
		APIRules: []APIRule{{Path: "/api/*", PerMin: 60}, {Path: "/api/pay", First: true}, {Path: "/api/search", PerMin: 400, Conns: 10}}, OthersMax: 200}
	out, err := RenderSite(s, Options{})
	if err != nil {
		t.Fatal(err)
	}
	v := apiVar(name)
	for _, want := range []string{
		`"~*^/api/pay/?$" first;`, `"~*^/api/search/?$" 2;`, `"~*^/api/[^/]+/?$" 3;`,
		"limit_req_zone $" + v + "_r2 zone=" + v + "_r2:1m rate=400r/m;",
		"limit_req zone=" + v + "_r2 burst=100 nodelay;", "limit_req zone=" + v + "_r3 burst=15 nodelay;",
		"limit_conn " + v + "_c2 10;", "limit_conn " + v + "_o 200;", "limit_req_status 429;", "limit_conn_status 429;",
	} {
		if strings.Count(out, want) != 1 { // the redirect to HTTPS is not limited
			t.Errorf("%d× %s\n%s", strings.Count(out, want), want, out)
		}
	}
	if strings.Index(out, "/api/pay/?$") > strings.Index(out, "/api/[^/]+/?$") {
		t.Error("a whole name goes before *")
	}
	// Names longer than this do not fit nginx's table of variables.
	for _, m := range regexp.MustCompile(`\$(vpanel_a\w+)`).FindAllStringSubmatch(out, -1) {
		if len(m[1]) > 46 {
			t.Errorf("%s is too long", m[1])
		}
	}
	// With the website's own limit the status is not set twice.
	s.RateLimit, s.RateBurst = 10, 20
	if out, err = RenderSite(s, Options{}); err != nil || strings.Count(out, "limit_req_status") != 2 { // port 80 and 443
		t.Errorf("%d× limit_req_status %v", strings.Count(out, "limit_req_status"), err)
	}
	s.APIRules, s.OthersMax = nil, 0
	if out, _ = RenderSite(s, Options{}); strings.Contains(out, "$"+apiVar(name)+"_r") || strings.Contains(out, "limit_conn") {
		t.Error("left behind")
	}
	for _, bad := range [][]APIRule{{{Path: "/x"}}, {{Path: "/x", First: true}}, {{Path: "/x", PerMin: 1}, {Path: "/x/", PerMin: 2}}, make([]APIRule, 21)} {
		s.APIRules = bad
		if _, err := RenderSite(s, Options{}); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
