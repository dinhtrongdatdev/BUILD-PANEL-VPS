package redisd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"vpanel/internal/pkgs"
	"vpanel/internal/rpc"
)

// Render produces the panel's include file. It is read last, so its
// directives win over the main file and the administrator's extra file.
func Render(s Settings) string {
	var b strings.Builder
	b.WriteString("# Managed by VPanel. Change it in the panel; this file is rewritten.\n")
	b.WriteString("bind 127.0.0.1 -::1\n")
	b.WriteString("protected-mode yes\n")
	b.WriteString("port 6379\n")
	fmt.Fprintf(&b, "maxmemory %dmb\n", s.MaxMemoryMB)
	fmt.Fprintf(&b, "maxmemory-policy %s\n", s.Policy)
	if s.AppendOnly {
		b.WriteString("appendonly yes\n")
	} else {
		b.WriteString("appendonly no\n")
	}
	if s.NoSnapshots {
		b.WriteString("save \"\"\n")
	} else {
		b.WriteString("save 3600 1 300 100 60 10000\n")
	}
	// Redis 7 defaults, stated so that nothing earlier in the chain can
	// turn them on: no CONFIG SET of dir/dbfilename (the classic way to
	// write an SSH key or cron job through Redis), no DEBUG, no MODULE LOAD.
	b.WriteString("enable-protected-configs no\n")
	b.WriteString("enable-debug-command no\n")
	b.WriteString("enable-module-command no\n")
	if s.PasswordEnabled {
		fmt.Fprintf(&b, "requirepass %s\n", s.Password)
	}
	b.WriteString(renderUsers(s.Users))
	return b.String()
}

// dropIn hardens the service unit on top of what the package sets.
// OOMScoreAdjust: under memory pressure the kernel kills projects (+300)
// first, then Redis, then MariaDB (-300).
const dropIn = `# Managed by VPanel.
[Service]
OOMScoreAdjust=-200
NoNewPrivileges=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectHome=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
RestrictSUIDSGID=yes
RestrictRealtime=yes
RestrictNamespaces=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6
LockPersonality=yes
`

// DropInPath is the hardening drop-in of a unit.
func DropInPath(unit string) string { return "/etc/systemd/system/" + unit + ".d/50-vpanel.conf" }

// writeUnit writes a drop-in readable by all, as systemd expects of unit
// files. The core runs with umask 077, so the modes are set explicitly, also
// on a file or folder left at 0600/0700 by an earlier version.
func writeUnit(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
	return os.Chmod(path, 0o644)
}

