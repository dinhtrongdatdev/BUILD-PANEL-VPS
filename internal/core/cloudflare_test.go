package core

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"vpanel/internal/rpc"
)

func TestSitesCloudflare(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	dns := map[string]string{
		"a.example.com":            "104.16.1.1 2606:4700::1",
		"b.example.com":            "203.0.113.5",
		"c.example.com":            "104.16.1.1 203.0.113.5", // an AAAA or second A record left behind
		"vpanel-check.example.org": "172.64.1.1",
	}
	old := lookupIP
	t.Cleanup(func() { lookupIP = old })
	lookupIP = func(_ context.Context, d string) ([]netip.Addr, error) {
		var out []netip.Addr
		for _, a := range strings.Fields(dns[d]) {
			out = append(out, netip.MustParseAddr(a))
		}
		if out == nil {
			return nil, errors.New("no such host")
		}
		return out, nil
	}
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}
	name := map[string]string{}
	for _, d := range []string{"a.example.com", "b.example.com", "c.example.com", "d.example.com", "*.example.org"} {
		s, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{d}, Kind: "static"})
		if err != nil {
			t.Fatal(err)
		}
		name[d] = s.Name
	}
	var all []string
	for _, n := range name {
		all = append(all, n)
	}
	resp, err := c.sitesCloudflare(ctx, call, &rpc.SiteCloudflareReq{Names: all, On: true})
	if err != nil || resp.Done != 2 {
		t.Fatalf("%+v %v", resp, err)
	}
	bad := map[string][]string{}
	for _, p := range resp.Problems {
		bad[p.Domain] = p.Addresses
	}
	if !reflect.DeepEqual(bad, map[string][]string{"b.example.com": {"203.0.113.5"}, "c.example.com": {"104.16.1.1", "203.0.113.5"}, "d.example.com": {}}) {
		t.Errorf("problems: %v", bad)
	}
	for d, want := range map[string]bool{"a.example.com": true, "*.example.org": true, "b.example.com": false} {
		got, _ := c.sitesGet(ctx, call, &rpc.SiteNameReq{Name: name[d]})
		conf, err := c.renderSite(ctx, mustSite(t, c, name[d]))
		if err != nil || got.CloudflareOnly != want || strings.Contains(conf, "$vpanel_direct") != want {
			t.Errorf("%s: on=%v err=%v", d, got.CloudflareOnly, err)
		}
	}

	// The domain leaves Cloudflare later: the health page has to say so.
	// A failing resolver alone is not a reason.
	delete(dns, "vpanel-check.example.org")
	dns["a.example.com"] = "203.0.113.5"
	if !c.checkCloudflare(ctx) {
		t.Fatal("two websites depend on Cloudflare")
	}
	sites, _ := c.allSites(ctx)
	if w := c.cloudflareWatch(sites); len(w) != 1 || !reflect.DeepEqual(w[0].Direct, []string{"a.example.com"}) {
		t.Errorf("%+v", w)
	}
	// Off needs no DNS, and ends the warning.
	if resp, err = c.sitesCloudflare(ctx, call, &rpc.SiteCloudflareReq{Names: []string{name["a.example.com"]}}); err != nil || resp.Done != 1 {
		t.Fatalf("%+v %v", resp, err)
	}
	if w := c.cloudflareWatch(sites); len(w) != 0 || c.siteCloudflare(ctx, name["a.example.com"]) {
		t.Errorf("still on: %+v", w)
	}
	if _, err := c.sitesCloudflare(ctx, call, &rpc.SiteCloudflareReq{Names: []string{"nope"}, On: true}); err == nil {
		t.Error("accepted an unknown website")
	}
	// A deleted website takes the switch with it.
	if _, err := c.sitesDelete(ctx, call, &rpc.SiteDeleteReq{Name: name["*.example.org"]}); err != nil {
		t.Fatal(err)
	}
	if c.siteCloudflare(ctx, name["*.example.org"]) {
		t.Error("switch left behind")
	}
}

// A domain behind Cloudflare resolves to Cloudflare, not to this VPS: the log
// of a certificate does not warn about it.
func TestDomainNote(t *testing.T) {
	old := lookupIP
	t.Cleanup(func() { lookupIP = old })
	lookupIP = func(_ context.Context, d string) ([]netip.Addr, error) {
		switch d {
		case "here.vn":
			return []netip.Addr{netip.MustParseAddr("2001:db8::9"), netip.MustParseAddr("203.0.113.1")}, nil
		case "proxied.vn":
			return []netip.Addr{netip.MustParseAddr("104.16.1.1"), netip.MustParseAddr("2606:4700::1")}, nil
		case "mixed.vn":
			return []netip.Addr{netip.MustParseAddr("104.16.1.1"), netip.MustParseAddr("198.51.100.7")}, nil
		}
		return nil, errors.New("no such host")
	}
	for d, want := range map[string]string{
		"here.vn": "", "proxied.vn": "proxied.vn đi qua Cloudflare", "mixed.vn": "Cảnh báo: mixed.vn trỏ về 104.16.1.1, 198.51.100.7",
		"none.vn": "Cảnh báo: none.vn: Tên miền chưa có",
	} {
		if got := domainNote(context.Background(), d, []string{"203.0.113.1"}); !strings.HasPrefix(got, want) || (want == "") != (got == "") {
			t.Errorf("%s: %q", d, got)
		}
	}
}
