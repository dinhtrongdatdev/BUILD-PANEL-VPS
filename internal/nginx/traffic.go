package nginx

import (
	"context"
	"fmt"
	"os"
	"strings"
)

// TrafficConf defines the panel's access log format and, for websites
// behind Cloudflare, where the visitor's real address is.
const TrafficConf = "/etc/nginx/conf.d/vpanel-traffic.conf"

// siteRevision goes up when RenderSite changes in a way that websites made
// by an earlier version must get too: TrafficConf then differs from the one
// on disk, and the core writes every website again when it starts.
// 2: proxied websites refuse hidden paths.
const siteRevision = 2

// LogFormat is the access log format of the panel's websites.
const LogFormat = "vpanel"

// cloudflare are the addresses Cloudflare connects from
// (cloudflare.com/ips-v4 and ips-v6, as of 2026-12).
var cloudflare = []string{
	"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18",
	"108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17",
	"162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
	"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32",
	"2a06:98c0::/29", "2c0f:f248::/32",
}

// RenderTraffic is TrafficConf. The log format is nginx's "combined" with
// the response time and the address that connected added at the end, so
// tools that read combined logs still read it. A request that comes from
// one of Cloudflare's addresses is logged (and limited, and allowed or
// denied) under the visitor's address that Cloudflare passes on; nobody else
// can make nginx take that header.
func RenderTraffic() string {
	var b strings.Builder
	b.WriteString("# Managed by VPanel: access log format and visitors' real addresses behind Cloudflare.\n")
	fmt.Fprintf(&b, "# Website files: revision %d.\n", siteRevision)
	b.WriteString("log_format " + LogFormat + " '$remote_addr - $remote_user [$time_local] \"$request\" $status $body_bytes_sent ")
	b.WriteString("\"$http_referer\" \"$http_user_agent\" $request_time $realip_remote_addr';\n")
	for _, n := range cloudflare {
		b.WriteString("set_real_ip_from " + n + ";\n")
	}
	b.WriteString("real_ip_header CF-Connecting-IP;\n")
	return b.String()
}

// TrafficCurrent reports whether TrafficConf is as this version writes it.
func TrafficCurrent() bool {
	b, err := os.ReadFile(TrafficConf)
	return err == nil && string(b) == RenderTraffic()
}

// EnsureTraffic writes TrafficConf together with files (the websites, which
// use its log format) in one checked change.
func (m *Manager) EnsureTraffic(ctx context.Context, files map[string]string) error {
	all := map[string]string{TrafficConf: RenderTraffic()}
	for k, v := range files {
		all[k] = v
	}
	return m.Apply(ctx, all)
}
