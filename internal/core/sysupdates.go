package core

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"vpanel/internal/jobs"
	"vpanel/internal/pkgs"
	"vpanel/internal/rpc"
	"vpanel/internal/sysupdate"
	"vpanel/internal/tail"
	"vpanel/internal/update"
)

// Operating system updates and reboots, from the System page.

const (
	jobKeyAptCheck = "apt:check"
	upgradeUnit    = "vpanel-apt-upgrade"
	rebootUnit     = "vpanel-reboot"
	planMaxAge     = 10 * time.Minute
)

type sysPlan struct {
	mu       sync.Mutex
	at       time.Time
	pkgs     []rpc.PackageUpdate
	removals []string
	err      string
	rebootAt time.Time
}

// plan is apt's current upgrade plan, recomputed when older than planMaxAge
// (it reads the local lists only: cheap, no network).
func (c *Core) aptPlan(ctx context.Context, force bool) (*sysPlan, error) {
	p := c.sys
	p.mu.Lock()
	defer p.mu.Unlock()
	if !force && !p.at.IsZero() && c.now().Sub(p.at) < planMaxAge {
		return p, nil
	}
	if c.dev {
		p.at, p.pkgs, p.removals = c.now(), []rpc.PackageUpdate{}, []string{}
		return p, nil
	}
	pk, rem, err := sysupdate.Simulate(ctx)
	if err != nil {
		p.err = "apt-get không tính được bản cập nhật: " + firstLineOf(err)
		return p, nil
	}
	p.at, p.pkgs, p.removals, p.err = c.now(), pk, rem, ""
	return p, nil
}

// upgradeRunning reports whether the upgrade unit is active.
func (c *Core) upgradeRunning(ctx context.Context) bool {
	if c.dev {
		return false
	}
	_, err := c.run.Run(ctx, "systemctl", "is-active", "--quiet", upgradeUnit+".service")
	return err == nil
}

func (c *Core) sysUpdates(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.SystemUpdates, error) {
	running := c.upgradeRunning(ctx)
	p, err := c.aptPlan(ctx, false)
	if err != nil {
		return nil, err
	}
	out := &rpc.SystemUpdates{OS: sysupdate.OSName(), KernelRunning: sysupdate.KernelRunning(), KernelLatest: sysupdate.KernelLatest(),
		Packages: []rpc.PackageUpdate{}, Removals: []string{}, AutoSecurity: sysupdate.AutoSecurity()}
	out.UptimeSec = c.sampler.Overview(nil).UptimeSec
	if t := sysupdate.ListsAt(); !t.IsZero() {
		out.ListsAt = t.Unix()
	}
	p.mu.Lock()
	out.CheckedAt = p.at.Unix()
	out.Packages = append(out.Packages, p.pkgs...)
	out.Removals = append(out.Removals, p.removals...)
	if !p.rebootAt.IsZero() && p.rebootAt.After(c.now()) {
		out.RebootAt = p.rebootAt.Unix()
	}
	p.mu.Unlock()
	out.Total = len(out.Packages)
	for _, x := range out.Packages {
		if x.Security {
			out.Security++
		}
	}
	out.RebootRequired, out.RebootPackages = sysupdate.RebootRequired()
	if out.KernelLatest != "" && out.KernelRunning != "" && out.KernelLatest != out.KernelRunning {
		out.RebootRequired = true
	}
	out.Check = c.jobs.Latest(jobKeyAptCheck)
	if r, ok := sysupdate.ReadResult(); ok {
		out.Upgrade = rpc.UpgradeState{Mode: r.Mode, Started: r.Started, Finished: r.Finished, OK: r.OK, Error: r.Error, Upgraded: r.Upgraded}
		if r.Finished == 0 && !running {
			out.Upgrade.Error = "Lần cập nhật trước bị dừng giữa chừng (máy tắt hay khởi động lại?). Hãy chạy lại."
		}
	}
	out.Upgrade.Running = running
	return out, nil
}

func (c *Core) sysUpdatesCheck(ctx context.Context, call *rpc.Call, _ *rpc.Empty) (*rpc.JobStartResp, error) {
	if c.upgradeRunning(ctx) {
		return nil, rpc.Invalid("Đang cập nhật hệ thống, đợi xong rồi kiểm tra lại")
	}
	j, err := c.jobs.Start("apt", jobKeyAptCheck, "Kiểm tra bản cập nhật hệ thống",
		func(ctx context.Context, log jobs.Log) error {
			if !c.dev {
				if err := pkgs.New(c.run).Update(ctx, log); err != nil {
					return err
				}
			}
			p, _ := c.aptPlan(ctx, true)
			p.mu.Lock()
			n, sec := len(p.pkgs), 0
			for _, x := range p.pkgs {
				if x.Security {
					sec++
				}
			}
			p.mu.Unlock()
			log.Printf("%d gói có bản mới, %d bản vá bảo mật", n, sec)
			return nil
		}, nil)
	if err != nil {
		return nil, rpc.Invalid("Đang kiểm tra rồi")
	}
	return &rpc.JobStartResp{Job: j}, nil
}

