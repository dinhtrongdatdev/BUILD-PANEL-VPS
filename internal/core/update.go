package core

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"vpanel/internal/jobs"
	"vpanel/internal/rpc"
	"vpanel/internal/update"
	"vpanel/internal/version"
)

// Updating the panel itself from the project's releases. See package update
// for the two halves (here: download, check, put in place; then a transient
// unit finishes and rolls back on failure).

const (
	keyUpdateSettings = "update.settings"
	jobKeyUpdate      = "update:panel"
	// checkEvery: how long the newest-release answer is reused.
	checkEvery = 6 * time.Hour
)

var errUpdateBusy = rpc.NewError(http.StatusConflict, "busy",
	"Đang có tác vụ khác chạy (cài đặt, sao lưu, cập nhật…). Đợi nó xong rồi cập nhật panel.")

type updater struct {
	src update.Source

	mu      sync.Mutex
	latest  string
	checked time.Time
	err     string
}

func newUpdater() *updater {
	return &updater{src: update.SourceFromEnv("vpanel-updater/" + version.Version)}
}

// updateSupported says whether this installation can replace itself.
func (c *Core) updateSupported() (bool, string) {
	if c.dev {
		return false, "Bản chạy thử trên máy phát triển không tự cập nhật."
	}
	if runtime.GOOS != "linux" {
		return false, "Chỉ hỗ trợ Linux."
	}
	if _, ok := update.Parse(version.Version); !ok {
		return false, "Bản build này không có số phiên bản (" + version.Version + "), không so được với bản phát hành."
	}
	exe, err := os.Executable()
	if err == nil {
		exe, _ = filepath.EvalSymlinks(exe)
	}
	if exe != update.BinPath {
		return false, "Panel không chạy từ " + update.BinPath + " (không cài bằng lệnh cài đặt chuẩn), hãy cập nhật bằng lệnh cài đặt."
	}
	return true, ""
}

// latestRelease returns the newest release tag, asking the source when the
// last answer is older than checkEvery (or force).
func (c *Core) latestRelease(ctx context.Context, force bool) (string, time.Time, string) {
	u := c.upd
	u.mu.Lock()
	if !force && !u.checked.IsZero() && c.now().Sub(u.checked) < checkEvery {
		defer u.mu.Unlock()
		return u.latest, u.checked, u.err
	}
	u.mu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tag, err := u.src.Latest(cctx)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.checked = c.now()
	if err != nil {
		u.err = "Không kiểm tra được bản mới: " + err.Error()
		c.log.Warn("update check failed", "err", err)
	} else {
		u.latest, u.err = tag, ""
	}
	return u.latest, u.checked, u.err
}

func (c *Core) updateSettings(ctx context.Context) rpc.UpdateSettings {
	s := rpc.UpdateSettings{Hour: 4}
	_, _ = c.db.SettingJSON(ctx, keyUpdateSettings, &s)
	return s
}

// newerThanCurrent reports whether tag is a later release than this build.
func newerThanCurrent(tag string) bool {
	v, ok1 := update.Parse(tag)
	cur, ok2 := update.Parse(version.Version)
	return ok1 && ok2 && update.Newer(v, cur)
}

func (c *Core) updateStatus(ctx context.Context, _ *rpc.Call, req *rpc.UpdateStatusReq) (*rpc.UpdateStatus, error) {
	c.reportUpdate(ctx)
	st := &rpc.UpdateStatus{Current: version.Version, Source: c.upd.src.Name(), Settings: c.updateSettings(ctx)}
	st.Supported, st.Reason = c.updateSupported()
	if st.Supported {
		latest, at, errText := c.latestRelease(ctx, req.Refresh)
		st.Latest, st.CheckError = latest, errText
		if !at.IsZero() {
			st.CheckedAt = at.Unix()
		}
		st.Available = latest != "" && newerThanCurrent(latest)
		if latest != "" {
			st.Page = c.upd.src.Page(latest)
		}
	}
	st.Job = c.jobs.Latest(jobKeyUpdate)
	if r, ok := update.ReadResult(); ok {
		st.Last = &rpc.UpdateResult{From: r.From, To: r.To, Actor: r.Actor, Started: r.Started, Finished: r.Finished,
			OK: r.OK, Error: r.Error, RolledBack: r.RolledBack}
		st.InProgress = r.Finished == 0 && c.now().Sub(time.Unix(r.Started, 0)) < 20*time.Minute
	}
	return st, nil
}

