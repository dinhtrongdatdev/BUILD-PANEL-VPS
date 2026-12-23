package nginx

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"
)

// BlockedConf holds the banned addresses that reach the websites through
// Cloudflare: the firewall sees Cloudflare's address, nginx the visitor's.
// $vpanel_blocked is for the panel's website files, which answer before
// anything else is done; "deny" is for files the administrator wrote whole.
const BlockedConf = "/etc/nginx/conf.d/vpanel-blocked.conf"

// MaxBlocked bounds the list: nginx reads "deny" one by one.
const MaxBlocked = 3000

var (
	blockedMu sync.Mutex
	blocked   []string
)

// SetBlocked says who is refused: addresses, or an IPv6 /64.
func SetBlocked(list []string) {
	list = slices.Clone(list)
	slices.Sort(list)
	blockedMu.Lock()
	defer blockedMu.Unlock()
	blocked = slices.Compact(list)
}

// RenderBlocked is BlockedConf.
func RenderBlocked() string {
	blockedMu.Lock()
	defer blockedMu.Unlock()
	var b strings.Builder
	b.WriteString("# Managed by VPanel: banned addresses that come through Cloudflare.\n")
	b.WriteString("geo $vpanel_blocked {\n\tdefault 0;\n")
	for _, a := range blocked {
		b.WriteString("\t" + a + " 1;\n")
	}
	b.WriteString("}\n")
	for _, a := range blocked {
		b.WriteString("deny " + a + ";\n")
	}
	return b.String()
}

// ApplyBlocked writes BlockedConf if it is not as it should be.
func (m *Manager) ApplyBlocked(ctx context.Context) (changed bool, err error) {
	want := RenderBlocked()
	if b, err := os.ReadFile(BlockedConf); err == nil && string(b) == want {
		return false, nil
	}
	return true, m.Apply(ctx, map[string]string{BlockedConf: want})
}
