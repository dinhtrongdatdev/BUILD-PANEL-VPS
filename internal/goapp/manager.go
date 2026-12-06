package goapp

import (
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"vpanel/internal/execx"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

const (
	// MaxBinary is the largest upload accepted.
	MaxBinary = 300 << 20
	// keepReleases is how many old binaries stay available for rollback.
	keepReleases = 5
)

var reRelease = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}(-[0-9]{1,3})?$`)

// Manager owns the on-disk layout and the systemd units of all projects:
//
//	<Root>/<name>/releases/<id>/app   uploaded binaries (root-owned, read-only to the app)
//	<Root>/<name>/current             symlink to the release in use
//	<Root>/<name>/data/               the only place the app may write (its working directory)
//	<Root>/<name>/env                 environment file, readable by root only
//	<UnitDir>/vpanel-app-<name>.service
type Manager struct {
	Root    string
	UnitDir string
	// Arch is the GOARCH uploads must match (the host's).
	Arch string
	// Dry skips everything that needs root or systemd (accounts, ownership,
	// units). It exists for development machines and tests; the file layout
	// and release handling still run for real.
	Dry bool

	run *execx.Runner
	now func() time.Time
}

func NewManager(run *execx.Runner, root, arch string, dry bool) *Manager {
	return &Manager{Root: root, UnitDir: "/etc/systemd/system", Arch: arch, Dry: dry, run: run, now: time.Now}
}

// Dir returns a project's directory. name must already be validated.
func (m *Manager) Dir(name string) string { return filepath.Join(m.Root, name) }

func (m *Manager) unitPath(name string) string { return filepath.Join(m.UnitDir, UnitName(name)) }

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
	u, err := user.Lookup(UserName(name))
	if err != nil {
		return 0, 0, err
	}
	uid, _ = strconv.Atoi(u.Uid)
	gid, _ = strconv.Atoi(u.Gid)
	return uid, gid, nil
}

// Create makes the account, the directories and the unit for a new project.
// Nothing runs until a binary is uploaded.
func (m *Manager) Create(ctx context.Context, s rpc.ProjectSettings) error {
	dir := m.Dir(s.Name)
	if _, err := os.Lstat(dir); err == nil {
		return fmt.Errorf("thư mục %s đã tồn tại", dir)
	}
	uid, gid := -1, -1
	if !m.Dry {
		if _, err := user.Lookup(UserName(s.Name)); err != nil {
			if _, err := m.run.Run(ctx, "useradd", "--system", "--user-group", "--no-create-home",
				"--home-dir", filepath.Join(dir, "data"), "--shell", "/usr/sbin/nologin", UserName(s.Name)); err != nil {
				return fmt.Errorf("tạo user %s: %w", UserName(s.Name), err)
			}
		}
		var err error
		if uid, gid, err = m.ids(s.Name); err != nil {
			return err
		}
	}
	// The core runs with a restrictive umask, so every directory an app has
	// to pass through gets its mode set explicitly; relying on the mode
	// given to Mkdir would leave them root-only and the app unable to start.
	if err := os.MkdirAll(m.Root, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(m.Root, 0o755); err != nil {
		return err
	}
	// Only root and the project's own group may enter its directory, so one
	// project cannot read another's files.
	for _, d := range []struct {
		path     string
		mode     os.FileMode
		uid, gid int
	}{
		{dir, 0o750, 0, gid},
		{filepath.Join(dir, "releases"), 0o755, 0, 0},
		{filepath.Join(dir, "data"), 0o750, uid, gid},
	} {
		if err := os.MkdirAll(d.path, d.mode); err != nil {
			return err
		}
		if err := os.Chmod(d.path, d.mode); err != nil {
			return err
		}
		if !m.Dry {
			if err := os.Chown(d.path, d.uid, d.gid); err != nil {
				return err
			}
		}
	}
	if err := m.writeConfig(s); err != nil {
		return err
	}
	if err := m.systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	return m.systemctl(ctx, "enable", UnitName(s.Name))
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

// writeConfig writes the environment file (it may hold secrets: root only)
// and, outside dry mode, the unit.
func (m *Manager) writeConfig(s rpc.ProjectSettings) error {
	dir := m.Dir(s.Name)
	if err := writeAtomic(filepath.Join(dir, "env"), RenderEnv(s), 0o600); err != nil {
		return err
	}
	if m.Dry {
		return nil
	}
	return writeAtomic(m.unitPath(s.Name), RenderUnit(s, dir), 0o644)
}

// Apply rewrites a project's configuration and restarts it if it is running.
func (m *Manager) Apply(ctx context.Context, s rpc.ProjectSettings) error {
	if err := m.writeConfig(s); err != nil {
		return err
	}
	if err := m.systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	return m.systemctl(ctx, "try-restart", UnitName(s.Name))
}

// Delete stops the project and removes its unit, files and account.
func (m *Manager) Delete(ctx context.Context, name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	unit := UnitName(name)
	_ = m.systemctl(ctx, "disable", "--now", unit)
	if !m.Dry {
		if err := os.Remove(m.unitPath(name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	_ = m.systemctl(ctx, "daemon-reload")
	_ = m.systemctl(ctx, "reset-failed", unit)
	// name passed checkName, so this path is exactly one level below Root.
	if m.Root == "" || m.Root == "/" {
		return errors.New("goapp: refusing to delete under an empty root")
	}
	if err := os.RemoveAll(m.Dir(name)); err != nil {
		return err
	}
	if !m.Dry {
		if _, err := user.Lookup(UserName(name)); err == nil {
			if _, err := m.run.Run(ctx, "userdel", UserName(name)); err != nil {
				return fmt.Errorf("xóa user %s: %w", UserName(name), err)
			}
		}
	}
	return nil
}

var machines = map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}

// checkELF makes sure path is a 64-bit Linux executable for this machine.
func checkELF(path, arch string) error {
	f, err := elf.Open(path)
	if err != nil {
		return errors.New("file không phải binary Linux (ELF). Hãy build bằng: GOOS=linux go build")
	}
	defer f.Close()
	if f.Class != elf.ELFCLASS64 || (f.Type != elf.ET_EXEC && f.Type != elf.ET_DYN) {
		return errors.New("file không phải chương trình thực thi 64-bit")
	}
	want, ok := machines[arch]
	if ok && f.Machine != want {
		return fmt.Errorf("binary được build cho kiến trúc khác (%s); VPS này là %s. Hãy build với GOARCH=%s", f.Machine, arch, arch)
	}
	return nil
}

func (m *Manager) hasBinary(name string) bool {
	st, err := os.Stat(filepath.Join(m.Dir(name), "current", "app"))
	return err == nil && st.Mode().IsRegular()
}

func (m *Manager) currentID(name string) string {
	target, err := os.Readlink(filepath.Join(m.Dir(name), "current"))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

// point switches the "current" symlink atomically.
func (m *Manager) point(name, id string) error {
	dir := m.Dir(name)
	tmp := filepath.Join(dir, "current.vpanel-tmp")
	_ = os.Remove(tmp)
	if err := os.Symlink(filepath.Join("releases", id), tmp); err != nil {
		return err
	}
	cur := filepath.Join(dir, "current")
	// On Linux rename replaces the old link in one step: the service never
	// sees a moment without a binary.
	err := os.Rename(tmp, cur)
	if err != nil && runtime.GOOS != "linux" {
		// Other systems (development only) cannot rename over a link.
		_ = os.Remove(cur)
		err = os.Rename(tmp, cur)
	}
	return err
}

// Upload stores r as a new release, makes it current and (re)starts the
// project. The binary ends up owned by root and not writable by the app, so
// a compromised app cannot replace its own executable.
func (m *Manager) Upload(ctx context.Context, name string, r io.Reader) (rpc.Release, error) {
	var rel rpc.Release
	if err := checkName(name); err != nil {
		return rel, err
	}
	releases := filepath.Join(m.Dir(name), "releases")
	if _, err := os.Stat(releases); err != nil {
		return rel, errors.New("project không tồn tại")
	}
	tmp, err := os.CreateTemp(releases, ".upload-*")
	if err != nil {
		return rel, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, MaxBinary+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return rel, fmt.Errorf("ghi file tải lên: %w", err)
	}
	if n > MaxBinary {
		return rel, fmt.Errorf("file lớn hơn giới hạn %d MB", MaxBinary>>20)
	}
	if n == 0 {
		return rel, errors.New("file rỗng")
	}
	if err := checkELF(tmpPath, m.Arch); err != nil {
		return rel, err
	}

	now := m.now().UTC()
	id := now.Format("20060102-150405")
	for i := 1; ; i++ {
		if _, err := os.Lstat(filepath.Join(releases, id)); os.IsNotExist(err) {
			break
		}
		id = fmt.Sprintf("%s-%d", now.Format("20060102-150405"), i)
		if i > 999 {
			return rel, errors.New("quá nhiều bản tải lên trong cùng một giây")
		}
	}
	relDir := filepath.Join(releases, id)
	if err := os.Mkdir(relDir, 0o755); err != nil {
		return rel, err
	}
	// Explicit, for the same umask reason as in Create: the app's user must
	// be able to enter the release directory to execute the binary.
	if err := os.Chmod(relDir, 0o755); err != nil {
		os.RemoveAll(relDir)
		return rel, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	app := filepath.Join(relDir, "app")
	if err := os.Rename(tmpPath, app); err != nil {
		os.RemoveAll(relDir)
		return rel, err
	}
	if err := os.Chmod(app, 0o755); err != nil {
		os.RemoveAll(relDir)
		return rel, err
	}
	if err := os.WriteFile(filepath.Join(relDir, "sha256"), []byte(sum+"\n"), 0o644); err != nil {
		os.RemoveAll(relDir)
		return rel, err
	}
	if err := m.point(name, id); err != nil {
		os.RemoveAll(relDir)
		return rel, err
	}
	m.prune(name)
	rel = rpc.Release{ID: id, Time: now.Unix(), Size: n, SHA256: sum, Current: true}
	return rel, m.systemctl(ctx, "restart", UnitName(name))
}

// Releases lists a project's uploaded binaries, newest first.
func (m *Manager) Releases(name string) []rpc.Release {
	out := []rpc.Release{}
	if checkName(name) != nil {
		return out
	}
	dir := filepath.Join(m.Dir(name), "releases")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	cur := m.currentID(name)
	for _, e := range entries {
		if !e.IsDir() || !reRelease.MatchString(e.Name()) {
			continue
		}
		st, err := os.Stat(filepath.Join(dir, e.Name(), "app"))
		if err != nil {
			continue
		}
		rel := rpc.Release{ID: e.Name(), Size: st.Size(), Time: st.ModTime().Unix(), Current: e.Name() == cur}
		if t, err := time.ParseInLocation("20060102-150405", e.Name()[:15], time.UTC); err == nil {
			rel.Time = t.Unix()
		}
		if b, err := os.ReadFile(filepath.Join(dir, e.Name(), "sha256")); err == nil {
			rel.SHA256 = strings.TrimSpace(string(b))
		}
		out = append(out, rel)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out
}

// prune removes the oldest releases beyond keepReleases, never the current one.
func (m *Manager) prune(name string) {
	rels := m.Releases(name)
	kept := 0
	for _, r := range rels {
		if r.Current {
			continue
		}
		kept++
		if kept > keepReleases {
			_ = os.RemoveAll(filepath.Join(m.Dir(name), "releases", r.ID))
		}
	}
}

// Activate makes an earlier release current again and restarts the project.
func (m *Manager) Activate(ctx context.Context, name, id string) error {
	if err := checkName(name); err != nil {
		return err
	}
	if !reRelease.MatchString(id) {
		return errors.New("mã bản phát hành không hợp lệ")
	}
	if _, err := os.Stat(filepath.Join(m.Dir(name), "releases", id, "app")); err != nil {
		return errors.New("không tìm thấy bản phát hành này")
	}
	if err := m.point(name, id); err != nil {
		return err
	}
	return m.systemctl(ctx, "restart", UnitName(name))
}

// Action starts, stops or restarts a project.
func (m *Manager) Action(ctx context.Context, name, action string) error {
	if err := checkName(name); err != nil {
		return err
	}
	switch action {
	case "start", "restart":
		if !m.hasBinary(name) {
			return errors.New("project chưa có binary: hãy tải binary lên trước")
		}
	case "stop":
	default:
		return errors.New("hành động phải là start, stop hoặc restart")
	}
	return m.systemctl(ctx, action, UnitName(name))
}

// Status reports the live state of a project.
func (m *Manager) Status(ctx context.Context, name string, port int) rpc.ProjectStatus {
	has := m.hasBinary(name)
	if m.Dry {
		st := rpc.ProjectStatus{State: "stopped"}
		if !has {
			st.State = "no_binary"
		}
		return st
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	res, err := m.run.Run(cctx, "systemctl", "show", "--timestamp=unix", UnitName(name),
		"-p", "ActiveState,SubState,MainPID,NRestarts,ActiveEnterTimestamp,MemoryCurrent,CPUUsageNSec,Result,ExecMainCode,ExecMainStatus")
	if err != nil {
		st := rpc.ProjectStatus{State: "stopped"}
		if !has {
			st.State = "no_binary"
		}
		return st
	}
	st := statusFromShow(ParseShow(res.Stdout), has)
	if st.State == "running" && port > 0 {
		// Is the app actually accepting connections on its port?
		if c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 200*time.Millisecond); err == nil {
			c.Close()
			st.Listening = true
		}
	}
	return st
}

// Logs returns journal lines of a project: the last `lines`, or only what
// came after cursor when one is given.
func (m *Manager) Logs(ctx context.Context, name string, lines int, after string) ([]rpc.LogEntry, string, error) {
	if err := checkName(name); err != nil {
		return nil, "", err
	}
	if lines <= 0 || lines > 2000 {
		lines = 200
	}
	if m.Dry {
		return []rpc.LogEntry{}, after, nil
	}
	args := []string{"-u", UnitName(name), "-o", "json", "--no-pager", "-n", strconv.Itoa(lines)}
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
