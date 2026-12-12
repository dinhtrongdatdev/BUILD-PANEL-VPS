package phprt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// A PHP website runs its own php-fpm master as a systemd service:
//
//   - as its own account (web-<site>), owner of the website's folder, which
//     is 0750 so other websites' accounts cannot even list it; nginx
//     (www-data) is a member of the website's group to read static files
//     and reach the socket;
//   - in a sandbox: the whole file system is read-only except the
//     website's folder, its state and its logs; private /tmp and /dev; no
//     privilege gain; a memory cgroup and a task limit sized for the VPS;
//   - with open_basedir on its folder and the dangerous functions off.
const (
	// ConfDir is readable by everyone: the website's account reads its own
	// php-fpm.conf (no secret in it). /etc/vpanel itself is root-only.
	ConfDir  = "/etc/vpanel-php"
	StateDir = "/var/lib/vpanel-php"
	LogDir   = "/var/log/vpanel-php"
	RunDir   = "/run/vpanel-php"
	UnitDir  = "/etc/systemd/system"
)

// Site is what a website's php-fpm is made from.
type Site struct {
	Name  string // website name (validated by the caller: [a-z0-9-])
	Minor string
	Root  string // the website's folder, on disk
	// Limits.
	MemoryLimitMB int // PHP memory_limit per request
	MaxChildren   int
	UploadMB      int
	TimeoutSec    int
	PM            string // ondemand | dynamic
	MemoryMaxMB   int    // cgroup limit of the whole website
	// AllowExec lets the website run programs (exec, shell_exec…).
	AllowExec bool
}

var reSite = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// UserName is a website's account. Linux names are at most 32 characters:
// longer website names are cut and get a hash suffix.
func UserName(site string) string {
	u := "web-" + site
	if len(u) <= 32 {
		return u
	}
	h := sha256.Sum256([]byte(site))
	return "web-" + strings.TrimRight(site[:21], "-") + "-" + hex.EncodeToString(h[:])[:6]
}

// UnitName is a website's php-fpm service.
func UnitName(site string) string { return "vpanel-php-" + site + ".service" }

// Socket is where nginx reaches the website's php-fpm.
func Socket(site string) string { return RunDir + "/" + site + "/fpm.sock" }

func confPath(site string) string { return path.Join(ConfDir, site, "php-fpm.conf") }
func unitPath(site string) string { return path.Join(UnitDir, UnitName(site)) }

// LogFiles are the website's PHP logs: errors and slow requests.
func ErrorLog(site string) string { return path.Join(LogDir, site, "error.log") }
func SlowLog(site string) string  { return path.Join(LogDir, site, "slow.log") }

// DangerousFunctions are turned off unless the website allows them.
var DangerousFunctions = []string{"exec", "passthru", "shell_exec", "system", "proc_open", "popen",
	"pcntl_exec", "pcntl_fork", "pcntl_signal", "pcntl_alarm", "dl", "show_source", "posix_kill",
	"posix_setuid", "posix_setgid", "posix_setsid", "posix_mkfifo", "apache_child_terminate"}

// Normalize checks a site and bounds its limits.
func (s Site) Normalize() (Site, error) {
	if !reSite.MatchString(s.Name) {
		return s, errors.New("tên website không hợp lệ")
	}
	if !ValidMinor(s.Minor) {
		return s, errors.New("phiên bản PHP không hợp lệ")
	}
	if c := path.Clean(s.Root); c != s.Root || !path.IsAbs(c) || c == "/" || strings.ContainsAny(c, " ;:\"'\\$\n\t%") {
		return s, errors.New("thư mục website không hợp lệ")
	}
	if s.MemoryLimitMB < 32 || s.MemoryLimitMB > 4096 {
		return s, errors.New("giới hạn RAM mỗi yêu cầu PHP phải từ 32 đến 4096 MB")
	}
	if s.MaxChildren < 1 || s.MaxChildren > 256 {
		return s, errors.New("số tiến trình PHP phải từ 1 đến 256")
	}
	if s.UploadMB < 1 || s.UploadMB > 10240 {
		return s, errors.New("giới hạn upload phải từ 1 đến 10240 MB")
	}
	if s.TimeoutSec < 5 || s.TimeoutSec > 3600 {
		return s, errors.New("thời gian chạy tối đa phải từ 5 đến 3600 giây")
	}
	if s.PM != "ondemand" && s.PM != "dynamic" {
		s.PM = "ondemand"
	}
	if s.MemoryMaxMB < 64 {
		s.MemoryMaxMB = 64
	}
	return s, nil
}