func (c *Core) updateSettingsSet(ctx context.Context, call *rpc.Call, req *rpc.UpdateSettings) (*rpc.UpdateStatus, error) {
	if req.Hour < 0 || req.Hour > 23 {
		return nil, rpc.Invalid("Giờ cập nhật phải từ 0 đến 23")
	}
	if err := c.db.SetSettingJSON(ctx, keyUpdateSettings, req); err != nil {
		return nil, err
	}
	detail := "tắt tự động cập nhật"
	if req.Auto {
		detail = fmt.Sprintf("bật tự động cập nhật lúc %d giờ", req.Hour)
	}
	c.record(ctx, call, "panel.update_settings", "", detail, true)
	return c.updateStatus(ctx, call, &rpc.UpdateStatusReq{})
}

func (c *Core) updateApply(ctx context.Context, call *rpc.Call, req *rpc.UpdateApplyReq) (*rpc.JobStartResp, error) {
	actor := "system"
	if call != nil && call.Session != nil {
		actor = call.Session.Username
	}
	j, err := c.startUpdate(ctx, req.Version, actor, call)
	if err != nil {
		return nil, err
	}
	return &rpc.JobStartResp{Job: j}, nil
}

// startUpdate checks that tag may be installed now and starts the job.
func (c *Core) startUpdate(ctx context.Context, tag, actor string, call *rpc.Call) (rpc.Job, error) {
	if ok, why := c.updateSupported(); !ok {
		return rpc.Job{}, rpc.Invalid(why)
	}
	if c.jobs.Busy() {
		return rpc.Job{}, errUpdateBusy
	}
	if r, ok := update.ReadResult(); ok && r.Finished == 0 && c.now().Sub(time.Unix(r.Started, 0)) < 20*time.Minute {
		return rpc.Job{}, errUpdateBusy
	}
	latest, _, errText := c.latestRelease(ctx, false)
	if latest == "" {
		if errText == "" {
			errText = "Chưa biết bản mới nhất"
		}
		return rpc.Job{}, rpc.Invalid(errText)
	}
	if tag != latest {
		return rpc.Job{}, rpc.Invalid("Chỉ cập nhật lên bản mới nhất (" + latest + "); hãy tải lại trang")
	}
	if !newerThanCurrent(tag) {
		return rpc.Job{}, rpc.Invalid("Panel đang ở bản " + version.Version + ", không cũ hơn " + tag)
	}
	j, err := c.jobs.Start("update", jobKeyUpdate, "Cập nhật VPanel lên "+tag,
		func(ctx context.Context, log jobs.Log) error { return c.runUpdate(ctx, log, tag, actor) },
		func(err error) {
			if err != nil {
				c.record(context.Background(), call, "panel.update", tag, "không cài được: "+firstLineOf(err), false)
			}
		})
	if err != nil {
		return rpc.Job{}, dbFail(err)
	}
	return j, nil
}

