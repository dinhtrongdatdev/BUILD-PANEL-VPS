// Package goapp runs uploaded Go binaries as systemd services: one dedicated
// system user per project, automatic start at boot, automatic restart when
// the process dies, a sandbox, resource limits sized for the VPS, versioned
// releases with rollback, and logs from the journal.
package goapp

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

const (
	SandboxStrict   = "strict"
	SandboxStandard = "standard"
	SandboxCompat   = "compat"

	maxNameLen  = 28 // "app-" + name must fit a 32-character user name
	maxArgs     = 64
	maxArgLen   = 4096
	maxEnv      = 128
	maxEnvValue = 8192
	maxWritable = 16
	maxExecPath = 255
)

// reSegment is one path segment the panel accepts for names it has to
// create or link on disk.
var reSegment = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func validSegment(s string) bool {
	return reSegment.MatchString(s) && s != "." && s != ".." && !strings.HasPrefix(s, reservedPrefix)
}

// validRelPath accepts a relative path of safe segments ("server", "bin/api").
func validRelPath(p string) bool {
	if p == "" || len(p) > maxExecPath {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if !validSegment(seg) {
			return false
		}
	}
	return true
}

var reEnvKey = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}$`)

// reserved are set by the panel itself.
var reserved = map[string]bool{"PORT": true, "GOMEMLIMIT": true}

// UserName is the system account a project runs as.
func UserName(name string) string { return "app-" + name }

// UnitName is the project's systemd unit.
func UnitName(name string) string { return "vpanel-app-" + name + ".service" }

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// Validate checks settings and fills in defaults. Everything that passes is
// safe to render into a unit file and an environment file.
func Validate(s *rpc.ProjectSettings, cores int) error {
	if err := validate.Name(s.Name); err != nil {
		return err
	}
	if len(s.Name) > maxNameLen {
		return fmt.Errorf("tên project dài tối đa %d ký tự", maxNameLen)
	}
	if err := validate.UnprivilegedPort(s.Port); err != nil {
		return err
	}
	if s.Args == nil {
		s.Args = []string{}
	}
	if len(s.Args) > maxArgs {
		return fmt.Errorf("tối đa %d tham số", maxArgs)
	}
	for _, a := range s.Args {
		if a == "" || len(a) > maxArgLen || hasControl(a) {
			return errors.New("tham số dòng lệnh không hợp lệ (rỗng, quá dài hoặc chứa ký tự điều khiển)")
		}
	}
	if s.Env == nil {
		s.Env = []rpc.EnvVar{}
	}
	if len(s.Env) > maxEnv {
		return fmt.Errorf("tối đa %d biến môi trường", maxEnv)
	}
	seen := map[string]bool{}
	for _, e := range s.Env {
		switch {
		case !reEnvKey.MatchString(e.Key):
			return fmt.Errorf("tên biến môi trường không hợp lệ: %q (chỉ chữ in hoa, số, gạch dưới)", validate.Clip(e.Key, 40))
		case reserved[e.Key]:
			return fmt.Errorf("biến %s do panel tự đặt, không khai báo ở đây", e.Key)
		case seen[e.Key]:
			return fmt.Errorf("biến %s bị khai báo hai lần", e.Key)
		case len(e.Value) > maxEnvValue || hasControl(e.Value):
			return fmt.Errorf("giá trị của %s không hợp lệ (quá dài hoặc có xuống dòng)", e.Key)
		}
		seen[e.Key] = true
	}
	switch s.Sandbox {
	case "":
		s.Sandbox = SandboxStrict
	case SandboxStrict, SandboxStandard, SandboxCompat:
	default:
		return errors.New("mức sandbox phải là strict, standard hoặc compat")
	}
	if s.Exec != "" && !validRelPath(s.Exec) {
		return errors.New("đường dẫn file thực thi không hợp lệ (ví dụ đúng: server hoặc bin/api)")
	}
	if s.Writable == nil {
		s.Writable = []string{}
	}
	if len(s.Writable) > maxWritable {
		return fmt.Errorf("tối đa %d thư mục ghi được", maxWritable)
	}
	seenDir := map[string]bool{}
	for _, w := range s.Writable {
		if !validSegment(w) {
			return fmt.Errorf("tên thư mục ghi được không hợp lệ: %q (chỉ tên thư mục cấp trên cùng, ví dụ upload)", validate.Clip(w, 40))
		}
		if seenDir[w] {
			return fmt.Errorf("thư mục %s bị khai báo hai lần", w)
		}
		seenDir[w] = true
	}
	if s.MemoryMaxMB != 0 && (s.MemoryMaxMB < 16 || s.MemoryMaxMB > 1<<20) {
		return errors.New("giới hạn RAM phải từ 16 MB trở lên (0 = không giới hạn)")
	}
	if cores < 1 {
		cores = 1
	}
	if s.CPUQuotaPct != 0 && (s.CPUQuotaPct < 5 || s.CPUQuotaPct > cores*100) {
		return fmt.Errorf("giới hạn CPU phải từ 5%% đến %d%% (0 = không giới hạn)", cores*100)
	}
	return nil
}

// quoteExec quotes one ExecStart argument for systemd: double quotes with
// C-style escapes, and the two characters systemd itself expands doubled.
func quoteExec(arg string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`)
	return `"` + r.Replace(arg) + `"`
}

