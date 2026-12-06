// Package setup turns a blank server into one running the panel. It is the
// body of `vpanel setup` and is safe to run again: every step checks what is
// already there.
package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"vpanel/internal/config"
	"vpanel/internal/core"
	"vpanel/internal/doctor"
	"vpanel/internal/execx"
	"vpanel/internal/firewall"
	"vpanel/internal/store"
	"vpanel/internal/sysinfo"
	"vpanel/internal/tuner"
	"vpanel/internal/version"
)

type Options struct {
	Port       int
	Entrance   string
	Username   string
	NoFirewall bool // leave the host firewall alone
	NoTune     bool // skip sysctl, swap and journald changes
}

type runner struct {
	ctx   context.Context
	out   io.Writer
	run   *execx.Runner
	paths config.Paths
	warns []string
}

func (r *runner) step(format string, a ...any) { fmt.Fprintf(r.out, "  • "+format+"\n", a...) }

func (r *runner) warn(format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	r.warns = append(r.warns, msg)
	fmt.Fprintf(r.out, "  ! %s\n", msg)
}

// Run performs the installation.
func Run(ctx context.Context, opt Options, out io.Writer) error {
	if runtime.GOOS != "linux" {
		return errors.New("vpanel setup chỉ chạy trên Linux")
	}
	if os.Geteuid() != 0 {
		return errors.New("vpanel setup phải chạy bằng root (sudo)")
	}
	if config.DevMode() {
		return errors.New("không chạy setup trong chế độ phát triển")
	}
	r := &runner{ctx: ctx, out: out, run: core.NewRunner(), paths: config.Load()}

	fmt.Fprintf(out, "VPanel %s — thiết lập\n", version.Version)
	id, ver := sysinfo.OSRelease()
	if id != "ubuntu" || (ver != "24.04" && ver != "26.04") {
		r.warn("hệ điều hành %s %s chưa được kiểm thử (hỗ trợ chính thức: Ubuntu 24.04 / 26.04)", id, ver)
	}

	if err := r.account(); err != nil {
		return err
	}
	if err := r.dirs(); err != nil {
		return err
	}

	db, err := store.Open(r.paths.DB())
	if err != nil {
		return fmt.Errorf("mở cơ sở dữ liệu: %w", err)
	}
	defer db.Close()

	res, err := core.Bootstrap(ctx, db, core.BootstrapOptions{Port: opt.Port, Entrance: opt.Entrance, Username: opt.Username})
	if err != nil {
		return fmt.Errorf("khởi tạo panel: %w", err)
	}
	var plan tuner.Plan
	var hw tuner.Hardware
	if _, err := db.SettingJSON(ctx, store.KeyPlan, &plan); err != nil {
		return err
	}
	if _, err := db.SettingJSON(ctx, store.KeyHardware, &hw); err != nil {
		return err
	}
	disk := "SSD"
	if hw.Rotational {
		disk = "HDD"
	}
	r.step("phần cứng: %d CPU, %d MB RAM, đĩa %d GB (%s)", hw.Cores, hw.MemTotalMB, hw.DiskTotalGB, disk)

	if err := r.units(plan); err != nil {
		return err
	}
	if !opt.NoTune {
		r.tune(plan)
	}
	r.autoUpgrades()

	fwPending := false
	if !opt.NoFirewall {
		if fwPending, err = r.firewall(db, res.Port); err != nil {
			// The panel is still usable without it; say so loudly instead
			// of leaving a half-installed system.
			r.warn("CHƯA BẬT ĐƯỢC TƯỜNG LỬA: %v. Sửa xong chạy: vpanel firewall apply", firstLine(err))
			fwPending = false
		}
	}

	if err := db.SetSetting(ctx, store.KeySetupVersion, version.Version); err != nil {
		return err
	}
	db.Close()

	if _, err := r.run.Run(ctx, "systemctl", "enable", "vpanel-core.service", "vpanel-web.service"); err != nil {
		return fmt.Errorf("bật dịch vụ: %w", err)
	}
	if _, err := r.run.Run(ctx, "systemctl", "restart", "vpanel-core.service"); err != nil {
		return fmt.Errorf("khởi động vpanel-core: %w", err)
	}
	if _, err := r.run.Run(ctx, "systemctl", "restart", "vpanel-web.service"); err != nil {
		return fmt.Errorf("khởi động vpanel-web: %w", err)
	}
	r.step("dịch vụ vpanel-core và vpanel-web đã chạy")

	// Last step: check the result from the inside, so a problem shows up
	// here and not at the first login attempt.
	waitListening(ctx, res.Port, 20*time.Second)
	fmt.Fprintf(out, "\nTự kiểm tra bản cài (chạy lại bất cứ lúc nào: vpanel doctor)\n")
	if db2, err := store.Open(r.paths.DB()); err == nil {
		if n := doctor.Run(ctx, db2, out); n > 0 {
			r.warn("%d mục tự kiểm tra không đạt — xem danh sách phía trên", n)
		}
		db2.Close()
	}

	r.summary(res, fwPending)
	return nil
}

