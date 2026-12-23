package goapp

import (
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"vpanel/internal/execx"
	"vpanel/internal/files"
	"vpanel/internal/nodert"
	"vpanel/internal/pyrt"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

// Manager runs projects. The program and its folder live under Root and are
// handled through the file manager (so no path can escape it); the panel's
// own files for a project are the systemd unit and an environment file
// outside the folder, readable by root only.
type Manager struct {
	Files   *files.Manager
	EnvDir  string
	UnitDir string
	// Arch is the GOARCH programs must be built for (the host's).
	Arch string
	// Dry skips everything that needs root or systemd (accounts, ownership,
	// units). It exists for development machines and tests.
	Dry bool

	run *execx.Runner
}

func NewManager(run *execx.Runner, fsm *files.Manager, envDir, arch string, dry bool) *Manager {
	return &Manager{Files: fsm, EnvDir: envDir, UnitDir: "/etc/systemd/system", Arch: arch, Dry: dry, run: run}
}

func (m *Manager) unitFile(unit string) string { return filepath.Join(m.UnitDir, unit) }

func (m *Manager) envPath(name string) string { return filepath.Join(m.EnvDir, name+".env") }

// physical maps a path under Root to its place on disk.
func (m *Manager) physical(abs string) string {
	rel, err := files.Rel(abs)
	if err != nil {
		return abs
	}
	return m.Files.Physical(rel)
}

func checkName(name string) error {
	if err := validate.Name(name); err != nil || len(name) > maxNameLen {
		return errors.New("tên project không hợp lệ")
	}
	return nil
}

func (m *Manager) systemctl(ctx context.Context, args ...string) error {
	if m.Dry {
		return nil
	}
	_, err := m.run.Run(ctx, "systemctl", args...)
	return err
}

// ids returns the uid and gid of the project's account.
func (m *Manager) ids(name string) (uid, gid int, err error) {
	if m.Dry {
		return -1, -1, nil
	}
	u, err := user.Lookup(UserName(name))
	if err != nil {
		return 0, 0, fmt.Errorf("không tìm thấy user %s: %w", UserName(name), err)
	}
	uid, _ = strconv.Atoi(u.Uid)
	gid, _ = strconv.Atoi(u.Gid)
	return uid, gid, nil
}

func writeAtomic(path, content string, mode os.FileMode) error {
	tmp := path + ".vpanel-tmp"
	if err := os.WriteFile(tmp, []byte(content), mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// writeConfig writes the environment file (it may hold secrets: root only,
// and outside the project's folder so the app cannot change it) and the unit.
func (m *Manager) writeConfig(s rpc.ProjectSettings) error {
	if err := os.MkdirAll(m.EnvDir, 0o700); err != nil {
		return err
	}
	return m.writeCopies(s)
}

// prepare makes the folder exist, belong to the project's user, and the
// program executable (if it is there yet).
func (m *Manager) prepare(s rpc.ProjectSettings) error {
	if err := m.Files.MkdirAll(s.Dir); err != nil {
		return err
	}
	if s.Runtime != RuntimeGo {
		for _, w := range s.Writable {
			if err := m.Files.MkdirAll(s.Dir + "/" + w); err != nil {
				return err
			}
		}
	}
	uid, gid, err := m.ids(s.Name)
	if err != nil {
		return err
	}
	if !m.Dry {
		if err := m.Files.ChownTree(s.Dir, uid, gid); err != nil {
			return err
		}
		// The program may live outside its folder; it must still be runnable.
		if s.Runtime == RuntimeGo && !Contains(s.Dir, s.Exec) {
			_ = m.Files.Chown([]string{s.Exec}, uid, gid, false)
		}
		if err := m.Files.HideSecrets(s.Dir, uid); err != nil {
			return err
		}
	}
	if s.Runtime == RuntimeGo && m.checkExec(s.Exec) == "" {
		_ = m.Files.MakeExecutable(s.Exec)
	}
	return nil
}

// Create makes the account, the folder, the unit, and starts the program if
// it is already in place.
func (m *Manager) Create(ctx context.Context, s rpc.ProjectSettings) error {
	if !m.Dry {
		if _, err := user.Lookup(UserName(s.Name)); err != nil {
			if _, err := m.run.Run(ctx, "useradd", "--system", "--user-group", "--no-create-home",
				"--home-dir", m.physical(s.Dir), "--shell", "/usr/sbin/nologin", UserName(s.Name)); err != nil {
				return fmt.Errorf("tạo user %s: %w", UserName(s.Name), err)
			}
		}
	}
	if err := m.prepare(s); err != nil {
		return err
	}
	if err := m.writeConfig(s); err != nil {
		return err
	}
	if err := m.systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	if s.Start == StartShell {
		// Only the administrator knows when it is built: "Khởi động" enables it.
		return nil
	}
	if err := m.systemctl(ctx, "enable", UnitName(s.Name)); err != nil {
		return err
	}
	// A Node.js project whose packages are missing waits for "Cài thư viện"
	// (which starts it) or for the administrator.
	if m.CheckRun(s) == "" && !(s.Runtime == RuntimeNode && nodert.Inspect(m.physical(s.Dir), nil).NeedsInstall()) {
		return m.systemctl(ctx, "start", UnitName(s.Name))
	}
	return nil
}

// Apply rewrites a project's configuration and restarts it if it runs.
// prev is the configuration before the change.
func (m *Manager) Apply(ctx context.Context, prev, s rpc.ProjectSettings) error {
	if prev.Dir != s.Dir || prev.Exec != s.Exec || !slices.Equal(prev.Writable, s.Writable) {
		if err := m.prepare(s); err != nil {
			return err
		}
	}
	if err := m.writeConfig(s); err != nil {
		return err
	}
	if err := m.systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	if err := m.roll(ctx, s, true); err != nil && len(s.CopyPorts) == 0 {
		return err
	}
	// With several copies the settings are in place even when the first copy
	// does not take them: the others run on, and the page shows which one
	// failed.
	return nil
}

// FixPermissions gives the folder back to the project's user (after files
// were put there by someone else) and makes the program executable.
func (m *Manager) FixPermissions(s rpc.ProjectSettings) error { return m.prepare(s) }

// HideSecrets makes the .env files in the project's folder unreadable to
// other accounts (files put there before the panel did so by itself).
func (m *Manager) HideSecrets(s rpc.ProjectSettings) error {
	if m.Dry {
		return nil
	}
	uid, _, err := m.ids(s.Name)
	if err != nil {
		return err
	}
	return m.Files.HideSecrets(s.Dir, uid)
}

// Close keeps every other account out of the project's folder, so a
// program that was broken into cannot read another project's code and
// passwords. nginx gets in through the project's group, for a website or a
// location that serves files from there.
func (m *Manager) Close(ctx context.Context, s rpc.ProjectSettings) error {
	if m.Dry {
		return nil
	}
	if _, err := user.Lookup("www-data"); err == nil {
		if _, err := m.run.Run(ctx, "usermod", "-a", "-G", UserName(s.Name), "www-data"); err != nil {
			return fmt.Errorf("cho nginx vào nhóm %s: %w", UserName(s.Name), err)
		}
		// Its workers learn of a new group when they are started again;
		// nothing happens when nginx is not running.
		_ = m.systemctl(ctx, "try-reload-or-restart", "nginx.service")
	}
	return m.Files.SetShared(s.Dir, false)
}

// Open lets other accounts into the project's folder again.
func (m *Manager) Open(s rpc.ProjectSettings) error {
	if m.Dry {
		return nil
	}
	return m.Files.SetShared(s.Dir, true)
}

// Delete stops the project and removes its unit, environment file and
// account. Its folder and files stay where they are, handed to root so
// that a future account reusing the uid does not inherit them.
func (m *Manager) Delete(ctx context.Context, s rpc.ProjectSettings) error {
	if err := checkName(s.Name); err != nil {
		return err
	}
	m.RemoveCopies(ctx, s, rpc.ProjectSettings{Name: s.Name})
	unit := UnitName(s.Name)
	_ = m.systemctl(ctx, "disable", "--now", unit)
	if !m.Dry {
		if err := os.Remove(m.unitFile(unit)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	_ = m.systemctl(ctx, "daemon-reload")
	_ = m.systemctl(ctx, "reset-failed", unit)
	if err := os.Remove(m.envPath(s.Name)); err != nil && !os.IsNotExist(err) {
		return err
	}
	if !m.Dry {
		_ = m.Files.ChownTree(s.Dir, 0, 0)
		_ = m.Files.SetShared(s.Dir, true)
		u := UserName(s.Name)
		if _, err := user.Lookup(u); err == nil {
			if _, err := m.run.Run(ctx, "userdel", u); err != nil {
				return fmt.Errorf("xóa user %s: %w", u, err)
			}
		}
		// nginx may be a member, and userdel then leaves the group behind.
		if _, err := user.LookupGroup(u); err == nil {
			_, _ = m.run.Run(ctx, "groupdel", u)
		}
	}
	return nil
}

var machines = map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}

// CheckRun explains why a project cannot be started, or returns "".
func (m *Manager) CheckRun(s rpc.ProjectSettings) string {
	switch s.Runtime {
	case RuntimeGo:
		return m.checkExec(s.Exec)
	case RuntimeNode:
		return m.checkNode(s)
	}
	dir := m.physical(s.Dir)
	if _, err := os.Stat(pyrt.VenvPython(dir)); err != nil {
		return "Chưa có môi trường Python cho project: bấm “Cài thư viện” để tạo môi trường và cài các gói."
	}
	if s.Start == StartGunicorn || s.Start == StartUvicorn {
		if _, err := os.Stat(filepath.Join(dir, pyrt.Venv, "bin", s.Start)); err != nil {
			return "Môi trường Python chưa có " + s.Start + ": bấm “Cài thư viện”."
		}
	}
	return ""
}

// checkNode explains why a Node.js project cannot be started, or returns
// "". Missing packages are not a reason: a bundled app needs none, although
// its package.json may still list them.
func (m *Manager) checkNode(s rpc.ProjectSettings) string {
	var args []string
	if s.Start == StartCommand {
		args = s.Args
	}
	c := nodert.Inspect(m.physical(s.Dir), args)
	switch {
	case c.Files == 0:
		return "Thư mục " + s.Dir + " chưa có code: tải code lên trước."
	case s.Start == StartScript && !c.Manifest:
		return "Không thấy package.json hợp lệ trong " + s.Dir + "."
	case s.Start == StartScript && !c.HasScript(s.App):
		return "package.json không có script “" + s.App + "”: thêm nó vào \"scripts\", hoặc chọn cách chạy khác ở Cài đặt."
	case c.Entry != "" && !c.EntryFound:
		return "Không thấy file chạy " + s.Dir + "/" + c.Entry + ". Nếu file này do build tạo ra, hãy build trước."
	}
	if _, err := os.Stat(filepath.Join(nodert.Bin(s.Node), "node")); err != nil && s.Node != "" && !m.Dry {
		return "Chưa cài Node.js " + s.Node + ": cài trong Ứng dụng → Node.js."
	}
	return ""
}

// checkExec explains why exec cannot be run, or returns "".
func (m *Manager) checkExec(exec string) string {
	f, fi, err := m.Files.Open(exec)
	if err != nil {
		var e *rpc.Error
		if (errors.As(err, &e) && e.Code == "not_found") || errors.Is(err, fs.ErrNotExist) {
			return "Không thấy file chạy " + exec + ". Hãy tải nó lên bằng trình quản lý file."
		}
		return "Không mở được file chạy " + exec
	}
	defer f.Close()
	if fi.Size() == 0 {
		return "File chạy " + exec + " rỗng"
	}
	ef, err := elf.NewFile(f)
	if err != nil {
		return exec + " không phải chương trình Linux. Hãy build bằng: GOOS=linux go build"
	}
	defer ef.Close()
	if ef.Class != elf.ELFCLASS64 || (ef.Type != elf.ET_EXEC && ef.Type != elf.ET_DYN) {
		return exec + " không phải chương trình 64-bit"
	}
	if want, ok := machines[m.Arch]; ok && ef.Machine != want {
		return fmt.Sprintf("%s được build cho kiến trúc %s, VPS này là %s. Hãy build với GOARCH=%s", exec, ef.Machine, m.Arch, m.Arch)
	}
	return ""
}

// Action starts, stops or restarts a project.
func (m *Manager) Action(ctx context.Context, s rpc.ProjectSettings, action string) error {
	switch action {
	case "start", "restart":
		if problem := m.CheckRun(s); problem != "" {
			return errors.New(problem)
		}
		if s.Runtime == RuntimeGo {
			// Files uploaded since may lack the execute bit.
			_ = m.Files.MakeExecutable(s.Exec)
		}
	case "stop":
		// A project the administrator stopped stays stopped, also after a
		// reboot; the health page then knows it is not a failure.
		return m.systemctl(ctx, append([]string{"disable", "--now"}, Units(s)...)...)
	default:
		return errors.New("hành động phải là start, stop hoặc restart")
	}
	if err := m.systemctl(ctx, append([]string{"enable"}, Units(s)...)...); err != nil {
		return err
	}
	if action == "restart" {
		return m.roll(ctx, s, false)
	}
	return m.systemctl(ctx, append([]string{"start"}, Units(s)...)...)
}

// Status reports the live state of a project.
func (m *Manager) Status(ctx context.Context, s rpc.ProjectSettings) rpc.ProjectStatus {
	return m.Statuses(ctx, []rpc.ProjectSettings{s})[0]
}

// Statuses reports the live state of several projects, in their order.
// systemd is asked once for all of them: starting systemctl is what costs,
// and the list pages ask every few seconds.
func (m *Manager) Statuses(ctx context.Context, all []rpc.ProjectSettings) []rpc.ProjectStatus {
	out := make([]rpc.ProjectStatus, len(all))
	var units []string
	for i, s := range all {
		out[i].State = "stopped"
		if p := m.CheckRun(s); p != "" {
			out[i].State, out[i].ExecProblem = "no_binary", p
		}
		units = append(units, Units(s)...)
	}
	if m.Dry || len(all) == 0 {
		return out
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := m.run.Run(cctx, "systemctl", append([]string{"show", "--timestamp=unix",
		"-p", "Id,ActiveState,SubState,MainPID,NRestarts,ActiveEnterTimestamp,MemoryCurrent,CPUUsageNSec,Result,ExecMainCode,ExecMainStatus"}, units...)...)
	if err != nil {
		return out
	}
	shown := ParseShowUnits(res.Stdout)
	var wg sync.WaitGroup
	for i, s := range all {
		show, ok := shown[UnitName(s.Name)]
		if !ok {
			continue
		}
		problem := out[i].ExecProblem
		out[i] = statusFromShow(show, problem == "")
		out[i].ExecProblem = problem
		if len(s.CopyPorts) > 0 {
			copies := Copies(s)
			out[i].Copies = make([]rpc.ProjectCopy, len(copies))
			for k, c := range copies {
				st := rpc.ProjectStatus{State: "stopped"}
				if sh, ok := shown[c.Unit]; ok {
					st = statusFromShow(sh, true)
				}
				out[i].Copies[k] = rpc.ProjectCopy{Port: c.Settings.Port, State: st.State, MemoryMB: st.MemoryMB}
				if k > 0 {
					out[i].MemoryMB += st.MemoryMB
					out[i].CPUSec += st.CPUSec
					out[i].Restarts += st.Restarts
				}
				if st.State == "running" {
					wg.Go(func() { out[i].Copies[k].Listening = accepts(c.Settings.Port) })
				}
			}
		}
		if out[i].State != "running" || s.Port <= 0 {
			continue
		}
		// Is the app actually accepting connections on its port?
		wg.Go(func() {
			out[i].Listening = accepts(s.Port)
		})
	}
	wg.Wait()
	return out
}

// accepts reports whether something takes connections on the port.
func accepts(port int) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 200*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// Logs returns journal lines of a project (all its copies): the last `lines`, or only what
// came after cursor when one is given.
func (m *Manager) Logs(ctx context.Context, s rpc.ProjectSettings, lines int, after string) ([]rpc.LogEntry, string, error) {
	if err := checkName(s.Name); err != nil {
		return nil, "", err
	}
	if lines <= 0 || lines > 2000 {
		lines = 200
	}
	if m.Dry {
		return []rpc.LogEntry{}, after, nil
	}
	args := []string{"-o", "json", "--no-pager", "-n", strconv.Itoa(lines)}
	for _, u := range Units(s) {
		args = append(args, "-u", u)
	}
	if after != "" {
		if !ValidCursor(after) {
			return nil, "", errors.New("con trỏ nhật ký không hợp lệ")
		}
		args = append(args, "--after-cursor="+after)
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := m.run.Run(cctx, "journalctl", args...)
	if err != nil {
		return nil, "", err
	}
	entries, cursor := ParseJournal(res.Stdout)
	if cursor == "" {
		cursor = after
	}
	return entries, cursor, nil
}

// ExecPath is where a project's program file really is on disk.
func (m *Manager) ExecPath(exec string) string { return m.physical(exec) }
