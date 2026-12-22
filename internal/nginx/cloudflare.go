package nginx

import (
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"sync"
)

// cloudflare are the addresses Cloudflare connects from
// (cloudflare.com/ips-v4 and ips-v6, as of 2026-12).
var cloudflare = []string{
	"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18",
	"108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17",
	"162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
	"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32",
	"2a06:98c0::/29", "2c0f:f248::/32",
}

// CloudflareIPsURL is where Cloudflare publishes them.
const CloudflareIPsURL = "https://api.cloudflare.com/client/v4/ips"

// Ranges Cloudflare has added since this version was made. They are only
// ever added to the list above: a wrong answer cannot shut Cloudflare out.
var (
	cfMu    sync.RWMutex
	cfExtra []string
)

// CloudflareRanges are all the ranges known.
func CloudflareRanges() []string {
	cfMu.RLock()
	defer cfMu.RUnlock()
	return slices.Concat(cloudflare, cfExtra)
}

// AddCloudflareRanges remembers ranges that are not in the built-in list.
func AddCloudflareRanges(ranges []string) {
	var extra []string
	for _, r := range ranges {
		if p, err := netip.ParsePrefix(r); err == nil && saneRange(p) && !slices.Contains(cloudflare, p.String()) {
			extra = append(extra, p.String())
		}
	}
	slices.Sort(extra)
	cfMu.Lock()
	cfExtra = slices.Compact(extra)
	cfMu.Unlock()
}

// IsCloudflare reports whether a is one of Cloudflare's addresses.
func IsCloudflare(a netip.Addr) bool {
	a = a.Unmap()
	for _, r := range CloudflareRanges() {
		if p, err := netip.ParsePrefix(r); err == nil && p.Contains(a) {
			return true
		}
	}
	return false
}

// saneRange refuses what cannot be a proxy's range: one that would let in
// a good part of the internet, or private addresses.
func saneRange(p netip.Prefix) bool {
	a := p.Addr()
	if p != p.Masked() || !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	if a.Is4() {
		return p.Bits() >= 12
	}
	return p.Bits() >= 28
}

// ParseCloudflareIPs reads the answer of CloudflareIPsURL.
func ParseCloudflareIPs(b []byte) ([]string, error) {
	var r struct {
		Success bool `json:"success"`
		Result  struct {
			V4 []string `json:"ipv4_cidrs"`
			V6 []string `json:"ipv6_cidrs"`
		} `json:"result"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	all := slices.Concat(r.Result.V4, r.Result.V6)
	if !r.Success || len(all) < 5 || len(all) > 200 {
		return nil, errors.New("not a list of Cloudflare's addresses")
	}
	for _, s := range all {
		if p, err := netip.ParsePrefix(s); err != nil || !saneRange(p) {
			return nil, errors.New("unexpected address range " + s)
		}
	}
	return all, nil
}