// waitListening blocks until something accepts TCP on the local port, or
// the timeout passes.
func waitListening(ctx context.Context, port int, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(port))
	for time.Now().Before(deadline) && ctx.Err() == nil {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			c.Close()
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// account creates the unprivileged user the web tier runs as.
func (r *runner) account() error {
	if _, err := user.Lookup(config.WebUser); err == nil {
		return nil
	}
	if _, err := r.run.Run(r.ctx, "useradd", "--system", "--user-group", "--no-create-home",
		"--home-dir", "/nonexistent", "--shell", "/usr/sbin/nologin", config.WebUser); err != nil {
		return fmt.Errorf("tạo user %s: %w", config.WebUser, err)
	}
	r.step("đã tạo user hệ thống %s (không có shell, không có quyền)", config.WebUser)
	return nil
}

func (r *runner) dirs() error {
	for _, d := range []struct {
		path string
		mode os.FileMode
	}{
		{r.paths.ConfDir, 0o700},
		{r.paths.DataDir, 0o700},
		{r.paths.LogDir, 0o750},
	} {
		if err := os.MkdirAll(d.path, d.mode); err != nil {
			return err
		}
		if err := os.Chmod(d.path, d.mode); err != nil {
			return err
		}
		if err := os.Chown(d.path, 0, 0); err != nil {
			return err
		}
	}
	return nil
}

func writeIfChanged(path, content string, mode os.FileMode) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && string(old) == content {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	tmp := path + ".vpanel-tmp"
	if err := os.WriteFile(tmp, []byte(content), mode); err != nil {
		return false, err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return false, err
	}
	return true, os.Rename(tmp, path)
}

// units installs the binary and the three systemd units.
func (r *runner) units(plan tuner.Plan) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return err
	}
	if self != BinPath {
		data, err := os.ReadFile(self)
		if err != nil {
			return err
		}
		tmp := BinPath + ".new"
		if err := os.WriteFile(tmp, data, 0o755); err != nil {
			return err
		}
		if err := os.Rename(tmp, BinPath); err != nil {
			return err
		}
		r.step("đã cài binary vào %s", BinPath)
	}
	if err := os.Chown(BinPath, 0, 0); err != nil {
		return err
	}
	if err := os.Chmod(BinPath, 0o755); err != nil {
		return err
	}
	for name, tpl := range map[string]string{
		"vpanel-core.service":     coreUnit,
		"vpanel-web.service":      webUnit,
		"vpanel-firewall.service": firewallUnit,
	} {
		content, err := render(tpl, plan)
		if err != nil {
			return err
		}
		if _, err := writeIfChanged("/etc/systemd/system/"+name, content, 0o644); err != nil {
			return err
		}
	}
	if _, err := r.run.Run(r.ctx, "systemctl", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %w", err)
	}
	r.step("đã cài unit systemd (core: root; web: user %s, sandbox)", config.WebUser)
	return nil
}

