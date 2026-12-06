// Package cli implements the rescue commands. They run as root on the server
// itself and work directly on the database, so they still function when the
// panel is unreachable or the administrator is locked out.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"vpanel/internal/audit"
	"vpanel/internal/auth"
	"vpanel/internal/config"
	"vpanel/internal/core"
	"vpanel/internal/doctor"
	"vpanel/internal/firewall"
	"vpanel/internal/store"
	"vpanel/internal/validate"
)

type env struct {
	ctx   context.Context
	out   io.Writer
	paths config.Paths
	db    *store.DB
	fw    *firewall.Manager
}

func open(ctx context.Context, out io.Writer) (*env, error) {
	if !config.DevMode() && os.Geteuid() != 0 {
		return nil, errors.New("lệnh này phải chạy bằng root (sudo)")
	}
	paths := config.Load()
	if _, err := os.Stat(paths.DB()); err != nil {
		return nil, errors.New("panel chưa được cài: chạy `vpanel setup` trước")
	}
	db, err := store.Open(paths.DB())
	if err != nil {
		return nil, err
	}
	run := core.NewRunner()
	return &env{ctx: ctx, out: out, paths: paths, db: db, fw: firewall.NewManager(run, paths)}, nil
}

func (e *env) audit(action, target, detail string) {
	_ = audit.New(e.db.DB).Append(e.ctx, audit.Entry{Actor: "cli", IP: "local", Action: action, Target: target, Detail: detail, OK: true})
}

func (e *env) restartWeb() {
	run := core.NewRunner()
	if !run.Has("systemctl") {
		return
	}
	if _, err := run.Run(e.ctx, "systemctl", "restart", "vpanel-web.service"); err != nil {
		fmt.Fprintf(e.out, "Không khởi động lại được vpanel-web: %v\n", err)
	}
}

// firstUser returns the (single) admin account, or the named one.
func (e *env) userID(name string) (int64, string, error) {
	var id int64
	var username string
	var err error
	if name == "" {
		err = e.db.QueryRowContext(e.ctx, "SELECT id, username FROM users ORDER BY id LIMIT 1").Scan(&id, &username)
	} else {
		err = e.db.QueryRowContext(e.ctx, "SELECT id, username FROM users WHERE username = ?", name).Scan(&id, &username)
	}
	if err != nil {
		return 0, "", errors.New("không tìm thấy tài khoản")
	}
	return id, username, nil
}

