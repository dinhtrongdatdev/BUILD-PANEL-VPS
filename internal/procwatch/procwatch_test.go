package procwatch

import (
	"path/filepath"
	"testing"
)

func TestParseLine(t *testing.T) {
	// 127.0.0.1:8080 listening; 10.0.0.5:51234 -> 93.184.216.34:443 established.
	c, ino, ok := parseLine("   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 12345 1 0000000000000000 100 0 0 10 0")
	if !ok || ino != 12345 || !c.Listen || c.Local.String() != "127.0.0.1:8080" {
		t.Fatalf("%+v %d %v", c, ino, ok)
	}
	c, ino, ok = parseLine("   1: 0500000A:C822 22D8B85D:01BB 01 00000000:00000000 00:00000000 00000000  1000        0 999 1 0000000000000000 20 4 30 10 -1")
	if !ok || ino != 999 || c.Listen || c.Remote.String() != "93.184.216.34:443" || c.Local.String() != "10.0.0.5:51234" {
		t.Fatalf("%+v %d %v", c, ino, ok)
	}
	// TIME_WAIT is ignored.
	if _, _, ok := parseLine("   2: 0100007F:1F90 0100007F:C350 06 00000000:00000000 03:00000000 00000000     0        0 0 3 0000000000000000"); ok {
		t.Fatal("TIME_WAIT counted")
	}
	// IPv6 loopback ::1 port 6379 listening.
	c, _, ok = parseLine("   0: 00000000000000000000000001000000:18EB 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000   111        0 4242 1 0000000000000000 100 0 0 10 0")
	if !ok || c.Local.String() != "[::1]:6379" {
		t.Fatalf("%+v %v", c, ok)
	}
}

func TestSliceFrom(t *testing.T) {
	cases := map[string]string{
		"0::/system.slice/vpanel-core.service\n":                                "/sys/fs/cgroup/system.slice",
		"0::/system.slice/docker-ab12.scope/system.slice/vpanel-core.service\n": "/sys/fs/cgroup/system.slice/docker-ab12.scope/system.slice",
		"12:cpu:/x\n0::/lxc.payload.vps1/system.slice/vpanel-core.service\n":    "/sys/fs/cgroup/lxc.payload.vps1/system.slice",
		"0::/user.slice/user-0.slice/session-3.scope\n":                         "/sys/fs/cgroup/system.slice",
		"": "/sys/fs/cgroup/system.slice",
	}
	for in, want := range cases {
		if got := filepath.ToSlash(sliceFrom(in)); got != want {
			t.Errorf("sliceFrom(%q) = %q, want %q", in, got, want)
		}
	}
}
