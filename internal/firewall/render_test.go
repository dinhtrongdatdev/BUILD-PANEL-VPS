package firewall

import (
	"strings"
	"testing"
)

func TestRenderDefault(t *testing.T) {
	out, err := Render(Default([]int{22}, 34567))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"table inet vpanel\ndelete table inet vpanel\n",
		"policy drop;",
		`iif "lo" accept`,
		"ct state established,related accept",
		"tcp dport { 80, 443 } accept",
		"tcp dport { 22 } accept",
		"tcp dport 34567 accept",
		"nd-neighbor-solicit",
		"add @ssh_meter4 { ip saddr limit rate over 12/minute",
		"table inet vpanel_ban {",
		"flush chain inet vpanel_ban input",
		"ip saddr @ban4 counter drop",
		// Bans decided from web-tier data only ever cover the panel port.
		"set pban4 {",
		"tcp dport 34567 ip saddr @pban4 counter drop",
		"tcp dport 34567 ip6 saddr @pban6 counter drop",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// The ban table must never be deleted, or bans would be lost on reload.
	if strings.Contains(out, "delete table inet vpanel_ban") {
		t.Error("ban table is deleted on reload")
	}
}

func TestRenderRefusesLockout(t *testing.T) {
	if _, err := Render(Config{WebPorts: []int{80}, PanelPort: 34567}); err == nil {
		t.Fatal("config without an SSH port was accepted")
	}
	if _, err := Render(Config{SSHPorts: []int{22}, PanelPort: 0}); err == nil {
		t.Fatal("config without a panel port was accepted")
	}
	if _, err := Render(Config{SSHPorts: []int{70000}, PanelPort: 34567}); err == nil {
		t.Fatal("out-of-range SSH port was accepted")
	}
}

func TestRenderPanelAllowAndExtra(t *testing.T) {
	c := Default([]int{2222, 22, 22}, 40000)
	c.SSHRateLimit = false
	c.PanelAllow = []string{"203.0.113.7", "198.51.100.9/24", "2001:db8::1/48"}
	c.Extra = []Rule{
		{Proto: "udp", Port: 51820, Comment: "wg; drop table"},
		{Proto: "tcp", Port: 8000, PortEnd: 8010, Source: "10.1.2.3/8"},
		{Proto: "tcp", Port: 5432, Source: "2001:db8::5"},
	}
	out, err := Render(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"tcp dport { 22, 2222 } accept",
		"elements = { 203.0.113.7/32, 198.51.100.0/24 }",
		"elements = { 2001:db8::/48 }",
		"ip saddr @panel4 tcp dport 40000 accept",
		"ip6 saddr @panel6 tcp dport 40000 accept",
		"udp dport 51820 accept",
		"ip saddr 10.0.0.0/8 tcp dport 8000-8010 accept",
		"ip6 saddr 2001:db8::5/128 tcp dport 5432 accept",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\t\ttcp dport 40000 accept") {
		t.Error("panel port is open to everyone despite an allow list")
	}
	if strings.Contains(out, "ssh_meter") {
		t.Error("rate limit rendered although disabled")
	}
	if strings.Contains(out, "drop table") || strings.Contains(out, "wg") {
		t.Error("comment text leaked into the ruleset")
	}
}

func TestRenderRejectsInjection(t *testing.T) {
	bad := []Config{
		{SSHPorts: []int{22}, PanelPort: 40000, PanelAllow: []string{"1.2.3.4; flush ruleset"}},
		{SSHPorts: []int{22}, PanelPort: 40000, Extra: []Rule{{Proto: "tcp; flush ruleset", Port: 80}}},
		{SSHPorts: []int{22}, PanelPort: 40000, Extra: []Rule{{Proto: "tcp", Port: 80, Source: "0.0.0.0/0 accept\n"}}},
		{SSHPorts: []int{22}, PanelPort: 40000, Extra: []Rule{{Proto: "tcp", Port: 90, PortEnd: 80}}},
	}
	for i, c := range bad {
		if out, err := Render(c); err == nil {
			t.Errorf("case %d accepted:\n%s", i, out)
		}
	}
}

func TestRenderDeny(t *testing.T) {
	c := Default([]int{22}, 23456)
	c.Deny = []string{"198.51.100.0/24", "2001:db8::/32", "198.51.100.0/24"}
	n, err := c.Normalize()
	if err != nil || len(n.Deny) != 2 {
		t.Fatalf("normalize: %v %v", n.Deny, err)
	}
	out, err := Render(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"set deny4", "198.51.100.0/24", "2001:db8::/32", "ip saddr @deny4 drop", "ip6 saddr @deny6 drop"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Index(out, "@deny4 drop") > strings.Index(out, "ct state established") {
		t.Error("deny must come before established connections are accepted")
	}
	c.Deny = []string{"0.0.0.0/0"}
	if _, err := c.Normalize(); err == nil {
		t.Error("denying everyone was accepted")
	}
}
