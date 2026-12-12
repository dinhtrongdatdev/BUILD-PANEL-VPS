package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Result is what the last update left behind. The core shows it and writes
// it to the audit log once (Reported).
type Result struct {
	From       string `json:"from"`
	To         string `json:"to"`
	Actor      string `json:"actor"`
	Started    int64  `json:"started"`
	Finished   int64  `json:"finished"` // 0 while it runs
	OK         bool   `json:"ok"`
	Error      string `json:"error,omitempty"`
	RolledBack bool   `json:"rolled_back"`
	Reported   bool   `json:"reported"`
}

// WriteResult stores r (root-only, replaced atomically).
func WriteResult(r Result) error {
	if err := os.MkdirAll(Dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp := ResultPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, ResultPath())
}

// ReadResult returns the last update's result, if there is one.
func ReadResult() (Result, bool) {
	var r Result
	b, err := os.ReadFile(ResultPath())
	if err != nil || json.Unmarshal(b, &r) != nil {
		return Result{}, false
	}
	return r, true
}

// Settle is how long both services must stay up, without systemd restarting
// them, before an update counts as good.
var Settle = 15 * time.Second

// Finish is `vpanel update-finish`. It runs from the previous binary, in its
// own transient unit: it runs the new binary's setup (which rewrites the
// units and restarts both services), checks that the panel comes up and
// stays up, and otherwise puts the previous binary back.
func Finish(ctx context.Context, from, to, actor string, out io.Writer) error {
	if err := os.MkdirAll(Dir, 0o700); err != nil {
		return err
	}
	// Each update appends to the log; it keeps only its recent past.
	trimLog(LogPath(), maxLog, keepLog)
	lf, err := os.OpenFile(LogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer lf.Close()
	w := io.MultiWriter(out, lf)
	logf := func(format string, a ...any) {
		fmt.Fprintf(w, "%s  %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, a...))
	}
	began := time.Now()
	res := Result{From: from, To: to, Actor: actor, Started: began.Unix()}
	if prev, ok := ReadResult(); ok && prev.Finished == 0 && prev.To == to {
		res.Started = prev.Started
	}
	_ = WriteResult(res)

	logf("Cập nhật VPanel %s -> %s: chạy setup của bản mới", from, to)
	err = run(ctx, 10*time.Minute, w, BinPath, "setup")
	if err == nil {
		logf("Chờ panel chạy ổn định")
		err = waitHealthy(ctx, to, began, logf)
	}
	res.Finished = time.Now().Unix()
	if err == nil {
		res.OK = true
		logf("Cập nhật xong: VPanel %s đang chạy", to)
		return WriteResult(res)
	}
	res.Error = err.Error()
	logf("CẬP NHẬT THẤT BẠI: %v", err)
	logf("Khôi phục bản %s", from)
	if rerr := rollback(ctx, w, logf); rerr != nil {
		res.Error += "; khôi phục bản cũ cũng lỗi: " + rerr.Error()
		logf("KHÔI PHỤC LỖI: %v. Chạy tay: cp %s %s && %s setup", rerr, PrevPath, BinPath, BinPath)
	} else {
		res.RolledBack = true
		logf("Đã quay lại bản %s", from)
	}
	res.Finished = time.Now().Unix()
	_ = WriteResult(res)
	return err
}

func run(ctx context.Context, timeout time.Duration, w io.Writer, name string, args ...string) error {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	cmd.Stdout, cmd.Stderr = w, w
	cmd.Stdin = nil
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", filepath.Base(name), strings.Join(args, " "), err)
	}
	return nil
}

func output(ctx context.Context, name string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	b, err := exec.CommandContext(cctx, name, args...).Output()
	return strings.TrimSpace(string(b)), err
}

var units = []string{"vpanel-core.service", "vpanel-web.service"}

// restarts returns the services' automatic restart counts, or an error if
// one is not active or is not running the installed binary started after
// since (a process still running the replaced file shows it as deleted).
func restarts(ctx context.Context, since time.Time) (string, error) {
	var sb strings.Builder
	for _, u := range units {
		out, err := output(ctx, "systemctl", "show", "--timestamp=unix", u,
			"-p", "ActiveState,SubState,NRestarts,MainPID,ExecMainStartTimestamp")
		if err != nil {
			return "", err
		}
		m := map[string]string{}
		for _, l := range strings.Split(out, "\n") {
			if k, v, ok := strings.Cut(l, "="); ok {
				m[k] = v
			}
		}
		if m["ActiveState"] != "active" || m["SubState"] != "running" {
			return "", fmt.Errorf("%s không chạy (%s/%s)", u, m["ActiveState"], m["SubState"])
		}
		exe, _ := os.Readlink("/proc/" + m["MainPID"] + "/exe")
		start, _ := strconv.ParseInt(strings.TrimPrefix(m["ExecMainStartTimestamp"], "@"), 10, 64)
		if exe != BinPath || start < since.Unix() {
			return "", fmt.Errorf("%s chưa chạy bản mới (tiến trình %s, chạy %q)", u, m["MainPID"], exe)
		}
		sb.WriteString(u + "=" + m["NRestarts"] + ";")
	}
	return sb.String(), nil
}

func waitHealthy(ctx context.Context, to string, since time.Time, logf func(string, ...any)) error {
	want := strings.TrimPrefix(to, "v")
	if got, err := output(ctx, BinPath, "version"); err != nil || got != want {
		return fmt.Errorf("binary đang cài báo phiên bản %q, cần %q", got, want)
	}
	deadline := time.Now().Add(90 * time.Second)
	var last error
	for time.Now().Before(deadline) {
		before, err := restarts(ctx, since)
		if err == nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(Settle):
			}
			after, err2 := restarts(ctx, since)
			if err2 == nil && after == before {
				return nil
			}
			if err2 != nil {
				err = err2
			} else {
				err = errors.New("dịch vụ vừa bị systemd khởi động lại (có thể đang crash)")
			}
		}
		last = err
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	if tail, err := output(ctx, "journalctl", "-u", "vpanel-core", "-u", "vpanel-web", "-n", "15", "--no-pager", "-o", "cat"); err == nil {
		logf("Nhật ký gần nhất:\n%s", tail)
	}
	return fmt.Errorf("panel không chạy ổn định sau 90 giây: %v", last)
}

// rollback puts the previous binary back and lets its own setup restore the
// units and restart the services.
func rollback(ctx context.Context, w io.Writer, logf func(string, ...any)) error {
	if err := copyFile(PrevPath, BinPath); err != nil {
		return err
	}
	if err := run(ctx, 10*time.Minute, w, BinPath, "setup"); err != nil {
		logf("setup của bản cũ lỗi (%v); khởi động lại dịch vụ", err)
		return run(ctx, 2*time.Minute, w, "systemctl", "restart", units[0], units[1])
	}
	return nil
}

// copyFile replaces dst with src atomically, executable by everyone.
func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return InstallBytes(b, dst)
}

// InstallBytes writes an executable atomically (temporary file in the same
// directory, then rename).
func InstallBytes(b []byte, dst string) error {
	tmp := dst + ".new"
	if err := os.WriteFile(tmp, b, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}
