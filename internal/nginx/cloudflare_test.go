package nginx

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func TestCloudflareRanges(t *testing.T) {
	t.Cleanup(func() { AddCloudflareRanges(nil) })
	for a, want := range map[string]bool{"104.16.1.1": true, "::ffff:104.16.1.1": true, "2606:4700::1": true, "203.0.113.9": false, "127.0.0.1": false} {
		if IsCloudflare(netip.MustParseAddr(a)) != want {
			t.Errorf("%s: want %v", a, want)
		}
	}
	n := len(CloudflareRanges())
	// Known ones, nonsense and what is far too wide are not added.
	AddCloudflareRanges([]string{"104.16.0.0/13", "0.0.0.0/0", "8.0.0.0/8", "10.0.0.0/16", "x", "::/0", "198.51.100.7/24", "198.51.100.0/24"})
	if got := CloudflareRanges(); len(got) != n+1 || !slices.Contains(got, "198.51.100.0/24") {
		t.Errorf("%v", got)
	}
	if !strings.Contains(RenderTraffic(), "\t198.51.100.0/24 1;\n") || !strings.Contains(RenderTraffic(), "set_real_ip_from 198.51.100.0/24;") {
		t.Error("the new range is not rendered")
	}
}

func TestParseCloudflareIPs(t *testing.T) {
	good := `{"success":true,"result":{"ipv4_cidrs":["173.245.48.0/20","103.21.244.0/22","104.16.0.0/13","162.158.0.0/15"],"ipv6_cidrs":["2400:cb00::/32","2a06:98c0::/29"]}}`
	if got, err := ParseCloudflareIPs([]byte(good)); err != nil || len(got) != 6 {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{"", "<html>", `{"success":true,"result":{}}`, strings.Replace(good, "true", "false", 1), strings.Replace(good, "104.16.0.0/13", "0.0.0.0/0", 1)} {
		if _, err := ParseCloudflareIPs([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestRenderCloudflareOnly(t *testing.T) {
	s := Site{Name: "shop", Domains: []string{"shop.vn"}, Kind: KindProxy, Upstream: "http://127.0.0.1:3000", HTTPS: true, ForceHTTPS: true,
		Custom: []CustomDomain{{Name: "khach.vn", HasCert: true}}}
	out, err := RenderSite(s, Options{})
	if err != nil || strings.Contains(out, "vpanel_direct") {
		t.Fatalf("off by default: %v", err)
	}
	s.CloudflareOnly = true
	if out, err = RenderSite(s, Options{}); err != nil {
		t.Fatal(err)
	}
	// Every server block, the redirect to HTTPS and a customer's domain too.
	if a, b := strings.Count(out, "server {"), strings.Count(out, "if ($vpanel_direct) {\n\t\treturn 444;"); a != 3 || b != a {
		t.Errorf("%d of %d server blocks\n%s", b, a, out)
	}
	conf := RenderTraffic()
	acme, all := strings.Index(conf, `"~^0:/\.well-known/acme-challenge/" 0;`), strings.Index(conf, `"~^0:" 1;`)
	if acme < 0 || all < acme {
		t.Error("Let's Encrypt has to get in: its rule goes first")
	}
}
