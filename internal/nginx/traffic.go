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
// 2: proxied websites refuse hidden paths. 3: connections to applications
// are kept. 4: the notice of a paused website. 5: banned addresses behind
// Cloudflare are refused.
const siteRevision = 5

// LogFormat is the access log format of the panel's websites.
const LogFormat = "vpanel"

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
	for _, n := range CloudflareRanges() {
		b.WriteString("set_real_ip_from " + n + ";\n")
	}
	b.WriteString("real_ip_header CF-Connecting-IP;\n")
	b.WriteString("# 1 for a visitor who came straight to this server, for websites that take Cloudflare's only.\n")
	b.WriteString("# This server itself and Let's Encrypt's checks always get in.\n")
	b.WriteString("geo $realip_remote_addr $vpanel_from_cloudflare {\n\tdefault 0;\n\t127.0.0.0/8 1;\n\t::1/128 1;\n")
	for _, n := range CloudflareRanges() {
		b.WriteString("\t" + n + " 1;\n")
	}
	b.WriteString("}\n")
	b.WriteString("map \"$vpanel_from_cloudflare:$uri\" $vpanel_direct {\n\tdefault 0;\n")
	b.WriteString("\t\"~^0:/\\.well-known/acme-challenge/\" 0;\n\t\"~^0:\" 1;\n}\n")
	return b.String()
}

// TrafficCurrent reports whether TrafficConf is as this version writes it.
func TrafficCurrent() bool {
	b, err := os.ReadFile(TrafficConf)
	if err != nil || string(b) != RenderTraffic() {
		return false
	}
	_, err = os.Stat(BlockedConf)
	return err == nil
}

// EnsureTraffic writes TrafficConf together with files (the websites, which
// use its log format) in one checked change.
func (m *Manager) EnsureTraffic(ctx context.Context, files map[string]string) error {
	all := map[string]string{TrafficConf: RenderTraffic(), BlockedConf: RenderBlocked()}
	for k, v := range files {
		all[k] = v
	}
	return m.Apply(ctx, all)
}
