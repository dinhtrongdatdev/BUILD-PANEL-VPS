package nginx

import (
	"strings"
	"testing"
)

func TestRenderBlocked(t *testing.T) {
	t.Cleanup(func() { SetBlocked(nil) })
	SetBlocked([]string{"2001:db8::/64", "203.0.113.5", "203.0.113.5"})
	out := RenderBlocked()
	for _, w := range []string{"\t203.0.113.5 1;\n", "\t2001:db8::/64 1;\n", "\ndeny 203.0.113.5;\n", "\ndeny 2001:db8::/64;\n"} {
		if strings.Count(out, w) != 1 {
			t.Errorf("%q in\n%s", w, out)
		}
	}
	SetBlocked(nil)
	if out := RenderBlocked(); strings.Contains(out, "deny") || !strings.Contains(out, "geo $vpanel_blocked") {
		t.Errorf("nobody blocked:\n%s", out)
	}
	conf, err := RenderSite(Site{Name: "a", Domains: []string{"a.vn"}, Kind: KindStatic, Root: "/www/wwwroot/a", HTTPS: true, ForceHTTPS: true}, Options{})
	if a, b := strings.Count(conf, "server {"), strings.Count(conf, "if ($vpanel_blocked) {\n\t\treturn 403;"); err != nil || a == 0 || a != b {
		t.Errorf("%d servers, %d refuse: %v", a, b, err)
	}
}