// RenderPool is the website's php-fpm.conf.
func RenderPool(s Site) (string, error) {
	s, err := s.Normalize()
	if err != nil {
		return "", err
	}
	u := UserName(s.Name)
	state := path.Join(StateDir, s.Name)
	logs := path.Join(LogDir, s.Name)
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	w("; Managed by VPanel: website %s, PHP %s. Change it in the panel; this file is rewritten.", s.Name, s.Minor)
	w("[global]")
	w("error_log = %s/fpm.log", logs)
	w("daemonize = no")
	w("process_control_timeout = 10s")
	w("")
	w("[%s]", s.Name)
	// Ignored (with a notice) when the master already runs as this account;
	// needed for `php-fpm -t` run as root.
	w("user = %s", u)
	w("group = %s", u)
	w("listen = %s", Socket(s.Name))
	w("listen.mode = 0660")
	w("listen.backlog = 511")
	w("pm = %s", s.PM)
	w("pm.max_children = %d", s.MaxChildren)
	if s.PM == "dynamic" {
		spare := max(1, s.MaxChildren/4)
		w("pm.start_servers = %d", spare)
		w("pm.min_spare_servers = %d", spare)
		w("pm.max_spare_servers = %d", max(spare, s.MaxChildren/2))
	} else {
		w("pm.process_idle_timeout = 30s")
	}
	// A worker is replaced after this many requests: leaks stay small.
	w("pm.max_requests = 500")
	w("request_terminate_timeout = %ds", s.TimeoutSec+10)
	w("request_slowlog_timeout = 5s")
	w("slowlog = %s/slow.log", logs)
	w("catch_workers_output = yes")
	w("decorate_workers_output = no")
	w("clear_env = yes")
	w("security.limit_extensions = .php")
	w("chdir = /")
	w("env[TMPDIR] = %s/tmp", state)
	w("php_admin_value[open_basedir] = %s/:%s/:/usr/share/php/:/dev/urandom", s.Root, state)
	w("php_admin_value[upload_tmp_dir] = %s/tmp", state)
	w("php_admin_value[sys_temp_dir] = %s/tmp", state)
	w("php_admin_value[session.save_path] = %s/sessions", state)
	w("php_admin_value[soap.wsdl_cache_dir] = %s/tmp", state)
	w("php_admin_value[error_log] = %s/error.log", logs)
	w("php_admin_flag[log_errors] = on")
	w("php_admin_flag[display_errors] = off")
	w("php_admin_flag[allow_url_include] = off")
	if !s.AllowExec {
		w("php_admin_value[disable_functions] = %s", strings.Join(DangerousFunctions, ","))
	}
	w("php_admin_value[memory_limit] = %dM", s.MemoryLimitMB)
	w("php_admin_value[upload_max_filesize] = %dM", s.UploadMB)
	w("php_admin_value[post_max_size] = %dM", s.UploadMB+1)
	w("php_admin_value[max_execution_time] = %d", s.TimeoutSec)
	w("php_admin_value[max_input_time] = %d", s.TimeoutSec)
	return b.String(), nil
}