func (c *Core) sysUpgrade(ctx context.Context, call *rpc.Call, req *rpc.UpgradeReq) (*rpc.Empty, error) {
	if c.dev {
		return nil, rpc.Invalid("Không cập nhật hệ thống trên máy phát triển")
	}
	if c.upgradeRunning(ctx) {
		return nil, rpc.Invalid("Đang cập nhật hệ thống rồi")
	}
	if c.jobs.Busy() {
		return nil, errUpdateBusy
	}
	mode := "all"
	args := []string{"--unit", upgradeUnit, "--collect", "--description", "VPanel: system upgrade",
		"--property=KillMode=process", update.BinPath, "apt-upgrade"}
	if req.SecurityOnly {
		mode = "security"
		args = append(args, "--security-only")
	}
	_, _ = c.run.Run(ctx, "systemctl", "reset-failed", upgradeUnit+".service")
	// The upgrade runs in its own unit: if a library update restarts the
	// panel, dpkg is not killed with it.
	if _, err := c.run.Run(ctx, "systemd-run", args...); err != nil {
		return nil, rpc.Invalid("Không khởi chạy được việc cập nhật: " + firstLineOf(err))
	}
	c.sys.mu.Lock()
	c.sys.at = time.Time{} // recompute after
	c.sys.mu.Unlock()
	c.record(ctx, call, "system.upgrade", mode, "", true)
	return &rpc.Empty{}, nil
}

func (c *Core) sysUpgradeLog(_ context.Context, _ *rpc.Call, req *rpc.UpgradeLogReq) (*rpc.ServiceLogsResp, error) {
	if !tail.ValidCursor(req.After) {
		return nil, rpc.Invalid("Con trỏ nhật ký không hợp lệ")
	}
	lines, cursor, err := tail.Read(sysupdate.LogPath(), logLines(req.Lines), req.After)
	if err != nil {
		return nil, dbFail(err)
	}
	out := &rpc.ServiceLogsResp{Entries: make([]rpc.LogEntry, 0, len(lines)), Cursor: cursor}
	for _, l := range lines {
		pri := 6
		if len(l) > 1 && (l[:2] == "E:" || l[:2] == "W:") || len(l) > 8 && l[:8] == "THẤT BẠI" {
			pri = 3
		}
		out.Entries = append(out.Entries, rpc.LogEntry{Priority: pri, Message: l})
	}
	return out, nil
}

func (c *Core) sysReboot(ctx context.Context, call *rpc.Call, req *rpc.RebootReq) (*rpc.SystemUpdates, error) {
	if c.dev {
		return nil, rpc.Invalid("Không khởi động lại máy phát triển")
	}
	if req.DelaySec < 0 || req.DelaySec > 3600 {
		return nil, rpc.Invalid("Hẹn giờ từ 0 đến 3600 giây")
	}
	if c.upgradeRunning(ctx) {
		return nil, rpc.Invalid("Đang cập nhật hệ thống: khởi động lại lúc này có thể làm hỏng các gói. Đợi xong đã.")
	}
	delay := max(req.DelaySec, 5)
	_, _ = c.run.Run(ctx, "systemctl", "stop", rebootUnit+".timer")
	_, _ = c.run.Run(ctx, "systemctl", "reset-failed", rebootUnit+".service")
	if _, err := c.run.Run(ctx, "systemd-run", "--unit", rebootUnit, "--collect", "--description", "VPanel: reboot",
		"--on-active="+strconv.Itoa(delay)+"s", "--timer-property=AccuracySec=1s", "/usr/bin/systemctl", "reboot"); err != nil {
		return nil, rpc.Invalid("Không hẹn được giờ khởi động lại: " + firstLineOf(err))
	}
	at := c.now().Add(time.Duration(delay) * time.Second)
	c.sys.mu.Lock()
	c.sys.rebootAt = at
	c.sys.mu.Unlock()
	c.record(ctx, call, "system.reboot", "", fmt.Sprintf("sau %d giây", delay), true)
	return c.sysUpdates(ctx, call, &rpc.Empty{})
}

func (c *Core) sysRebootCancel(ctx context.Context, call *rpc.Call, _ *rpc.Empty) (*rpc.Empty, error) {
	_, _ = c.run.Run(ctx, "systemctl", "stop", rebootUnit+".timer")
	c.sys.mu.Lock()
	was := !c.sys.rebootAt.IsZero() && c.sys.rebootAt.After(c.now())
	c.sys.rebootAt = time.Time{}
	c.sys.mu.Unlock()
	if was {
		c.record(ctx, call, "system.reboot_cancel", "", "", true)
	}
	return &rpc.Empty{}, nil
}

// pendingUpdates feeds the health page: security updates waiting.
func (c *Core) pendingUpdates(ctx context.Context) (security int) {
	p, _ := c.aptPlan(ctx, false)
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, x := range p.pkgs {
		if x.Security {
			security++
		}
	}
	return security
}