var reDirective = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}(\s+[^\x00-\x1f\x7f]{1,1000})?$`)

// refused are directives the extra file may not set: the panel owns them,
// or they would make Redis read or write files outside its own directory.
var refused = map[string]bool{
	"include": true, "loadmodule": true, "dir": true, "dbfilename": true, "logfile": true,
	"pidfile": true, "aclfile": true, "unixsocket": true, "unixsocketperm": true, "appendfilename": true,
	"appenddirname": true, "bind": true, "port": true, "protected-mode": true, "requirepass": true,
	"masterauth": true, "replicaof": true, "slaveof": true, "maxmemory": true, "maxmemory-policy": true,
	"appendonly": true, "save": true, "daemonize": true, "supervised": true, "tls-port": true,
	"enable-protected-configs": true, "enable-debug-command": true, "enable-module-command": true,
	"user": true, "rename-command": true,
}

// ValidCustom checks the administrator's extra Redis configuration.
func ValidCustom(s string) error {
	if len(s) > 32<<10 {
		return errors.New("cấu hình bổ sung tối đa 32 KB")
	}
	for i, line := range strings.Split(s, "\n") {
		l := strings.TrimSpace(strings.TrimRight(line, "\r"))
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if !reDirective.MatchString(l) {
			return fmt.Errorf("dòng %d không hợp lệ (dạng đúng: ten-tham-so gia-tri)", i+1)
		}
		name := strings.Fields(l)[0]
		if refused[name] {
			return fmt.Errorf("dòng %d: %s do panel quản lý hoặc không được phép đặt ở đây", i+1, name)
		}
	}
	return nil
}

// CustomHelp explains the extra configuration box.
const CustomHelp = "Thêm tham số Redis khác, mỗi dòng: ten-tham-so gia-tri (ví dụ: timeout 300). " +
	"Các tham số trong form, mật khẩu, địa chỉ nghe và đường dẫn file do panel quản lý và không đặt ở đây được."

const customHeader = "# Extra settings maintained in VPanel.\n"

func (f flavor) panelFile() string  { return filepath.Join(f.dir, "vpanel.conf") }
func (f flavor) customFile() string { return filepath.Join(f.dir, "vpanel-custom.conf") }

// Paths returns the panel's file and the extra file of the installed
// server ("" if none is installed).
func (m *Manager) Paths(ctx context.Context) (panel, custom string) {
	f, _, ok := m.detect(ctx)
	if !ok {
		return "", ""
	}
	return f.panelFile(), f.customFile()
}

// Custom returns the extra configuration.
func (m *Manager) Custom(ctx context.Context) string {
	_, p := m.Paths(ctx)
	if p == "" {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(string(b), customHeader)
}

// Effective returns the panel's include file as it is on disk.
func (m *Manager) Effective(ctx context.Context) string {
	p, _ := m.Paths(ctx)
	if p == "" {
		return ""
	}
	b, _ := os.ReadFile(p)
	return string(b)
}

// writeSecret writes a file readable by root and the server's group only.
func (m *Manager) writeSecret(ctx context.Context, f flavor, path, content string) error {
	if err := os.WriteFile(path+".tmp", []byte(content), 0o640); err != nil {
		return err
	}
	if err := os.Chmod(path+".tmp", 0o640); err != nil {
		return err
	}
	_, _ = m.run.Run(ctx, "chown", "root:"+f.user, path+".tmp")
	return os.Rename(path+".tmp", path)
}

// ensureIncludes makes the main file end with our two includes, extra file
// first so the panel's file wins.
func ensureIncludes(main, custom, panel string) error {
	cur, err := os.ReadFile(main)
	if err != nil {
		return err
	}
	var keep []string
	for _, l := range strings.Split(strings.TrimRight(string(cur), "\n"), "\n") {
		t := strings.TrimSpace(l)
		if t == "include "+custom || t == "include "+panel || strings.HasPrefix(t, "# Added by VPanel") {
			continue
		}
		keep = append(keep, l)
	}
	out := strings.Join(keep, "\n") + "\n\n# Added by VPanel: its settings come last and win.\ninclude " + custom + "\ninclude " + panel + "\n"
	if out == string(cur) {
		return nil
	}
	return os.WriteFile(main, []byte(out), 0o640)
}

// Apply writes the panel's settings (keeping the extra file as it is) and
// restarts the server.
func (m *Manager) Apply(ctx context.Context, log pkgs.Log, s Settings) error {
	return m.ApplyAll(ctx, log, s, m.Custom(ctx))
}

// ApplyAll writes the panel's settings and the extra file, restarts the
// server, and puts everything back if it does not answer.
func (m *Manager) ApplyAll(ctx context.Context, log pkgs.Log, s Settings, custom string) error {
	if err := ValidCustom(custom); err != nil {
		return err
	}
	f, _, ok := m.detect(ctx)
	if !ok {
		return errors.New("Redis chưa được cài")
	}
	main := filepath.Join(f.dir, f.main)
	oldPanel, panelErr := os.ReadFile(f.panelFile())
	oldCustom, customErr := os.ReadFile(f.customFile())
	oldMain, mainErr := os.ReadFile(main)
	unitFile := DropInPath(f.unit)
	oldUnit, unitErr := os.ReadFile(unitFile)
	restore := func() {
		if unitErr == nil {
			_ = writeUnit(unitFile, oldUnit)
		} else {
			_ = os.Remove(unitFile)
		}
		_, _ = m.run.Run(ctx, "systemctl", "daemon-reload")
		if panelErr == nil {
			_ = m.writeSecret(ctx, f, f.panelFile(), string(oldPanel))
		}
		if customErr == nil {
			_ = m.writeSecret(ctx, f, f.customFile(), string(oldCustom))
		} else {
			_ = os.Remove(f.customFile())
		}
		if mainErr == nil {
			_ = os.WriteFile(main, oldMain, 0o640)
		}
	}
	extra := customHeader
	if strings.TrimSpace(custom) != "" {
		extra += strings.TrimRight(custom, "\n") + "\n"
	}
	if err := m.writeSecret(ctx, f, f.customFile(), extra); err != nil {
		return err
	}
	if err := m.writeSecret(ctx, f, f.panelFile(), Render(s)); err != nil {
		restore()
		return err
	}
	if err := ensureIncludes(main, f.customFile(), f.panelFile()); err != nil {
		restore()
		return err
	}
	if err := writeUnit(unitFile, []byte(dropIn)); err != nil {
		restore()
		return err
	}
	_, _ = m.run.Run(ctx, "systemctl", "daemon-reload")
	if log != nil {
		log.Printf("Cấu hình: chỉ nghe 127.0.0.1, giới hạn %d MB, %s, mật khẩu %v", s.MaxMemoryMB, s.Policy, s.PasswordEnabled)
	}
	err := m.restartAndCheck(ctx, f, s)
	if err == nil {
		return nil
	}
	restore()
	_, _ = m.run.Run(ctx, "systemctl", "restart", f.unit)
	return fmt.Errorf("Redis không chạy được với cấu hình mới, đã khôi phục cấu hình cũ: %w", err)
}

func (m *Manager) restartAndCheck(ctx context.Context, f flavor, s Settings) error {
	if _, err := m.run.Run(ctx, "systemctl", "enable", f.unit); err != nil {
		return err
	}
	if _, err := m.run.Run(ctx, "systemctl", "restart", f.unit); err != nil {
		return err
	}
	var err error
	for i := 0; i < 20; i++ {
		if _, err = m.info(s); err == nil {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("Redis không trả lời sau khi khởi động lại: %w", err)
}

// Params describes the configuration form. Auto values are what the panel
// chooses for this VPS; Value is what is set now when it differs.
func Params(s Settings, memMB int) []rpc.ConfigParam {
	pol := []string{"allkeys-lru", "volatile-lru", "allkeys-lfu", "volatile-lfu", "volatile-ttl", "noeviction"}
	set := func(cur, auto string) string {
		if cur == auto {
			return ""
		}
		return cur
	}
	onoff := func(b bool) string {
		if b {
			return "on"
		}
		return "off"
	}
	auto := strconv.Itoa(DefaultMaxMemory(memMB))
	return []rpc.ConfigParam{
		{Key: "maxmemory_mb", Label: "Giới hạn bộ nhớ", Unit: "MB", Type: "int", Min: 16, Max: max(16, memMB*3/4),
			Help: "Khi đầy, Redis giải phóng khóa theo chính sách bên dưới thay vì dùng hết RAM của VPS.",
			Auto: auto, Value: set(strconv.Itoa(s.MaxMemoryMB), auto), Options: []string{}},
		{Key: "policy", Label: "Chính sách khi đầy bộ nhớ", Type: "enum", Options: pol,
			Help: "allkeys-lru: bỏ khóa ít dùng nhất (hợp cho cache). noeviction: báo lỗi khi ghi lúc đầy (hợp cho hàng đợi, dữ liệu không được mất).",
			Auto: "allkeys-lru", Value: set(s.Policy, "allkeys-lru")},
		{Key: "appendonly", Label: "Ghi mọi thay đổi xuống đĩa (AOF)", Type: "bool", Options: []string{"on", "off"},
			Help: "Bật nếu dữ liệu Redis không được mất khi máy khởi động lại đột ngột; tốn thêm thao tác ghi đĩa.",
			Auto: "off", Value: set(onoff(s.AppendOnly), "off")},
		{Key: "snapshots", Label: "Chụp dữ liệu định kỳ (RDB)", Type: "bool", Options: []string{"on", "off"},
			Help: "Lưu toàn bộ dữ liệu xuống đĩa theo chu kỳ. Tắt nếu Redis chỉ dùng làm cache.",
			Auto: "on", Value: set(onoff(!s.NoSnapshots), "on")},
	}
}

// ApplyValues sets the form's values (""/missing = automatic) on s.
func ApplyValues(s Settings, values map[string]string, memMB int) (Settings, error) {
	get := func(k, auto string) string {
		if v := values[k]; v != "" {
			return v
		}
		return auto
	}
	for k := range values {
		switch k {
		case "maxmemory_mb", "policy", "appendonly", "snapshots":
		default:
			return s, fmt.Errorf("tham số không hợp lệ: %q", k)
		}
	}
	n, err := strconv.Atoi(get("maxmemory_mb", strconv.Itoa(DefaultMaxMemory(memMB))))
	if err != nil {
		return s, errors.New("giới hạn bộ nhớ phải là số")
	}
	s.MaxMemoryMB = n
	s.Policy = get("policy", "allkeys-lru")
	bools := map[string]*bool{}
	var aof, snap bool
	bools["appendonly"], bools["snapshots"] = &aof, &snap
	for k, p := range bools {
		auto := "off"
		if k == "snapshots" {
			auto = "on"
		}
		switch get(k, auto) {
		case "on":
			*p = true
		case "off":
			*p = false
		default:
			return s, fmt.Errorf("%s: chỉ nhận on hoặc off", k)
		}
	}
	s.AppendOnly, s.NoSnapshots = aof, !snap
	return s, s.Validate(memMB)
}

// LogFile returns the server's log file as set in its main configuration
// (only paths under /var/log are accepted).
func (m *Manager) LogFile(ctx context.Context) string {
	f, _, ok := m.detect(ctx)
	if !ok {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(f.dir, f.main))
	if err != nil {
		return ""
	}
	p := ""
	for _, l := range strings.Split(string(b), "\n") {
		fields := strings.Fields(l)
		if len(fields) == 2 && fields[0] == "logfile" {
			p = strings.Trim(fields[1], `"`)
		}
	}
	if !strings.HasPrefix(p, "/var/log/") || strings.Contains(p, "..") {
		return ""
	}
	return p
}

// DataDir is where the server keeps its data.
func (m *Manager) DataDir(ctx context.Context) string {
	f, _, ok := m.detect(ctx)
	if !ok {
		return ""
	}
	return "/var/lib/" + f.name
}

// Packages lists what uninstalling removes.
func (m *Manager) Packages(ctx context.Context) []string {
	f, _, ok := m.detect(ctx)
	if !ok {
		return nil
	}
	if f.name == "valkey" {
		return []string{"valkey-server", "valkey-tools"}
	}
	return []string{"redis", "redis-server", "redis-tools"}
}
