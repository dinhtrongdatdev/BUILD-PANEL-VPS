// Package firewall generates and applies the panel's nftables ruleset.
package firewall

import (
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"

	"vpanel/internal/validate"
)

// Rule is an extra inbound allow rule added by the administrator.
type Rule struct {
	Proto   string `json:"proto"`              // "tcp" or "udp"
	Port    int    `json:"port"`               // first port
	PortEnd int    `json:"port_end,omitempty"` // last port of a range, 0 for a single port
	Source  string `json:"source,omitempty"`   // address or CIDR, empty for anyone
	Comment string `json:"comment,omitempty"`  // shown in the UI only, never rendered
}

// Config is the whole inbound policy. Everything not listed is dropped.
type Config struct {
	SSHPorts     []int    `json:"ssh_ports"`
	WebPorts     []int    `json:"web_ports"`
	PanelPort    int      `json:"panel_port"`
	PanelAllow   []string `json:"panel_allow"` // addresses/CIDRs allowed to reach the panel; empty = anyone
	Deny         []string `json:"deny"`        // addresses/CIDRs dropped on every port
	Extra        []Rule   `json:"extra"`
	SSHRateLimit bool     `json:"ssh_rate_limit"`
}

// Default is the policy applied at install time.
func Default(sshPorts []int, panelPort int) Config {
	return Config{
		SSHPorts:     sshPorts,
		WebPorts:     []int{80, 443},
		PanelPort:    panelPort,
		SSHRateLimit: true,
	}
}

func uniqSorted(in []int) []int {
	seen := map[int]bool{}
	out := []int{}
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Ints(out)
	return out
}

// Normalize validates c and returns a canonical copy. A config without an
// SSH port is refused: applying it would lock the administrator out.
func (c Config) Normalize() (Config, error) {
	out := c
	out.SSHPorts = uniqSorted(c.SSHPorts)
	out.WebPorts = uniqSorted(c.WebPorts)
	if len(out.SSHPorts) == 0 {
		return out, errors.New("firewall: phải có ít nhất một port SSH")
	}
	for _, p := range append(append([]int{}, out.SSHPorts...), out.WebPorts...) {
		if err := validate.Port(p); err != nil {
			return out, err
		}
	}
	if err := validate.Port(c.PanelPort); err != nil {
		return out, errors.New("firewall: port panel không hợp lệ")
	}
	out.PanelAllow = nil
	for _, s := range c.PanelAllow {
		p, err := validate.Prefix(s)
		if err != nil {
			return out, err
		}
		out.PanelAllow = append(out.PanelAllow, p.String())
	}
	out.Deny = nil
	seenDeny := map[string]bool{}
	for _, s := range c.Deny {
		p, err := validate.Prefix(s)
		if err != nil {
			return out, err
		}
		if p.Bits() == 0 {
			return out, errors.New("firewall: không thể chặn toàn bộ Internet (/0)")
		}
		if !seenDeny[p.String()] {
			seenDeny[p.String()] = true
			out.Deny = append(out.Deny, p.String())
		}
	}
	out.Extra = nil
	for _, r := range c.Extra {
		if r.Proto != "tcp" && r.Proto != "udp" {
			return out, errors.New("firewall: giao thức phải là tcp hoặc udp")
		}
		if err := validate.Port(r.Port); err != nil {
			return out, err
		}
		if r.PortEnd != 0 {
			if err := validate.Port(r.PortEnd); err != nil || r.PortEnd <= r.Port {
				return out, errors.New("firewall: dải port không hợp lệ")
			}
		}
		if r.Source != "" {
			p, err := validate.Prefix(r.Source)
			if err != nil {
				return out, err
			}
			r.Source = p.String()
		}
		r.Comment = validate.Clip(r.Comment, 80)
		out.Extra = append(out.Extra, r)
	}
	return out, nil
}

func joinInts(v []int) string {
	s := make([]string, len(v))
	for i, n := range v {
		s[i] = fmt.Sprint(n)
	}
	return strings.Join(s, ", ")
}

// splitFamilies sorts prefixes into IPv4 and IPv6.
func splitFamilies(prefixes []string) (v4, v6 []string) {
	for _, s := range prefixes {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			continue
		}
		if p.Addr().Is4() {
			v4 = append(v4, p.String())
		} else {
			v6 = append(v6, p.String())
		}
	}
	return
}

// Table names. The ban table is separate so that reloading the policy does
// not forget who is banned.
const (
	Table    = "vpanel"
	BanTable = "vpanel_ban"
)

