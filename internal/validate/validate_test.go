package validate

import "testing"

func TestDomain(t *testing.T) {
	good := []string{"example.com", "a.b.example.vn", "xn--80ak6aa92e.com", "my-site.io"}
	bad := []string{"", "localhost", "Example.com", "*.example.com", "example.com.", "-a.com",
		"a-.com", "a..com", "a.com;rm -rf /", "a.com\n", "a b.com", "1.2.3.4", "a.123",
		"exa_mple.com", "a.com/x", "$(id).com", "a.com`id`"}
	for _, s := range good {
		if err := Domain(s); err != nil {
			t.Errorf("Domain(%q) rejected: %v", s, err)
		}
	}
	for _, s := range bad {
		if err := Domain(s); err == nil {
			t.Errorf("Domain(%q) accepted", s)
		}
	}
}

func TestNameAndUsername(t *testing.T) {
	for _, s := range []string{"api", "my-app", "shop2"} {
		if Name(s) != nil {
			t.Errorf("Name(%q) rejected", s)
		}
	}
	for _, s := range []string{"", "a", "ab", "-app", "app-", "My-App", "a--b", "app.service", "app/../x", "app name", "1app"} {
		if Name(s) == nil {
			t.Errorf("Name(%q) accepted", s)
		}
	}
	for _, s := range []string{"www", "_apt", "app-api"} {
		if Username(s) != nil {
			t.Errorf("Username(%q) rejected", s)
		}
	}
	for _, s := range []string{"", "Root", "0day", "a b", "a;b", "root\n"} {
		if Username(s) == nil {
			t.Errorf("Username(%q) accepted", s)
		}
	}
}

func TestAbsPath(t *testing.T) {
	for _, s := range []string{"/", "/srv/apps/x", "/srv/apps/x/"} {
		if _, err := AbsPath(s); err != nil {
			t.Errorf("AbsPath(%q) rejected: %v", s, err)
		}
	}
	for _, s := range []string{"", "srv", "/srv/../etc", "/srv//x", "/srv/./x", "/a\x00b", "/a\nb"} {
		if _, err := AbsPath(s); err == nil {
			t.Errorf("AbsPath(%q) accepted", s)
		}
	}
}

func TestIPAndPrefix(t *testing.T) {
	if a, err := IP("fe80::1%eth0"); err != nil || a.String() != "fe80::1" {
		t.Errorf("zone should be dropped: %v %v", a, err)
	}
	if a, err := IP("::ffff:1.2.3.4"); err != nil || a.String() != "1.2.3.4" {
		t.Errorf("unmap: %v %v", a, err)
	}
	if p, err := Prefix("10.1.2.3/8"); err != nil || p.String() != "10.0.0.0/8" {
		t.Errorf("mask: %v %v", p, err)
	}
	if p, err := Prefix("1.2.3.4"); err != nil || p.String() != "1.2.3.4/32" {
		t.Errorf("single: %v %v", p, err)
	}
	for _, s := range []string{"", "1.2.3", "1.2.3.4/33", "1.2.3.4; drop", "a/b"} {
		if _, err := Prefix(s); err == nil {
			t.Errorf("Prefix(%q) accepted", s)
		}
	}
}

func TestEntranceAndPorts(t *testing.T) {
	if Entrance("Ab12Cd34") != nil || Entrance("short") == nil || Entrance("has/slash1") == nil {
		t.Error("entrance")
	}
	if Port(0) == nil || Port(65536) == nil || Port(443) != nil {
		t.Error("port")
	}
	if UnprivilegedPort(80) == nil || UnprivilegedPort(8080) != nil {
		t.Error("unprivileged port")
	}
}

func TestAddrKey(t *testing.T) {
	cases := map[string]string{
		"203.0.113.9":          "203.0.113.9",
		"::ffff:203.0.113.9":   "203.0.113.9",
		"127.0.0.1":            LoopbackKey,
		"127.44.0.9":           LoopbackKey,
		"::1":                  LoopbackKey,
		"2001:db8:1:2:aaaa::1": "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff::9": "2001:db8:1:2::/64",
		"2001:db8:1:3::1":      "2001:db8:1:3::/64",
		"fe80::1%eth0":         "fe80::/64",
		"not-an-address":       "not-an-address",
	}
	for in, want := range cases {
		if got := KeyOf(in); got != want {
			t.Errorf("KeyOf(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"203.0.113.9":          "203.0.113.9",
		"2001:db8:1:2::/64":    "2001:db8:1:2::/64",
		"2001:db8:1:2:abcd::5": "2001:db8:1:2::/64",
		LoopbackKey:            LoopbackKey,
	} {
		if got, err := ParseKey(in); err != nil || got != want {
			t.Errorf("ParseKey(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "10.0.0.0/8", "2001:db8::/32", "1.2.3.4; drop", "x/64"} {
		if got, err := ParseKey(bad); err == nil {
			t.Errorf("ParseKey(%q) accepted as %q", bad, got)
		}
	}
}
