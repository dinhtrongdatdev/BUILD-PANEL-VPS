// Package goapp runs Go programs as systemd services, aaPanel style: the
// files are put in place with the file manager, and a project points at the
// program. Each project gets a dedicated system user that owns its folder,
// automatic start at boot, automatic restart when the process dies, a
// sandbox, resource limits sized for the VPS, and logs from the journal.
package goapp

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"vpanel/internal/pyrt"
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
	maxPath     = 512
	maxWritable = 16

	RuntimeGo     = ""
	RuntimePython = "python"

	StartGunicorn = "gunicorn"
	StartUvicorn  = "uvicorn"
	StartCommand  = "command"
)

// Root is where every project lives.
const Root = "/www/wwwroot"

// reSegment is one path component the panel accepts in a project's paths.
// No spaces, quotes or "%": the paths go into a systemd unit as they are.
var reSegment = regexp.MustCompile(`^[A-Za-z0-9._@+-]{1,128}$`)

// validPath accepts an absolute path strictly below Root made of safe
// components, and returns it cleaned.
func validPath(p, what string) (string, error) {
	if len(p) > maxPath || !strings.HasPrefix(p, Root+"/") {
		return "", fmt.Errorf("%s phải nằm trong %s", what, Root)
	}
	p = strings.TrimSuffix(p, "/")
	for _, seg := range strings.Split(strings.TrimPrefix(p, Root+"/"), "/") {
		if !reSegment.MatchString(seg) || seg == "." || seg == ".." {
			return "", fmt.Errorf("%s chỉ được gồm chữ, số và . _ - @ + (không dấu cách): %q", what, validate.Clip(p, 80))
		}
	}
	return p, nil
}

