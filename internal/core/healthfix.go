package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"vpanel/internal/goapp"
	"vpanel/internal/health"
	"vpanel/internal/jobs"
	"vpanel/internal/pkgs"
	"vpanel/internal/rpc"
	"vpanel/internal/sysinfo"
)

// Repairs for health checks ("Chạy ngay" on the health page). A check names
// one by ID; the work is fixed here, and nothing the caller sends reaches a
// command line. Each runs as a job so the page can show what it did.

func (c *Core) healthFix(ctx context.Context, call *rpc.Call, req *rpc.HealthFixReq) (*rpc.JobStartResp, error) {
	var title string
	var fn func(context.Context, jobs.Log) error
	switch req.ID {
	case health.FixTimeSync:
		title, fn = "Đồng bộ đồng hồ hệ thống", c.fixTimeSync
	case health.FixFirewallApply:
		title, fn = "Nạp lại tường lửa", c.fixFirewall
	default:
		return nil, rpc.Invalid("Không có cách sửa tự động này")
	}
	if c.dev {
		return nil, rpc.Invalid("Máy phát triển không chạy thao tác sửa lỗi")
	}
	run := func(ctx context.Context, log jobs.Log) error {
		err := fn(ctx, log)
		// Before the job shows as finished: the page reads the checks
		// again then, and must not get the evaluation from before the fix.
		c.mon.invalidate()
		return err
	}
	j, err := c.jobs.Start("fix", "fix:"+req.ID, title, run, func(err error) {
		d := title
		if err != nil {
			d += ": " + firstLineOf(err)
		}
		c.record(context.Background(), call, "health.fix", req.ID, d, err == nil)
	})
	if err != nil {
		return nil, dbFail(err)
	}
	return &rpc.JobStartResp{Job: j}, nil
}

// inContainer: OpenVZ and LXC guests share the host's kernel clock.
func (c *Core) inContainer(ctx context.Context) bool {
	if _, err := c.run.Run(ctx, "systemd-detect-virt", "--container", "--quiet"); err == nil {
		return true
	}
	_, err := os.Stat("/proc/vz/veinfo")
	return err == nil
}

// clockCause says why the clock is not synchronised.
func (c *Core) clockCause(ctx context.Context) string {
	if c.inContainer(ctx) {
		return health.ClockContainer
	}
	res, err := c.run.Run(ctx, "timedatectl", "show", "-p", "NTP", "-p", "CanNTP")
	if err != nil {
		return ""
	}
	m := goapp.ParseShow(res.Stdout)
	switch {
	case m["CanNTP"] == "no":
		// timedatectl set-ntp answers "NTP not supported" here.
		return health.ClockNoService
	case m["NTP"] == "yes":
		return health.ClockWaiting
	case m["NTP"] == "no":
		return health.ClockOff
	}
	return ""
}

// ntpUnits are the NTP clients timedated knows, in the order to prefer.
var ntpUnits = []string{"systemd-timesyncd.service", "chrony.service", "chronyd.service", "ntpsec.service", "ntp.service"}

// ntpUnit is the NTP client to restart: the one running, or else the first
// installed.
func (c *Core) ntpUnit(ctx context.Context) string {
	st := c.unitStates(ctx, ntpUnits)
	first := ""
	for _, u := range ntpUnits {
		m := st[u]
		if m == nil || m["LoadState"] != "loaded" {
			continue
		}
		if m["ActiveState"] == "active" || m["ActiveState"] == "activating" {
			return u
		}
		if first == "" {
			first = u
		}
	}
	return first
}

func (c *Core) fixTimeSync(ctx context.Context, log jobs.Log) error {
	if c.inContainer(ctx) {
		return errors.New("VPS chạy dạng container: đồng hồ do máy chủ vật lý quản lý, không đồng bộ được từ bên trong. Hãy báo nhà cung cấp VPS")
	}
	if !c.run.Has("timedatectl") {
		return errors.New("máy không có timedatectl (systemd)")
	}
	if c.clockCause(ctx) == health.ClockNoService {
		log.Printf("Chưa có dịch vụ đồng bộ giờ.")
		pk := pkgs.New(c.run)
		if _, ok := pk.Installed(ctx, "chrony"); ok {
			log.Printf("$ systemctl enable --now chrony")
			if _, err := c.run.Run(ctx, "systemctl", "enable", "--now", "chrony.service"); err != nil {
				return fmt.Errorf("không bật được chrony: %s", firstLineOf(err))
			}
		} else if err := pk.Install(ctx, log, "systemd-timesyncd"); err != nil {
			// Old package lists point at versions the mirror no longer has.
			log.Printf("Cài chưa được, cập nhật danh sách gói rồi thử lại.")
			if err := pk.Update(ctx, log); err != nil {
				return fmt.Errorf("apt-get update: %s", firstLineOf(err))
			}
			if err := pk.Install(ctx, log, "systemd-timesyncd"); err != nil {
				return fmt.Errorf("không cài được systemd-timesyncd: %s", firstLineOf(err))
			}
		}
	}
	log.Printf("$ timedatectl set-ntp true")
	if _, err := c.run.Run(ctx, "timedatectl", "set-ntp", "true"); err != nil {
		return fmt.Errorf("timedatectl set-ntp true: %s", firstLineOf(err))
	}
	if u := c.ntpUnit(ctx); u != "" {
		log.Printf("$ systemctl restart %s", u)
		if _, err := c.run.Run(ctx, "systemctl", "restart", u); err != nil {
			return fmt.Errorf("không khởi động lại được %s: %s", u, firstLineOf(err))
		}
	}
	log.Printf("Chờ đồng hồ đồng bộ (tối đa 60 giây)…")
	for range 30 {
		if synced, known := sysinfo.ClockSynced(); known && synced {
			log.Printf("Đồng hồ đã đồng bộ.")
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	log.Printf("$ timedatectl timesync-status")
	if res, err := c.run.Run(ctx, "timedatectl", "timesync-status"); err == nil {
		_, _ = log.Write([]byte(res.Stdout))
	}
	return errors.New("đã bật đồng bộ giờ nhưng sau 60 giây đồng hồ vẫn chưa đồng bộ: VPS có thể không tới được máy chủ NTP (UDP port 123 ra ngoài bị chặn)")
}

func (c *Core) fixFirewall(ctx context.Context, log jobs.Log) error {
	if c.fw.Pending() {
		return errors.New("có thay đổi tường lửa đang chờ xác nhận: xác nhận hoặc hoàn tác trong trang Bảo mật trước")
	}
	cfg, ok, err := FirewallConfig(ctx, c.db)
	if err != nil {
		return err
	}
	if !ok || len(cfg.SSHPorts) == 0 || cfg.PanelPort == 0 {
		return errors.New("chưa có cấu hình tường lửa: chạy vpanel setup")
	}
	if !c.fw.Available() {
		log.Printf("Chưa có nftables.")
		if err := pkgs.New(c.run).Install(ctx, log, "nftables"); err != nil {
			return fmt.Errorf("không cài được nftables: %s", firstLineOf(err))
		}
	}
	log.Printf("$ vpanel firewall apply")
	log.Printf("%s", policySummary(cfg))
	if err := c.fw.Apply(ctx, cfg, 0); err != nil {
		return err
	}
	c.restoreBans(ctx)
	if !c.fw.Active(ctx) {
		return errors.New("đã nạp nhưng tường lửa vẫn chưa hoạt động")
	}
	log.Printf("Tường lửa đã hoạt động.")
	return nil
}