// Run dispatches a rescue command. args excludes the program name.
func Run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("thiếu lệnh")
	}
	cmd, rest := args[0], args[1:]
	e, err := open(ctx, out)
	if err != nil {
		return err
	}
	defer e.db.Close()

	switch cmd {
	case "info":
		return e.info()
	case "doctor":
		if n := doctor.Run(ctx, e.db, out); n > 0 {
			return fmt.Errorf("%d kiểm tra không đạt", n)
		}
		return nil
	case "reset-password":
		fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
		name := fs.String("user", "", "tài khoản (mặc định: tài khoản quản trị)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		return e.resetPassword(*name)
	case "reset-2fa":
		fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
		name := fs.String("user", "", "tài khoản (mặc định: tài khoản quản trị)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		return e.reset2FA(*name)
	case "set-port":
		if len(rest) != 1 {
			return errors.New("cách dùng: vpanel set-port <port>")
		}
		return e.setPort(rest[0])
	case "set-entrance":
		if len(rest) > 1 {
			return errors.New("cách dùng: vpanel set-entrance [đường-dẫn]  (bỏ trống để sinh ngẫu nhiên)")
		}
		v := ""
		if len(rest) == 1 {
			v = rest[0]
		}
		if v == "-" {
			// Read it from standard input so it never appears in the
			// process list, where other local users could see it.
			if v, err = readSecretLine(os.Stdin); err != nil {
				return err
			}
		}
		return e.setEntrance(v)
	case "unban":
		if len(rest) != 1 {
			return errors.New("cách dùng: vpanel unban <ip>")
		}
		if err := core.Unban(ctx, e.db, e.fw, rest[0]); err != nil {
			return err
		}
		e.audit("firewall.unban", rest[0], "")
		fmt.Fprintf(out, "Đã gỡ chặn %s\n", rest[0])
		return nil
	case "firewall":
		if len(rest) < 1 {
			return errors.New(firewallUsage)
		}
		return e.firewall(rest[0], rest[1:])
	}
	return fmt.Errorf("lệnh không tồn tại: %s", cmd)
}

// readSecretLine reads one line from r, without the line ending.
func readSecretLine(r io.Reader) (string, error) {
	buf := make([]byte, 0, 64)
	one := make([]byte, 1)
	for len(buf) < 256 {
		n, err := r.Read(one)
		if n == 1 {
			if one[0] == '\n' {
				break
			}
			if one[0] != '\r' {
				buf = append(buf, one[0])
			}
		}
		if err != nil {
			break
		}
	}
	if len(buf) == 0 {
		return "", errors.New("không đọc được giá trị từ đầu vào chuẩn")
	}
	return string(buf), nil
}

func (e *env) info() error {
	port, _, _ := e.db.Setting(e.ctx, store.KeyPanelPort)
	ent, _, _ := e.db.Setting(e.ctx, store.KeyEntrance)
	cert, _, _ := e.db.Setting(e.ctx, store.KeyTLSCert)
	fp, _ := core.CertFingerprint(cert)
	_, username, _ := e.userID("")
	fmt.Fprintf(e.out, "Địa chỉ:    https://<IP-VPS>:%s/%s\n", port, ent)
	fmt.Fprintf(e.out, "Tài khoản:  %s\n", username)
	fmt.Fprintf(e.out, "Vân tay chứng chỉ (SHA-256): %s\n", fp)
	state := "tắt"
	if e.fw.Active(e.ctx) {
		state = "bật"
	}
	if e.fw.Pending() {
		state += " (đang chờ xác nhận: vpanel firewall confirm)"
	}
	fmt.Fprintf(e.out, "Tường lửa:  %s\n", state)
	return nil
}

func (e *env) resetPassword(name string) error {
	id, username, err := e.userID(name)
	if err != nil {
		return err
	}
	pw, err := auth.RandomPassword(20)
	if err != nil {
		return err
	}
	plan, err := core.RefreshPlan(e.ctx, e.db)
	if err != nil {
		return err
	}
	hash, err := auth.Hash(pw, auth.Params{
		MemoryKiB: plan.Panel.Argon2MemoryKiB, Time: plan.Panel.Argon2Time, Threads: plan.Panel.Argon2Threads,
	})
	if err != nil {
		return err
	}
	if _, err := e.db.ExecContext(e.ctx, "UPDATE users SET pass_hash = ?, mfa_fails = 0, mfa_locked_until = 0, mfa_locks = 0, updated_at = ? WHERE id = ?", hash, time.Now().Unix(), id); err != nil {
		return err
	}
	if _, err := e.db.ExecContext(e.ctx, "DELETE FROM sessions WHERE user_id = ?", id); err != nil {
		return err
	}
	e.audit("auth.password_reset", username, "đặt lại từ dòng lệnh")
	fmt.Fprintf(e.out, "Tài khoản:     %s\nMật khẩu mới:  %s\n(mọi phiên đăng nhập cũ đã bị hủy)\n", username, pw)
	return nil
}

func (e *env) reset2FA(name string) error {
	id, username, err := e.userID(name)
	if err != nil {
		return err
	}
	if _, err := e.db.ExecContext(e.ctx,
		`UPDATE users SET totp_enabled = 0, totp_secret = '', totp_pending = '', totp_last_counter = 0,
		 recovery = '[]', mfa_fails = 0, mfa_locked_until = 0, mfa_locks = 0, updated_at = ? WHERE id = ?`, time.Now().Unix(), id); err != nil {
		return err
	}
	if _, err := e.db.ExecContext(e.ctx, "DELETE FROM sessions WHERE user_id = ?", id); err != nil {
		return err
	}
	e.audit("auth.2fa_reset", username, "đặt lại từ dòng lệnh")
	fmt.Fprintf(e.out, "Đã xóa 2FA của %s. Lần đăng nhập tới sẽ phải thiết lập lại.\n", username)
	return nil
}

func (e *env) setPort(v string) error {
	port, err := strconv.Atoi(v)
	if err != nil {
		return errors.New("port không hợp lệ")
	}
	if err := validate.UnprivilegedPort(port); err != nil {
		return err
	}
	old, _, _ := e.db.Setting(e.ctx, store.KeyPanelPort)
	if err := e.db.SetSetting(e.ctx, store.KeyPanelPort, strconv.Itoa(port)); err != nil {
		return err
	}
	// Open the new port before the web tier moves to it.
	if cfg, ok, err := core.FirewallConfig(e.ctx, e.db); err != nil {
		return err
	} else if ok {
		cfg.PanelPort = port
		if e.fw.Active(e.ctx) {
			if err := e.fw.Apply(e.ctx, cfg, 0); err != nil {
				_ = e.db.SetSetting(e.ctx, store.KeyPanelPort, old)
				return err
			}
		}
		if err := e.db.SetSettingJSON(e.ctx, store.KeyFirewall, cfg); err != nil {
			return err
		}
	}
	e.audit("panel.set_port", strconv.Itoa(port), "trước đó: "+old)
	e.restartWeb()
	fmt.Fprintf(e.out, "Panel giờ chạy ở port %d\n", port)
	return nil
}

func (e *env) setEntrance(v string) error {
	var err error
	if v == "" {
		if v, err = auth.RandomString(12, auth.AlphaNum); err != nil {
			return err
		}
	}
	if err := validate.Entrance(v); err != nil {
		return err
	}
	if err := e.db.SetSetting(e.ctx, store.KeyEntrance, v); err != nil {
		return err
	}
	e.audit("panel.set_entrance", "", "")
	e.restartWeb()
	fmt.Fprintf(e.out, "Đường dẫn bí mật mới: /%s\n", v)
	return nil
}

const firewallUsage = "cách dùng: vpanel firewall <status|apply [--confirm GIÂY]|confirm|rollback|load|disable>"

func (e *env) firewall(sub string, args []string) error {
	if sub != "apply" && len(args) > 0 {
		return errors.New(firewallUsage)
	}
	switch sub {
	case "status":
		cfg, ok, err := core.FirewallConfig(e.ctx, e.db)
		if err != nil {
			return err
		}
		fmt.Fprintf(e.out, "Đang bật:        %v\n", e.fw.Active(e.ctx))
		fmt.Fprintf(e.out, "Chờ xác nhận:    %v\n", e.fw.Pending())
		if ok {
			fmt.Fprintf(e.out, "Port web:        %v\nPort SSH:        %v\nPort panel:      %d\n", cfg.WebPorts, cfg.SSHPorts, cfg.PanelPort)
		}
		return nil
	case "apply":
		cfg, ok, err := core.FirewallConfig(e.ctx, e.db)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("chưa có cấu hình tường lửa: chạy `vpanel setup`")
		}
		fs := flag.NewFlagSet("firewall apply", flag.ContinueOnError)
		secs := fs.Int("confirm", 0, "tự khôi phục sau số giây này nếu không chạy `vpanel firewall confirm`")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if *secs < 0 || *secs > 3600 {
			return errors.New("--confirm phải nằm trong khoảng 0-3600 giây")
		}
		if err := e.fw.Apply(e.ctx, cfg, time.Duration(*secs)*time.Second); err != nil {
			return err
		}
		e.audit("firewall.apply", "", "từ dòng lệnh")
		if *secs > 0 {
			fmt.Fprintf(e.out, "Đã nạp tường lửa. Sẽ tự khôi phục sau %d giây nếu không chạy: vpanel firewall confirm\n", *secs)
		} else {
			fmt.Fprintln(e.out, "Đã nạp lại tường lửa.")
		}
		return nil
	case "confirm":
		if err := e.fw.Confirm(e.ctx); err != nil {
			return err
		}
		e.audit("firewall.confirm", "", "")
		fmt.Fprintln(e.out, "Đã xác nhận cấu hình tường lửa.")
		return nil
	case "rollback":
		// Also what the automatic rollback timer runs.
		if !e.fw.Pending() {
			fmt.Fprintln(e.out, "Không có thay đổi nào đang chờ.")
			return nil
		}
		if err := e.fw.Rollback(e.ctx); err != nil {
			return err
		}
		e.audit("firewall.rollback", "", "")
		fmt.Fprintln(e.out, "Đã khôi phục cấu hình tường lửa trước đó.")
		return nil
	case "load":
		return e.fw.Load(e.ctx)
	case "disable":
		if err := e.fw.Disable(e.ctx); err != nil {
			return err
		}
		e.audit("firewall.disable", "", "từ dòng lệnh")
		fmt.Fprintln(e.out, "Đã TẮT tường lửa: máy không còn lọc kết nối vào. Bật lại: vpanel firewall apply")
		return nil
	}
	return errors.New(firewallUsage)
}