// runUpdate downloads and checks the release, puts the binary in place and
// hands over to `update-finish`, which restarts the panel.
func (c *Core) runUpdate(ctx context.Context, log jobs.Log, tag, actor string) error {
	src := c.upd.src
	name := update.AssetName(runtime.GOARCH)
	log.Printf("Tải %s %s từ %s", name, tag, src.Name())
	sums, err := src.Fetch(ctx, tag, "SHA256SUMS", 1<<16)
	if err != nil {
		return err
	}
	bin, err := src.Fetch(ctx, tag, name, update.MaxBinary)
	if err != nil {
		return err
	}
	if err := update.Verify(sums, name, bin); err != nil {
		return err
	}
	log.Printf("Mã SHA-256 khớp với SHA256SUMS của bản phát hành (%d MB)", len(bin)>>20)

	if err := os.MkdirAll(update.Dir, 0o700); err != nil {
		return err
	}
	staged := filepath.Join(update.Dir, "vpanel-"+tag)
	if err := update.InstallBytes(bin, staged); err != nil {
		return err
	}
	defer os.Remove(staged)
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	out, err := exec.CommandContext(cctx, staged, "version").Output()
	cancel()
	if got := strings.TrimSpace(string(out)); err != nil || got != strings.TrimPrefix(tag, "v") {
		return fmt.Errorf("bản tải về không chạy được trên máy này hoặc báo sai phiên bản (%q, %v)", got, err)
	}
	log.Printf("Bản mới chạy được trên máy này")

	backup := filepath.Join(update.Dir, "panel-before-update.db")
	_ = os.Remove(backup)
	if _, err := c.db.ExecContext(ctx, "VACUUM INTO ?", backup); err != nil {
		return fmt.Errorf("sao lưu cơ sở dữ liệu panel: %w", err)
	}
	_ = os.Chmod(backup, 0o600)
	log.Printf("Đã sao lưu cơ sở dữ liệu panel: %s", backup)

	cur, err := os.ReadFile(update.BinPath)
	if err != nil {
		return err
	}
	if err := update.InstallBytes(cur, update.PrevPath); err != nil {
		return err
	}
	log.Printf("Giữ bản %s ở %s để khôi phục nếu cần", version.Version, update.PrevPath)
	if err := update.InstallBytes(bin, update.BinPath); err != nil {
		return err
	}
	if err := update.WriteResult(update.Result{From: version.Version, To: tag, Actor: actor, Started: c.now().Unix()}); err != nil {
		return err
	}
	unit := fmt.Sprintf("vpanel-update-%d", c.now().Unix())
	if _, err := c.run.Run(ctx, "systemd-run", "--unit", unit, "--collect", "--description", "VPanel update to "+tag,
		update.PrevPath, "update-finish", "--from", version.Version, "--to", tag, "--actor", actor); err != nil {
		// Nothing restarted yet: put the running version back.
		_ = update.InstallBytes(cur, update.BinPath)
		_ = os.Remove(update.ResultPath())
		return fmt.Errorf("không khởi chạy được bước cài đặt: %w", err)
	}
	log.Printf("Đã cài binary %s. Panel đang khởi động lại (khoảng 30 giây); nếu bản mới không chạy ổn định, bản %s sẽ tự được khôi phục.", tag, version.Version)
	return nil
}

// reportUpdate writes the outcome of a finished update to the audit log,
// once.
func (c *Core) reportUpdate(ctx context.Context) {
	if c.dev {
		return
	}
	r, ok := update.ReadResult()
	if !ok || r.Finished == 0 || r.Reported {
		return
	}
	detail := fmt.Sprintf("%s -> %s (bởi %s)", r.From, r.To, r.Actor)
	if !r.OK {
		detail += ": " + r.Error
		if r.RolledBack {
			detail += "; đã quay lại bản cũ"
		}
	}
	r.Reported = true
	if err := update.WriteResult(r); err != nil {
		return
	}
	c.record(ctx, nil, "panel.update", r.To, detail, r.OK)
}

// watchUpdates checks for releases now and then, and installs one by
// itself when automatic updates are on.
func (c *Core) watchUpdates(ctx context.Context) {
	if ok, _ := c.updateSupported(); !ok {
		return
	}
	t := time.NewTicker(15 * time.Minute)
	defer t.Stop()
	for {
		c.reportUpdate(ctx)
		latest, _, _ := c.latestRelease(ctx, false)
		s := c.updateSettings(ctx)
		if s.Auto && latest != "" && newerThanCurrent(latest) && c.now().Hour() == s.Hour && !c.updateFailedBefore(latest) {
			if _, err := c.startUpdate(ctx, latest, "tự động", nil); err != nil && !errors.Is(err, errUpdateBusy) {
				c.log.Warn("automatic update not started", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// updateFailedBefore: an automatic update does not retry a release that
// already failed here.
func (c *Core) updateFailedBefore(tag string) bool {
	r, ok := update.ReadResult()
	return ok && r.To == tag && r.Finished != 0 && !r.OK
}

// panelUpdateHealth feeds the health page.
func (c *Core) panelUpdateHealth() (available, failed string) {
	if ok, _ := c.updateSupported(); !ok {
		return "", ""
	}
	c.upd.mu.Lock()
	latest := c.upd.latest
	c.upd.mu.Unlock()
	if latest != "" && newerThanCurrent(latest) {
		available = latest
	}
	if r, ok := update.ReadResult(); ok && r.Finished != 0 && !r.OK && c.now().Sub(time.Unix(r.Finished, 0)) < 24*time.Hour {
		failed = r.To + ": " + r.Error
	}
	return available, failed
}