// Render produces the nftables script for c. Only integers and addresses
// that went through Normalize are interpolated; no free text reaches the
// output.
func Render(c Config) (string, error) {
	c, err := c.Normalize()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }

	w("#!/usr/sbin/nft -f")
	w("# Managed by VPanel. Do not edit by hand: the panel rewrites this file.")
	w("")
	// Declaring then deleting makes the replacement atomic whether or not
	// the table already exists.
	w("table inet %s", Table)
	w("delete table inet %s", Table)
	w("")
	w("table inet %s {", Table)
	if c.SSHRateLimit {
		w("\tset ssh_meter4 {")
		w("\t\ttype ipv4_addr")
		w("\t\tsize 65535") // mandatory for sets filled from the packet path
		w("\t\tflags dynamic,timeout")
		w("\t\ttimeout 1m")
		w("\t}")
		w("\tset ssh_meter6 {")
		w("\t\ttype ipv6_addr")
		w("\t\tsize 65535")
		w("\t\tflags dynamic,timeout")
		w("\t\ttimeout 1m")
		w("\t}")
	}
	p4, p6 := splitFamilies(c.PanelAllow)
	if len(c.PanelAllow) > 0 {
		w("\tset panel4 {")
		w("\t\ttype ipv4_addr")
		w("\t\tflags interval")
		if len(p4) > 0 {
			w("\t\telements = { %s }", strings.Join(p4, ", "))
		}
		w("\t}")
		w("\tset panel6 {")
		w("\t\ttype ipv6_addr")
		w("\t\tflags interval")
		if len(p6) > 0 {
			w("\t\telements = { %s }", strings.Join(p6, ", "))
		}
		w("\t}")
	}
	d4, d6 := splitFamilies(c.Deny)
	if len(c.Deny) > 0 {
		w("\tset deny4 {")
		w("\t\ttype ipv4_addr")
		w("\t\tflags interval")
		if len(d4) > 0 {
			w("\t\telements = { %s }", strings.Join(d4, ", "))
		}
		w("\t}")
		w("\tset deny6 {")
		w("\t\ttype ipv6_addr")
		w("\t\tflags interval")
		if len(d6) > 0 {
			w("\t\telements = { %s }", strings.Join(d6, ", "))
		}
		w("\t}")
	}
	w("")
	w("\tchain input {")
	w("\t\ttype filter hook input priority filter; policy drop;")
	w("")
	w("\t\tiif \"lo\" accept")
	if len(c.Deny) > 0 {
		// Before the established rule: a denied address loses its open
		// connections too.
		w("\t\tip saddr @deny4 drop")
		w("\t\tip6 saddr @deny6 drop")
	}
	w("\t\tct state established,related accept")
	w("\t\tct state invalid drop")
	w("")
	w("\t\ticmp type { destination-unreachable, time-exceeded, parameter-problem } accept")
	w("\t\ticmp type echo-request limit rate 10/second burst 20 packets accept")
	// IPv6 does not work without neighbour discovery and path MTU discovery.
	w("\t\ticmpv6 type { destination-unreachable, packet-too-big, time-exceeded, parameter-problem, nd-router-solicit, nd-router-advert, nd-neighbor-solicit, nd-neighbor-advert, mld-listener-query, mld-listener-report, mld-listener-done, mld2-listener-report } accept")
	w("\t\ticmpv6 type echo-request limit rate 10/second burst 20 packets accept")
	w("\t\tip6 saddr fe80::/10 udp sport 547 udp dport 546 accept")
	w("")
	if len(c.WebPorts) > 0 {
		w("\t\ttcp dport { %s } accept", joinInts(c.WebPorts))
	}
	ssh := joinInts(c.SSHPorts)
	if c.SSHRateLimit {
		w("\t\ttcp dport { %s } ct state new add @ssh_meter4 { ip saddr limit rate over 12/minute burst 12 packets } drop", ssh)
		w("\t\ttcp dport { %s } ct state new add @ssh_meter6 { ip6 saddr limit rate over 12/minute burst 12 packets } drop", ssh)
	}
	w("\t\ttcp dport { %s } accept", ssh)
	if len(c.PanelAllow) > 0 {
		w("\t\tip saddr @panel4 tcp dport %d accept", c.PanelPort)
		w("\t\tip6 saddr @panel6 tcp dport %d accept", c.PanelPort)
	} else {
		w("\t\ttcp dport %d accept", c.PanelPort)
	}
	for _, r := range c.Extra {
		port := fmt.Sprint(r.Port)
		if r.PortEnd != 0 {
			port = fmt.Sprintf("%d-%d", r.Port, r.PortEnd)
		}
		src := ""
		if r.Source != "" {
			p := netip.MustParsePrefix(r.Source)
			if p.Addr().Is4() {
				src = "ip saddr " + p.String() + " "
			} else {
				src = "ip6 saddr " + p.String() + " "
			}
		}
		w("\t\t%s%s dport %s accept", src, r.Proto, port)
	}
	w("\t}")
	w("}")
	w("")
	// The ban table is only ever added to, never deleted, so its sets keep
	// their elements across policy reloads. Its chain runs before the policy
	// chain and drops banned sources outright, including established flows.
	w("table inet %s {", BanTable)
	w("\tset ban4 {")
	w("\t\ttype ipv4_addr")
	w("\t\tsize 65535")
	w("\t\tflags timeout")
	w("\t}")
	w("\tset ban6 {")
	w("\t\ttype ipv6_addr")
	w("\t\tsize 65535")
	w("\t\tflags timeout")
	w("\t}")
	// pban*: banned from the panel port only (see ScopePanel).
	w("\tset pban4 {")
	w("\t\ttype ipv4_addr")
	w("\t\tsize 65535")
	w("\t\tflags timeout")
	w("\t}")
	w("\tset pban6 {")
	w("\t\ttype ipv6_addr")
	w("\t\tsize 65535")
	w("\t\tflags timeout")
	w("\t}")
	w("\tchain input {")
	w("\t\ttype filter hook input priority -10; policy accept;")
	w("\t}")
	w("}")
	w("flush chain inet %s input", BanTable)
	w("add rule inet %s input iif \"lo\" accept", BanTable)
	w("add rule inet %s input ip saddr @ban4 counter drop", BanTable)
	w("add rule inet %s input ip6 saddr @ban6 counter drop", BanTable)
	w("add rule inet %s input tcp dport %d ip saddr @pban4 counter drop", BanTable, c.PanelPort)
	w("add rule inet %s input tcp dport %d ip6 saddr @pban6 counter drop", BanTable, c.PanelPort)
	return b.String(), nil
}

// RenderRemoval produces a script that removes the policy table (leaving the
// machine without inbound filtering). Used as the rollback target of the
// very first apply and by the rescue CLI.
func RenderRemoval() string {
	return fmt.Sprintf("#!/usr/sbin/nft -f\n# VPanel firewall disabled.\ntable inet %s\ndelete table inet %s\n", Table, Table)
}