// quoteEnv quotes a value for a systemd EnvironmentFile, where nothing is
// expanded and only backslash and the quote need escaping.
func quoteEnv(v string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(v) + `"`
}

// goMemLimitMB is the soft heap target handed to the Go runtime: a little
// under MemoryHigh, so the collector works harder before the kernel starts
// reclaiming and long before MemoryMax kills the process.
func goMemLimitMB(memoryMaxMB int) int {
	if memoryMaxMB <= 0 {
		return 0
	}
	return memoryHighMB(memoryMaxMB) * 9 / 10
}

func memoryHighMB(memoryMaxMB int) int { return memoryMaxMB * 85 / 100 }

// RenderEnv produces the project's EnvironmentFile.
func RenderEnv(s rpc.ProjectSettings) string {
	var b strings.Builder
	b.WriteString("# Managed by VPanel. Edit the project in the panel instead.\n")
	fmt.Fprintf(&b, "PORT=%d\n", s.Port)
	if n := goMemLimitMB(s.MemoryMaxMB); n > 0 {
		fmt.Fprintf(&b, "GOMEMLIMIT=%dMiB\n", n)
	}
	for _, e := range s.Env {
		fmt.Fprintf(&b, "%s=%s\n", e.Key, quoteEnv(e.Value))
	}
	return b.String()
}

// RenderUnit produces the systemd unit for a project rooted at dir
// (/srv/apps/<name>). s must have passed Validate.
func RenderUnit(s rpc.ProjectSettings, dir string) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	user := UserName(s.Name)

	w("# Managed by VPanel. Edit the project in the panel instead.")
	w("[Unit]")
	w("Description=VPanel Go project %s", s.Name)
	w("After=network.target")
	// Nothing to run until a binary has been uploaded: skip quietly instead
	// of failing in a loop.
	w("ConditionPathExists=%s/current/%s", dir, appLink)
	// Never give up restarting.
	w("StartLimitIntervalSec=0")
	w("")
	w("[Service]")
	w("Type=simple")
	w("User=%s", user)
	w("Group=%s", user)
	w("WorkingDirectory=%s/data", dir)
	// Every release has this link to its program, whatever it is called.
	exec := []string{dir + "/current/" + appLink}
	for _, a := range s.Args {
		exec = append(exec, quoteExec(a))
	}
	w("ExecStart=%s", strings.Join(exec, " "))
	w("EnvironmentFile=%s/env", dir)
	// Back at once after a crash, then back off so a binary that dies on
	// start does not spin the CPU: 1s, growing to 30s.
	w("Restart=always")
	w("RestartSec=1")
	w("RestartSteps=6")
	w("RestartMaxDelaySec=30")
	w("TimeoutStopSec=20")
	w("KillMode=mixed")
	w("SyslogIdentifier=%s", user)
	// A chatty app must not push SSH and panel entries out of the journal.
	w("LogRateLimitIntervalSec=10s")
	w("LogRateLimitBurst=5000")
	// If memory runs out, apps go before the database, SSH and the panel.
	w("OOMScoreAdjust=300")
	w("LimitNOFILE=65535")
	w("UMask=0027")
	if s.MemoryMaxMB > 0 {
		w("MemoryHigh=%dM", memoryHighMB(s.MemoryMaxMB))
		w("MemoryMax=%dM", s.MemoryMaxMB)
	}
	if s.CPUQuotaPct > 0 {
		w("CPUQuota=%d%%", s.CPUQuotaPct)
	}
	w("")
	w("# Sandbox: %s", s.Sandbox)
	w("NoNewPrivileges=yes")
	w("PrivateTmp=yes")
	if s.Sandbox != SandboxCompat {
		w("CapabilityBoundingSet=")
		w("AmbientCapabilities=")
		w("ProtectHome=yes")
		w("RestrictSUIDSGID=yes")
		w("ReadWritePaths=%s/data", dir)
	}
	switch s.Sandbox {
	case SandboxStandard:
		w("ProtectSystem=full")
	case SandboxStrict:
		w("ProtectSystem=strict")
		w("PrivateDevices=yes")
		w("ProtectKernelTunables=yes")
		w("ProtectKernelModules=yes")
		w("ProtectKernelLogs=yes")
		w("ProtectControlGroups=yes")
		w("ProtectClock=yes")
		w("ProtectHostname=yes")
		w("ProtectProc=invisible")
		// AF_NETLINK: the Go resolver and net.Interfaces need it.
		w("RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK")
		w("RestrictNamespaces=yes")
		w("RestrictRealtime=yes")
		w("LockPersonality=yes")
		w("RemoveIPC=yes")
		if !s.AllowJIT {
			w("MemoryDenyWriteExecute=yes")
		}
		w("SystemCallArchitectures=native")
		// @resources is deliberately not removed: Go raises its own file
		// limit at start. A refused call returns EPERM instead of killing.
		w("SystemCallFilter=@system-service")
		w("SystemCallErrorNumber=EPERM")
	}
	w("")
	w("[Install]")
	w("WantedBy=multi-user.target")
	return b.String()
}
