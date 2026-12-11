package setup

import (
	"reflect"
	"strings"
	"testing"

	"vpanel/internal/tuner"
)

func TestPortsFromSSHDConfig(t *testing.T) {
	cfg := "# Port 2200\nInclude /etc/ssh/sshd_config.d/*.conf\nPort 22\n  port 2222 # second\nPermitRootLogin no\nGatewayPorts no\nPort 99999\n"
	if got := portsFromSSHDConfig(cfg); !reflect.DeepEqual(got, []int{22, 2222}) {
		t.Fatalf("%v", got)
	}
	if got := portsFromSSHDConfig("#Port 22\n"); got != nil {
		t.Fatalf("commented directive matched: %v", got)
	}
}

func TestPortsFromSocketUnit(t *testing.T) {
	if got := portsFromSocketUnit("Listen=[::]:2022 (Stream)\nListen=0.0.0.0:22 (Stream)\n"); !reflect.DeepEqual(got, []int{2022, 22}) {
		t.Fatalf("%v", got)
	}
}

func TestPortsFromSS(t *testing.T) {
	out := `LISTEN 0      128          0.0.0.0:22        0.0.0.0:*     users:(("sshd",pid=812,fd=3))
LISTEN 0      511          0.0.0.0:80        0.0.0.0:*     users:(("nginx",pid=900,fd=6))
LISTEN 0      128             [::]:2222         [::]:*     users:(("sshd",pid=812,fd=4))
ESTAB  0      0          10.0.0.5:22      203.0.113.9:51234 users:(("sshd",pid=1400,fd=4),("sshd",pid=1380,fd=4))
ESTAB  0      0          10.0.0.5:7022    203.0.113.9:40000 users:(("sshd-session",pid=1500,fd=4))
ESTAB  0      0          10.0.0.5:3306    10.0.0.9:51000 users:(("mariadbd",pid=700,fd=30))
`
	if got := uniqPorts(portsFromSS(out)); !reflect.DeepEqual(got, []int{22, 2222, 7022}) {
		t.Fatalf("%v", got)
	}
}

func TestPortFromSSHConnection(t *testing.T) {
	if p := portFromSSHConnection("203.0.113.9 51234 10.0.0.5 2222"); p != 2222 {
		t.Fatalf("%d", p)
	}
	for _, bad := range []string{"", "a b c", "1 2 3 x", "1 2 3 70000"} {
		if p := portFromSSHConnection(bad); p != 0 {
			t.Errorf("%q -> %d", bad, p)
		}
	}
}

func TestTemplatesRender(t *testing.T) {
	plan := tuner.Compute(tuner.Hardware{Cores: 2, MemTotalMB: 1967, DiskTotalGB: 40, DiskFreeGB: 30}, tuner.ProfileBalanced)
	for name, tpl := range map[string]string{"core": coreUnit, "web": webUnit, "firewall": firewallUnit, "sysctl": sysctlConf, "journald": journaldConf} {
		out, err := render(tpl, plan)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(out, "{{") || strings.Contains(out, "<no value>") {
			t.Errorf("%s: unrendered template:\n%s", name, out)
		}
	}
	web, _ := render(webUnit, plan)
	for _, want := range []string{"User=vpanel-web", "NoNewPrivileges=yes", "CapabilityBoundingSet=\n", "ProtectSystem=strict", "SystemCallErrorNumber=EPERM", "GOMEMLIMIT=48MiB"} {
		if !strings.Contains(web, want) {
			t.Errorf("web unit missing %q", want)
		}
	}
	// A crash loop must never leave the panel stopped for good.
	for name, tpl := range map[string]string{"core": coreUnit, "web": webUnit} {
		out, _ := render(tpl, plan)
		unit, service, _ := strings.Cut(out, "[Service]")
		if !strings.Contains(unit, "\nStartLimitIntervalSec=0\n") || !strings.Contains(service, "\nRestart=always\n") ||
			!strings.Contains(service, "\nRestartMaxDelaySec=30\n") {
			t.Errorf("%s unit can give up restarting:\n%s", name, out)
		}
	}
	// Go raises RLIMIT_NOFILE at start; filtering @resources would break it.
	if strings.Contains(web, "~@resources") {
		t.Error("web unit filters @resources")
	}
	sc, _ := render(sysctlConf, plan)
	if !strings.Contains(sc, "net.core.somaxconn = 1024") || !strings.Contains(sc, "tcp_congestion_control = bbr") {
		t.Errorf("sysctl:\n%s", sc)
	}
}
