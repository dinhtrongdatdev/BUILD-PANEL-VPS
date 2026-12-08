// Command vpanel is the whole panel in one binary: the two long-running
// tiers (web, core), the installer (setup) and the rescue commands.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"vpanel/internal/cli"
	"vpanel/internal/core"
	"vpanel/internal/setup"
	"vpanel/internal/sysupdate"
	"vpanel/internal/update"
	"vpanel/internal/version"
	"vpanel/internal/web"
)

const usage = `VPanel %s

Dịch vụ (do systemd chạy):
  vpanel core                 tầng đặc quyền (root, chỉ nghe unix socket)
  vpanel web                  tầng web (user thường, HTTPS)

Cài đặt:
  vpanel setup [--port N] [--entrance S] [--user S] [--no-firewall] [--no-tune]

Cứu hộ (chạy bằng root trên chính VPS):
  vpanel doctor               tự kiểm tra bản cài (dịch vụ, tách quyền, tường lửa, HTTPS)
  vpanel info                 xem địa chỉ panel, tài khoản, vân tay chứng chỉ
  vpanel reset-password       sinh mật khẩu mới cho tài khoản quản trị
  vpanel reset-2fa            xóa 2FA để thiết lập lại
  vpanel set-port <port>      đổi port của panel
  vpanel set-entrance [path]  đổi đường dẫn bí mật (bỏ trống = ngẫu nhiên, "-" = đọc từ stdin)
  vpanel unban <ip>           gỡ chặn một địa chỉ IP
  vpanel firewall status|confirm|rollback|disable
  vpanel firewall apply [--confirm GIÂY]   nạp lại; tự khôi phục nếu không xác nhận
  vpanel version
`

// runDev runs both tiers in one process on a developer machine: plain HTTP
// on 127.0.0.1:8787, all state under ./.devdata, peer checks off. It exists
// to work on the UI and is refused as root so it cannot end up on a server.
func runDev(ctx context.Context, log *slog.Logger) error {
	if os.Geteuid() == 0 {
		return errors.New("vpanel dev không chạy bằng root")
	}
	os.Setenv("VPANEL_DEV", "1")
	if os.Getenv("VPANEL_DEV_DIR") == "" {
		os.Setenv("VPANEL_DEV_DIR", ".devdata")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errc := make(chan error, 2)
	go func() { errc <- core.Run(ctx, log.With("tier", "core")) }()
	go func() { errc <- web.Run(ctx, log.With("tier", "web")) }()
	err := <-errc
	cancel()
	return err
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, usage, version.Version)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// systemd adds timestamps and the unit name, so keep lines bare.
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelInfo,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey && os.Getenv("JOURNAL_STREAM") != "" {
				return slog.Attr{}
			}
			return a
		},
	}))

	var err error
	switch cmd := os.Args[1]; cmd {
	case "core":
		err = core.Run(ctx, log.With("tier", "core"))
	case "web":
		err = web.Run(ctx, log.With("tier", "web"))
	case "setup":
		fs := flag.NewFlagSet("setup", flag.ExitOnError)
		var opt setup.Options
		fs.IntVar(&opt.Port, "port", 0, "port của panel (mặc định: ngẫu nhiên)")
		fs.StringVar(&opt.Entrance, "entrance", "", "đường dẫn bí mật (mặc định: ngẫu nhiên; \"-\" = đọc từ stdin)")
		fs.StringVar(&opt.Username, "user", "", "tên tài khoản quản trị (mặc định: admin)")
		fs.BoolVar(&opt.NoFirewall, "no-firewall", false, "không đụng tới tường lửa")
		fs.BoolVar(&opt.NoTune, "no-tune", false, "không chỉnh sysctl/swap/journald")
		_ = fs.Parse(os.Args[2:])
		if opt.Entrance == "-" {
			// From standard input, so it never shows in the process list.
			if _, serr := fmt.Fscanln(os.Stdin, &opt.Entrance); serr != nil {
				fmt.Fprintln(os.Stderr, "Lỗi: không đọc được đường dẫn bí mật từ đầu vào chuẩn")
				os.Exit(1)
			}
		}
		err = setup.Run(ctx, opt, os.Stdout)
	case "dev":
		err = runDev(ctx, log)
	case "apt-upgrade":
		// Run by the core through systemd-run; not meant to be typed.
		if os.Geteuid() != 0 {
			err = errors.New("apt-upgrade chỉ do panel chạy (root)")
			break
		}
		err = sysupdate.Upgrade(ctx, len(os.Args) > 2 && os.Args[2] == "--security-only")
	case "update-finish":
		// Run by the core through systemd-run, from the previous binary;
		// not meant to be typed.
		fs := flag.NewFlagSet("update-finish", flag.ExitOnError)
		from := fs.String("from", "", "")
		to := fs.String("to", "", "")
		actor := fs.String("actor", "", "")
		_ = fs.Parse(os.Args[2:])
		if os.Geteuid() != 0 || *to == "" {
			err = errors.New("update-finish chỉ do panel chạy (root, --to)")
			break
		}
		err = update.Finish(ctx, *from, *to, *actor, os.Stdout)
	case "version", "--version", "-v":
		fmt.Println(version.Version)
	case "help", "--help", "-h":
		fmt.Printf(usage, version.Version)
	default:
		err = cli.Run(ctx, os.Args[1:], os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Lỗi:", err)
		os.Exit(1)
	}
}
