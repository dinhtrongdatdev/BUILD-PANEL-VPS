package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"vpanel/internal/clocksync"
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
	unit := c.ntpUnit(ctx)
	if err := c.restartUnit(ctx, log, unit); err != nil {
		return err
	}
	if synced, err := waitClockSynced(ctx, log, 30*time.Second); synced || err != nil {
		return err
	}

	// Not synchronised: find out whether NTP gets through at all. A VPS
	// with a broken IPv6 route has the NTP client wait on IPv6 addresses
	// first; it is pointed at IPv4 addresses that answer.
	log.Printf("Chưa đồng bộ được. Thử hỏi giờ các máy chủ NTP qua IPv4…")
	ok := clocksync.NTPAnswering(ctx, clocksync.NTPServers, 4)
	if len(ok) > 0 && unit == "systemd-timesyncd.service" {
		log.Printf("Máy chủ NTP trả lời qua IPv4: %s", strings.Join(ok, ", "))
		log.Printf("Ghi %s (chỉ dùng các địa chỉ IPv4 này)", timesyncdDropIn)
		if err := writeTimesyncdDropIn(ok); err != nil {
			return err
		}
		if err := c.restartUnit(ctx, log, unit); err != nil {
			return err
		}
		if synced, err := waitClockSynced(ctx, log, 45*time.Second); synced || err != nil {
			return err
		}
	} else if len(ok) == 0 {
		log.Printf("Không máy chủ NTP nào trả lời qua UDP port 123: nhà cung cấp VPS nhiều khả năng chặn NTP.")
	}

	// NTP does not work here: keep the clock right against HTTPS sites.
	log.Printf("Lấy giờ chuẩn qua HTTPS (%s)…", strings.Join(clocksync.HTTPSSites, ", "))
	off, err := c.syncClockByHTTPS(ctx)
	if err != nil {
		return err
	}
	log.Printf("Đồng hồ lệch %.1f giây so với giờ chuẩn; đã chỉnh lại.", off.Seconds())
	log.Printf("Panel sẽ tự kiểm tra và chỉnh lại giờ qua HTTPS mỗi 30 phút.")
	return nil
}

const timesyncdDropIn = "/etc/systemd/timesyncd.conf.d/vpanel.conf"

func writeTimesyncdDropIn(ips []string) error {
	if err := os.MkdirAll(filepath.Dir(timesyncdDropIn), 0o755); err != nil {
		return err
	}
	body := "# Written by VPanel: NTP servers that answer over IPv4.\n[Time]\nNTP=" + strings.Join(ips, " ") + "\n"
	return os.WriteFile(timesyncdDropIn, []byte(body), 0o644)
}

func (c *Core) restartUnit(ctx context.Context, log jobs.Log, unit string) error {
	if unit == "" {
		return nil
	}
	log.Printf("$ systemctl restart %s", unit)
	if _, err := c.run.Run(ctx, "systemctl", "restart", unit); err != nil {
		return fmt.Errorf("không khởi động lại được %s: %s", unit, firstLineOf(err))
	}
	return nil
}

func waitClockSynced(ctx context.Context, log jobs.Log, max time.Duration) (bool, error) {
	log.Printf("Chờ đồng hồ đồng bộ (tối đa %.0f giây)…", max.Seconds())
	for end := time.Now().Add(max); time.Now().Before(end); {
		if synced, known := sysinfo.ClockSynced(); known && synced {
			log.Printf("Đồng hồ đã đồng bộ.")
			return true, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return false, nil
}

// ---- the clock kept right over HTTPS ----

const (
	httpsClockEvery = 30 * time.Minute
	// httpsClockFresh: how long a check counts for the health page.
	httpsClockFresh = time.Hour
	// Offsets smaller than this are left alone.
	httpsClockSlack = time.Second
)

// syncClockByHTTPS measures the offset against HTTPS sites and steps the
// clock when it is more than a second off. It returns the offset found.
func (c *Core) syncClockByHTTPS(ctx context.Context) (time.Duration, error) {
	off, err := clocksync.HTTPSOffset(ctx, clocksync.HTTPSSites)
	if err != nil {
		return 0, err
	}
	if off > httpsClockSlack || off < -httpsClockSlack {
		if err := sysinfo.StepClock(off); err != nil {
			return off, fmt.Errorf("không chỉnh được đồng hồ: %w", err)
		}
		c.log.Info("clock stepped over HTTPS", "offset", off.String())
	}
	c.mon.mu.Lock()
	c.mon.httpsClockAt = time.Now()
	c.mon.mu.Unlock()
	c.mon.invalidate()
	return off, nil
}

// watchClock keeps the clock right over HTTPS while NTP is switched on but
// does not synchronise it (UDP 123 blocked). A clock whose NTP the
// administrator switched off is left alone.
func (c *Core) watchClock(ctx context.Context) {
	if c.dev {
		return
	}
	t := time.NewTicker(httpsClockEvery)
	defer t.Stop()
	first := time.After(2 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-first:
		case <-t.C:
		}
		if synced, known := sysinfo.ClockSynced(); !known || synced || c.clockCause(ctx) != health.ClockWaiting {
			continue
		}
		if _, err := c.syncClockByHTTPS(ctx); err != nil {
			c.log.Warn("clock check over HTTPS failed", "err", err)
		}
	}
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