// RenderUnit is the website's systemd service.
func RenderUnit(s Site) (string, error) {
	s, err := s.Normalize()
	if err != nil {
		return "", err
	}
	u := UserName(s.Name)
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	w("# Managed by VPanel: PHP of website %s. Change it in the panel; this file is rewritten.", s.Name)
	w("[Unit]")
	w("Description=VPanel PHP %s for website %s", s.Minor, s.Name)
	w("After=network.target")
	w("ConditionPathExists=%s", FPM(s.Minor))
	w("")
	w("[Service]")
	w("Type=notify")
	w("User=%s", u)
	w("Group=%s", u)
	// /run/vpanel-php/<site>: 0750, the website's group (nginx is in it).
	w("RuntimeDirectory=vpanel-php/%s", s.Name)
	w("RuntimeDirectoryMode=0750")
	w("ExecStartPre=%s --test --fpm-config %s", FPM(s.Minor), confPath(s.Name))
	w("ExecStart=%s --nodaemonize --fpm-config %s", FPM(s.Minor), confPath(s.Name))
	w("ExecReload=/bin/kill -USR2 $MAINPID")
	w("Restart=on-failure")
	w("RestartSec=2")
	w("UMask=0027")
	w("LimitNOFILE=65535")
	w("MemoryHigh=%dM", s.MemoryMaxMB*9/10)
	w("MemoryMax=%dM", s.MemoryMaxMB)
	w("TasksMax=%d", s.MaxChildren*4+32)
	w("TimeoutStopSec=20")
	// If memory runs out, websites go before the database, SSH and the panel.
	w("OOMScoreAdjust=300")
	w("NoNewPrivileges=yes")
	w("CapabilityBoundingSet=")
	w("AmbientCapabilities=")
	w("ProtectSystem=strict")
	w("ReadWritePaths=%s %s %s", s.Root, path.Join(StateDir, s.Name), path.Join(LogDir, s.Name))
	w("ProtectHome=yes")
	w("PrivateTmp=yes")
	w("PrivateDevices=yes")
	w("ProtectKernelTunables=yes")
	w("ProtectKernelModules=yes")
	w("ProtectKernelLogs=yes")
	w("ProtectControlGroups=yes")
	w("ProtectClock=yes")
	w("ProtectHostname=yes")
	w("RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6")
	w("RestrictNamespaces=yes")
	w("RestrictRealtime=yes")
	w("RestrictSUIDSGID=yes")
	w("LockPersonality=yes")
	w("SystemCallArchitectures=native")
	w("")
	w("[Install]")
	w("WantedBy=multi-user.target")
	return b.String(), nil
}

// ids returns the uid and gid of a website's account.
func ids(name string) (int, int, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return 0, 0, err
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	return uid, gid, nil
}

// EnsureUser creates the website's account (if needed) and lets nginx
// into its group. It returns the account's ids.
func (m *Manager) EnsureUser(ctx context.Context, site, home string) (uid, gid int, err error) {
	if m.Dry {
		return -1, -1, nil
	}
	u := UserName(site)
	if _, err := user.Lookup(u); err != nil {
		if _, err := m.run.Run(ctx, "useradd", "--system", "--user-group", "--no-create-home",
			"--home-dir", home, "--shell", "/usr/sbin/nologin", u); err != nil {
			return 0, 0, fmt.Errorf("tạo user %s: %w", u, err)
		}
	}
	if _, err := m.run.Run(ctx, "usermod", "-a", "-G", u, "www-data"); err != nil {
		return 0, 0, fmt.Errorf("cho nginx vào nhóm %s: %w", u, err)
	}
	return ids(u)
}