func inContainer() bool {
	if _, err := os.Stat("/run/systemd/container"); err == nil {
		return true
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	return false
}

// tune applies kernel, swap and journald settings sized for this machine.
// Nothing here is essential, so failures are reported and skipped.
func (r *runner) tune(plan tuner.Plan) {
	if content, err := render(sysctlConf, plan); err == nil {
		const path = "/etc/sysctl.d/90-vpanel.conf"
		if _, err := writeIfChanged(path, content, 0o644); err != nil {
			r.warn("không ghi được %s: %v", path, err)
		} else if _, err := r.run.Run(r.ctx, "sysctl", "-e", "-q", "-p", path); err != nil {
			r.warn("một số tham số kernel không áp dụng được (thường gặp trong container): %v", firstLine(err))
		} else {
			r.step("đã áp dụng sysctl bảo mật + BBR")
		}
	}

	if mb := plan.Kernel.SwapfileMB; mb > 0 && !inContainer() {
		if err := r.swapfile(mb); err != nil {
			r.warn("không tạo được swapfile: %v", firstLine(err))
		}
	}

	if content, err := render(journaldConf, plan); err == nil {
		const path = "/etc/systemd/journald.conf.d/90-vpanel.conf"
		if changed, err := writeIfChanged(path, content, 0o644); err != nil {
			r.warn("không ghi được %s: %v", path, err)
		} else if changed {
			if _, err := r.run.Run(r.ctx, "systemctl", "restart", "systemd-journald.service"); err != nil {
				r.warn("không khởi động lại được journald: %v", firstLine(err))
			} else {
				r.step("giới hạn log hệ thống ở %d MB", plan.Journald.SystemMaxUseMB)
			}
		}
	}
}

func firstLine(err error) string {
	s := err.Error()
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

const swapPath = "/swapfile"

func (r *runner) swapfile(mb int) error {
	if _, err := os.Stat(swapPath); err == nil {
		return nil // something already lives there; leave it alone
	}
	if _, err := r.run.Run(r.ctx, "fallocate", "-l", fmt.Sprintf("%dM", mb), swapPath); err != nil {
		os.Remove(swapPath)
		return err
	}
	if err := os.Chmod(swapPath, 0o600); err != nil {
		os.Remove(swapPath)
		return err
	}
	if _, err := r.run.Run(r.ctx, "mkswap", swapPath); err != nil {
		os.Remove(swapPath)
		return err
	}
	if _, err := r.run.Run(r.ctx, "swapon", swapPath); err != nil {
		os.Remove(swapPath)
		return err
	}
	fstab, err := os.ReadFile("/etc/fstab")
	if err != nil {
		return err
	}
	if !strings.Contains(string(fstab), swapPath) {
		f, err := os.OpenFile("/etc/fstab", os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		prefix := ""
		if len(fstab) > 0 && fstab[len(fstab)-1] != '\n' {
			prefix = "\n"
		}
		if _, err := fmt.Fprintf(f, "%s%s none swap sw 0 0\n", prefix, swapPath); err != nil {
			return err
		}
	}
	r.step("đã tạo swapfile %d MB (VPS ít RAM, chưa có swap)", mb)
	return nil
}

func (r *runner) autoUpgrades() {
	if _, err := os.Stat("/usr/bin/unattended-upgrade"); err != nil {
		r.warn("chưa cài unattended-upgrades nên chưa bật tự cập nhật bảo mật")
		return
	}
	const path = "/etc/apt/apt.conf.d/20auto-upgrades"
	if _, err := writeIfChanged(path, autoUpgradesConf, 0o644); err != nil {
		r.warn("không ghi được %s: %v", path, err)
		return
	}
	r.step("đã bật tự động cài bản vá bảo mật")
}

// sshPorts gathers every port SSH is configured for or currently using.
// proven is true when at least one comes from a live sshd socket.
func (r *runner) sshPorts() (ports []int, proven bool) {
	var conf []int
	if b, err := os.ReadFile("/etc/ssh/sshd_config"); err == nil {
		conf = append(conf, portsFromSSHDConfig(string(b))...)
	}
	if files, err := filepath.Glob("/etc/ssh/sshd_config.d/*.conf"); err == nil {
		for _, f := range files {
			if b, err := os.ReadFile(f); err == nil {
				conf = append(conf, portsFromSSHDConfig(string(b))...)
			}
		}
	}
	var sock, live []int
	if res, err := r.run.Run(r.ctx, "systemctl", "show", "ssh.socket", "-p", "Listen"); err == nil {
		sock = portsFromSocketUnit(res.Stdout)
	}
	if res, err := r.run.Run(r.ctx, "ss", "-tnpH"); err == nil {
		live = append(live, portsFromSS(res.Stdout)...)
	}
	if res, err := r.run.Run(r.ctx, "ss", "-ltnpH"); err == nil {
		live = append(live, portsFromSS(res.Stdout)...)
	}
	var env []int
	if p := portFromSSHConnection(os.Getenv("SSH_CONNECTION")); p != 0 {
		env = append(env, p)
	}
	ports = uniqPorts(conf, sock, live, env)
	proven = len(live) > 0 || len(env) > 0
	if len(ports) == 0 {
		ports = []int{22}
	}
	return ports, proven
}

// rollbackWindow is how long an unconfirmed first firewall load stays in
// place before the previous state returns.
const rollbackWindow = 5 * time.Minute

// firewall loads the default-deny policy. If the SSH port could not be
// confirmed from a live socket, the change is left pending with an automatic
// rollback, so a wrong guess cannot lock the administrator out.
func (r *runner) firewall(db *store.DB, panelPort int) (pending bool, err error) {
	fw := firewall.NewManager(r.run, r.paths)
	if !fw.Available() {
		r.warn("chưa cài nftables nên chưa bật tường lửa")
		return false, nil
	}
	if _, err := os.Stat("/etc/iptables/rules.v4"); err == nil {
		r.warn("máy có sẵn rule iptables (/etc/iptables/rules.v4). Nếu port 80/443 vẫn bị chặn, hãy gỡ các rule đó")
	}

	ports, proven := r.sshPorts()
	cfg, found, err := core.FirewallConfig(r.ctx, db)
	if err != nil {
		return false, err
	}
	if !found {
		cfg = firewall.Default(ports, panelPort)
	} else {
		// Keep the administrator's rules; only refresh what setup owns.
		cfg.SSHPorts = uniqPorts(cfg.SSHPorts, ports)
		cfg.PanelPort = panelPort
	}
	if cfg, err = cfg.Normalize(); err != nil {
		return false, err
	}

	confirm := time.Duration(0)
	if !proven {
		confirm = rollbackWindow
	}
	err = fw.Apply(r.ctx, cfg, confirm)
	if err != nil && cfg.SSHRateLimit {
		// The per-address SSH limiter is the only optional construct in the
		// ruleset. If this host's nft rejects it, keep the policy without it.
		cfg.SSHRateLimit = false
		if err2 := fw.Apply(r.ctx, cfg, confirm); err2 == nil {
			r.warn("nft trên máy này không nhận luật giới hạn tốc độ SSH (%v); đã bật tường lửa không kèm luật đó", firstLine(err))
			err = nil
		}
	}
	// Remember the policy even if loading failed, so `vpanel firewall apply`
	// has something to retry with.
	if serr := db.SetSettingJSON(r.ctx, store.KeyFirewall, cfg); serr != nil {
		return false, serr
	}
	if err != nil {
		return false, err
	}
	// Only now that our own policy is loaded is it safe to switch ufw off;
	// had the load failed, the machine would still have its old protection.
	// Both filter independently, so ufw (default deny) would otherwise keep
	// blocking the panel port.
	if res, err := r.run.Run(r.ctx, "ufw", "status"); err == nil && strings.Contains(res.Stdout, "Status: active") {
		if _, err := r.run.Run(r.ctx, "ufw", "disable"); err != nil {
			r.warn("không tắt được ufw (nó có thể đang chặn port panel): %v", firstLine(err))
		} else {
			r.step("đã tắt ufw (VPanel quản lý tường lửa bằng nftables)")
		}
	}
	if _, err := r.run.Run(r.ctx, "systemctl", "enable", "vpanel-firewall.service"); err != nil {
		r.warn("không bật được vpanel-firewall.service: %v", firstLine(err))
	}
	// The rules are already in the kernel; starting the unit (it reloads the
	// same file) just makes systemd's view match, so it shows as active now
	// rather than only after the next reboot.
	if confirm == 0 {
		if _, err := r.run.Run(r.ctx, "systemctl", "start", "vpanel-firewall.service"); err != nil {
			r.warn("không khởi động được vpanel-firewall.service: %v", firstLine(err))
		}
	}
	r.step("tường lửa: chặn mọi kết nối vào, chỉ mở web %v, SSH %v, panel %d", cfg.WebPorts, cfg.SSHPorts, cfg.PanelPort)
	return confirm > 0, nil
}

// primaryIP returns the address the default route uses. No packet is sent.
func primaryIP() string {
	c, err := net.Dial("udp", "192.0.2.1:9")
	if err != nil {
		return ""
	}
	defer c.Close()
	if a, ok := c.LocalAddr().(*net.UDPAddr); ok {
		return a.IP.String()
	}
	return ""
}

func (r *runner) summary(res *core.BootstrapResult, fwPending bool) {
	ip := primaryIP()
	host := ip
	if host == "" {
		host = "<IP-VPS>"
	}
	w := r.out
	line := strings.Repeat("═", 62)
	fmt.Fprintf(w, "\n%s\n", line)
	fmt.Fprintf(w, " VPanel đã sẵn sàng\n\n")
	fmt.Fprintf(w, "   Địa chỉ:    https://%s/%s\n", net.JoinHostPort(host, fmt.Sprint(res.Port)), res.Entrance)
	fmt.Fprintf(w, "   Tài khoản:  %s\n", res.Username)
	if res.Password != "" {
		fmt.Fprintf(w, "   Mật khẩu:   %s\n", res.Password)
		fmt.Fprintf(w, "               (chỉ hiện một lần — hãy lưu lại ngay)\n")
	} else {
		fmt.Fprintf(w, "   Mật khẩu:   (giữ nguyên; quên thì chạy: vpanel reset-password)\n")
	}
	fmt.Fprintf(w, "\n   Chứng chỉ tự ký, trình duyệt sẽ cảnh báo. So khớp vân tay SHA-256:\n")
	fmt.Fprintf(w, "   %s\n", res.Fingerprint)
	if a, err := netipPrivate(ip); err == nil && a {
		fmt.Fprintf(w, "\n   %s là IP nội bộ: nếu VPS nằm sau NAT, hãy dùng IP công khai.\n", ip)
	}
	if fwPending {
		fmt.Fprintf(w, "\n   CHÚ Ý: chưa xác định chắc chắn port SSH. Tường lửa sẽ tự gỡ sau %d phút.\n", int(rollbackWindow.Minutes()))
		fmt.Fprintf(w, "   Mở một phiên SSH MỚI; nếu vào được, chạy:  vpanel firewall confirm\n")
	}
	if len(r.warns) > 0 {
		fmt.Fprintf(w, "\n   Cảnh báo trong lúc cài:\n")
		for _, m := range r.warns {
			fmt.Fprintf(w, "    - %s\n", m)
		}
	}
	fmt.Fprintf(w, "\n   Lệnh cứu hộ: vpanel info | reset-password | reset-2fa | unban <ip> | firewall disable\n")
	fmt.Fprintf(w, "%s\n", line)
}

func netipPrivate(ip string) (bool, error) {
	p := net.ParseIP(ip)
	if p == nil {
		return false, errors.New("no ip")
	}
	return p.IsPrivate(), nil
}