// Contains reports whether dir is a or holds b.
func Contains(a, b string) bool { return a == b || strings.HasPrefix(b, a+"/") }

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
	switch s.Runtime {
	case RuntimeGo:
		if err := validateGo(s); err != nil {
			return err
		}
	case RuntimePython:
		if err := validatePython(s); err != nil {
			return err
		}
	default:
		return errors.New("loại project phải là Go hoặc python")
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

func validateGo(s *rpc.ProjectSettings) error {
	s.Python, s.Start, s.App, s.Workers, s.Writable, s.NoBuild = "", "", "", 0, nil, false
	if s.Exec == "" {
		return errors.New("hãy chọn file chạy của project")
	}
	var err error
	if s.Exec, err = validPath(s.Exec, "File chạy"); err != nil {
		return err
	}
	if s.Dir == "" {
		s.Dir = path.Dir(s.Exec)
	}
	if s.Dir, err = validPath(s.Dir, "Thư mục chạy"); err != nil {
		return errors.New("thư mục chạy phải là một thư mục con của " + Root + " (không được là chính " + Root + ")")
	}
	return nil
}

// reApp is what gunicorn and uvicorn serve: "module:object" or
// "package.module:factory()".
var reApp = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*:[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*(\(\))?$`)

func validatePython(s *rpc.ProjectSettings) error {
	if !pyrt.ValidMinor(s.Python) {
		return errors.New("hãy chọn phiên bản Python (3.11 trở lên)")
	}
	s.Exec = ""
	if s.Dir == "" {
		return errors.New("hãy chọn thư mục code của project")
	}
	var err error
	if s.Dir, err = validPath(s.Dir, "Thư mục code"); err != nil {
		return errors.New("thư mục code phải là một thư mục con của " + Root + " (không được là chính " + Root + ")")
	}
	switch s.Start {
	case "":
		s.Start = StartGunicorn
		fallthrough
	case StartGunicorn, StartUvicorn:
		if !reApp.MatchString(s.App) {
			return errors.New("ứng dụng phải có dạng module:biến, ví dụ app:app, main:app hoặc mysite.wsgi:application")
		}
	case StartCommand:
		s.App = ""
		if len(s.Args) == 0 {
			return errors.New("hãy nhập lệnh chạy, ví dụ main.py (chạy bằng python của project)")
		}
	default:
		return errors.New("cách chạy phải là gunicorn, uvicorn hoặc command")
	}
	if s.Workers < 0 || s.Workers > 64 {
		return errors.New("số worker từ 1 đến 64 (0 = tự tính)")
	}
	if s.Writable == nil {
		s.Writable = []string{"data"}
	}
	if len(s.Writable) > maxWritable {
		return fmt.Errorf("tối đa %d thư mục được ghi", maxWritable)
	}
	seen := map[string]bool{}
	out := []string{}
	for _, w := range s.Writable {
		w = strings.Trim(strings.TrimSpace(w), "/")
		if w == "" || seen[w] {
			continue
		}
		for _, seg := range strings.Split(w, "/") {
			if !reSegment.MatchString(seg) || seg == "." || seg == ".." {
				return fmt.Errorf("thư mục được ghi %q không hợp lệ (đường dẫn bên trong thư mục code, ví dụ data hoặc media/uploads)", validate.Clip(w, 60))
			}
		}
		if first := strings.SplitN(w, "/", 2)[0]; first == pyrt.Venv || first == ".cache" {
			return errors.New("môi trường Python (.venv) luôn chỉ đọc khi app chạy")
		}
		seen[w] = true
		out = append(out, w)
	}
	s.Writable = out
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

// numCPU is replaceable in tests.
var numCPU = runtime.NumCPU

// Workers is how many processes a Python project's server runs: what the
// administrator chose, or from the CPU (gunicorn: 2 per core + 1; uvicorn,
// asynchronous: 1 per core) and memory (about 128 MB each), at most 12.
func Workers(s rpc.ProjectSettings) int {
	if s.Workers > 0 {
		return s.Workers
	}
	cores := max(numCPU(), 1)
	n := 2*cores + 1
	if s.Start == StartUvicorn {
		n = cores
	}
	if s.MemoryMaxMB > 0 {
		n = min(n, max(1, s.MemoryMaxMB/128))
	}
	return min(n, 12)
}

// pythonCommand is the start of a Python project's ExecStart; Args and the
// app follow.
func pythonCommand(s rpc.ProjectSettings, venv string) []string {
	bin := path.Join(venv, "bin")
	port := strconv.Itoa(s.Port)
	n := strconv.Itoa(Workers(s))
	switch s.Start {
	case StartGunicorn:
		return []string{path.Join(bin, "gunicorn"), "--bind", "127.0.0.1:" + port, "--workers", n,
			// A worker that leaks memory is replaced now and then.
			"--max-requests", "1000", "--max-requests-jitter", "100", "--graceful-timeout", "20",
			// nginx in front says who the client is and whether it came over https.
			"--forwarded-allow-ips", "127.0.0.1", "--access-logfile", "-"}
	case StartUvicorn:
		c := []string{path.Join(bin, "uvicorn"), "--host", "127.0.0.1", "--port", port, "--workers", n,
			"--proxy-headers", "--forwarded-allow-ips", "127.0.0.1", "--no-server-header"}
		if strings.HasSuffix(s.App, "()") {
			c = append(c, "--factory")
		}
		return c
	}
	return []string{path.Join(bin, "python")}
}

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

// RenderUnit produces the systemd unit for a project. s must have passed
// Validate; physical maps a path under Root to where it is on disk (the
// identity on a server). envFile is the project's environment file.
func RenderUnit(s rpc.ProjectSettings, physical func(string) string, envFile string) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	user := UserName(s.Name)
	dir := physical(s.Dir)
	python := s.Runtime == RuntimePython
	venv := path.Join(dir, pyrt.Venv)
	var cmd []string
	var ready, kind string
	if python {
		kind, ready = "Python", path.Join(venv, "bin", "python")
		cmd = pythonCommand(s, venv)
	} else {
		exec := physical(s.Exec)
		kind, ready = "Go", exec
		cmd = []string{exec}
	}
	for _, a := range s.Args {
		cmd = append(cmd, quoteExec(a))
	}
	if python && s.Start != StartCommand {
		cmd = append(cmd, quoteExec(strings.TrimSuffix(s.App, "()")))
	}

	w("# Managed by VPanel. Edit the project in the panel instead.")
	w("[Unit]")
	w("Description=VPanel %s project %s", kind, s.Name)
	w("After=network.target")
	// Nothing to run until the program (or the Python environment) is in
	// place: skip quietly instead of failing in a loop.
	w("ConditionPathExists=%s", ready)
	// Never give up restarting.
	w("StartLimitIntervalSec=0")
	w("")
	w("[Service]")
	w("Type=simple")
	w("User=%s", user)
	w("Group=%s", user)
	w("WorkingDirectory=%s", dir)
	w("ExecStart=%s", strings.Join(cmd, " "))
	if python && s.Start == StartGunicorn {
		// Workers are replaced one by one: no request is dropped.
		w("ExecReload=/bin/kill -HUP $MAINPID")
	}
	if python {
		w("Environment=PYTHONUNBUFFERED=1")
		// The code is read-only while it runs: it was compiled at install.
		w("Environment=PYTHONDONTWRITEBYTECODE=1")
		w("Environment=VIRTUAL_ENV=%s", venv)
		w("Environment=PATH=%s/bin:/usr/local/bin:/usr/bin:/bin", venv)
		home := "/tmp"
		if len(s.Writable) > 0 {
			home = path.Join(dir, s.Writable[0])
		}
		w("Environment=HOME=%s", home)
	}
	w("EnvironmentFile=%s", envFile)
	// Back at once after a crash, then back off so a program that dies on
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
		if !python {
			// The project's folder is the only place it may write.
			w("ReadWritePaths=%s", dir)
		}
	}
	if python {
		// Code and environment are read-only while the app runs, whoever
		// owns the files: a break-in cannot plant code that survives a
		// restart. Only the folders listed may be written ("-": they may be
		// missing).
		w("ReadOnlyPaths=%s", dir)
		for _, wr := range s.Writable {
			w("ReadWritePaths=-%s", path.Join(dir, wr))
		}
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