// ApplySite writes a website's php-fpm configuration and service, checks
// them, and (re)starts it. If it does not come up, the previous files come
// back. The account must exist (EnsureUser) and the folder be in place.
func (m *Manager) ApplySite(ctx context.Context, s Site) error {
	pool, err := RenderPool(s)
	if err != nil {
		return err
	}
	unit, err := RenderUnit(s)
	if err != nil {
		return err
	}
	if m.Dry {
		return nil
	}
	if !m.IsInstalled(s.Minor) {
		return errors.New("PHP " + s.Minor + " chưa được cài: cài trong Ứng dụng → PHP trước")
	}
	uid, gid, err := ids(UserName(s.Name))
	if err != nil {
		return fmt.Errorf("không tìm thấy user %s: %w", UserName(s.Name), err)
	}
	for _, d := range []string{path.Join(StateDir, s.Name), path.Join(StateDir, s.Name, "tmp"),
		path.Join(StateDir, s.Name, "sessions"), path.Join(LogDir, s.Name)} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return err
		}
		_ = os.Chmod(d, 0o750)
		if err := os.Lchown(d, uid, gid); err != nil {
			return err
		}
	}
	for _, d := range []string{StateDir, LogDir} {
		_ = os.Chmod(d, 0o755)
	}
	// The logs exist and are the account's before php-fpm -t runs as root
	// (it would create them root-owned, and the website could not write).
	for _, f := range []string{"fpm.log", "error.log", "slow.log"} {
		p := path.Join(LogDir, s.Name, f)
		fh, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
		if err != nil {
			return err
		}
		fh.Close()
		if err := os.Lchown(p, uid, gid); err != nil {
			return err
		}
	}
	// The core runs with umask 077: modes are set explicitly, or the
	// website's account could not read its php-fpm.conf.
	for _, d := range []string{ConfDir, path.Join(ConfDir, s.Name)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
		if err := os.Chmod(d, 0o755); err != nil {
			return err
		}
	}
	files := map[string]string{confPath(s.Name): pool, unitPath(s.Name): unit}
	prev := map[string][]byte{}
	for p, content := range files {
		if b, err := os.ReadFile(p); err == nil {
			prev[p] = b
		}
		if err := writeAtomic(p, content, 0o644); err != nil {
			return err
		}
	}
	restore := func() {
		for p := range files {
			if b, ok := prev[p]; ok {
				_ = writeAtomic(p, string(b), 0o644)
			} else {
				_ = os.Remove(p)
			}
		}
		_, _ = m.run.Run(ctx, "systemctl", "daemon-reload")
	}
	if _, err := m.run.Run(ctx, "php-fpm"+s.Minor, "--test", "--fpm-config", confPath(s.Name)); err != nil {
		restore()
		return fmt.Errorf("php-fpm từ chối cấu hình: %w", err)
	}
	if _, err := m.run.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		restore()
		return err
	}
	if _, err := m.run.Run(ctx, "systemctl", "enable", UnitName(s.Name)); err != nil {
		restore()
		return err
	}
	if _, err := m.run.Run(ctx, "systemctl", "restart", UnitName(s.Name)); err != nil {
		// What php-fpm said, for the error message (journald keeps it).
		why := ""
		if res, jerr := m.run.Run(ctx, "journalctl", "-u", UnitName(s.Name), "-n", "8", "-o", "cat", "--no-pager"); jerr == nil {
			why = strings.Join(strings.Fields(strings.ReplaceAll(res.Stdout, "\n", " | ")), " ")
		}
		if len(why) > 600 {
			why = why[len(why)-600:]
		}
		restore()
		if len(prev) > 0 {
			_, _ = m.run.Run(ctx, "systemctl", "restart", UnitName(s.Name))
		} else {
			_, _ = m.run.Run(ctx, "systemctl", "disable", "--now", UnitName(s.Name))
		}
		if why != "" {
			return fmt.Errorf("PHP của website không khởi động được: %s", why)
		}
		return fmt.Errorf("PHP của website không khởi động được (xem nhật ký): %w", err)
	}
	return nil
}

// Action starts, stops, restarts or reloads a website's php-fpm.
func (m *Manager) Action(ctx context.Context, site, action string) error {
	if m.Dry {
		return nil
	}
	switch action {
	case "start", "stop", "restart", "reload", "try-restart":
	default:
		return errors.New("hành động không hợp lệ")
	}
	_, err := m.run.Run(ctx, "systemctl", action, UnitName(site))
	return err
}

// DeleteSite stops a website's php-fpm and removes its service, files and
// account. The caller gives the folder back to root first.
func (m *Manager) DeleteSite(ctx context.Context, site string) error {
	if !reSite.MatchString(site) {
		return errors.New("tên website không hợp lệ")
	}
	if m.Dry {
		return nil
	}
	_, _ = m.run.Run(ctx, "systemctl", "disable", "--now", UnitName(site))
	if err := os.Remove(unitPath(site)); err != nil && !os.IsNotExist(err) {
		return err
	}
	_, _ = m.run.Run(ctx, "systemctl", "daemon-reload")
	_, _ = m.run.Run(ctx, "systemctl", "reset-failed", UnitName(site))
	for _, d := range []string{filepath.Join(ConfDir, site), filepath.Join(StateDir, site), filepath.Join(LogDir, site)} {
		_ = os.RemoveAll(d)
	}
	u := UserName(site)
	if _, err := user.Lookup(u); err == nil {
		if _, err := m.run.Run(ctx, "userdel", u); err != nil {
			return fmt.Errorf("xóa user %s: %w", u, err)
		}
	}
	// nginx is a member, so userdel leaves the group behind.
	if _, err := user.LookupGroup(u); err == nil {
		_, _ = m.run.Run(ctx, "groupdel", u)
	}
	return nil
}
