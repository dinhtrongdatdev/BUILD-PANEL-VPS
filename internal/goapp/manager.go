package goapp

import (
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/user"
	"path"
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
	// keepReleases is how many old releases stay available for rollback.
	keepReleases = 5

	// appLink is, in every release, a symlink to the program to run. The
	// unit always starts <project>/current/.vpanel-app, whatever the
	// executable is called inside a given release.
	appLink = reservedPrefix + "-app"
	// metaFile records what was uploaded to make a release.
	metaFile = reservedPrefix + "-release"
	// linkBase is what a symlink in the data directory points through when
	// it exposes something from the release in use. Going through "current"
	// means a rollback switches every such link at once.
	linkBase = "../current/"
)

var reRelease = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}(-[0-9]{1,3})?$`)

// Manager owns the on-disk layout and the systemd units of all projects:
//
//	<Root>/<name>/releases/<id>/      one upload: a binary, or an unpacked archive
//	                    .vpanel-app   symlink to the program inside it
//	<Root>/<name>/current             symlink to the release in use
//	<Root>/<name>/data/               the app's working directory, the only place it may write;
//	                                  release directories appear here as read-only links
//	<Root>/<name>/env                 environment file, readable by root only
//	<UnitDir>/vpanel-app-<name>.service
//
// Releases belong to root and are read-only to the app, so a compromised app
// cannot replace its own program. The data directory belongs to the app, so
// everything the panel does inside it goes through an os.Root: the app
// cannot use a planted symlink to make root write somewhere else.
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

// ids returns the uid and gid of the project's account (-1, -1 in dry mode).
func (m *Manager) ids(name string) (uid, gid int, err error) {
	if m.Dry {
		return -1, -1, nil
	}
	u, err := user.Lookup(UserName(name))
	if err != nil {
		return 0, 0, err
	}
	uid, _ = strconv.Atoi(u.Uid)
	gid, _ = strconv.Atoi(u.Gid)
	return uid, gid, nil
}

// Create makes the account, the directories and the unit for a new project.
// Nothing runs until something is uploaded.
func (m *Manager) Create(ctx context.Context, s rpc.ProjectSettings) error {
	dir := m.Dir(s.Name)
	if _, err := os.Lstat(dir); err == nil {
		return fmt.Errorf("thư mục %s đã tồn tại", dir)
	}
	if !m.Dry {
		if _, err := user.Lookup(UserName(s.Name)); err != nil {
			if _, err := m.run.Run(ctx, "useradd", "--system", "--user-group", "--no-create-home",
				"--home-dir", filepath.Join(dir, "data"), "--shell", "/usr/sbin/nologin", UserName(s.Name)); err != nil {
				return fmt.Errorf("tạo user %s: %w", UserName(s.Name), err)
			}
		}
	}
	uid, gid, err := m.ids(s.Name)
	if err != nil {
		return err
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
	if _, err := m.syncData(s); err != nil {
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

// Apply rewrites a project's configuration, brings its data directory in
// line with the settings and restarts it if it is running.
func (m *Manager) Apply(ctx context.Context, s rpc.ProjectSettings) ([]string, error) {
	if err := m.writeConfig(s); err != nil {
		return nil, err
	}
	if err := m.systemctl(ctx, "daemon-reload"); err != nil {
		return nil, err
	}
	notes, err := m.syncData(s)
	if err != nil {
		return notes, err
	}
	return notes, m.systemctl(ctx, "try-restart", UnitName(s.Name))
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

// hasBinary reports whether the release in use has a program to run.
func (m *Manager) hasBinary(name string) bool {
	st, err := os.Stat(filepath.Join(m.Dir(name), "current", appLink))
	return err == nil && st.Mode().IsRegular()
}

func (m *Manager) currentID(name string) string {
	target, err := os.Readlink(filepath.Join(m.Dir(name), "current"))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

// point switches the "current" symlink.
func (m *Manager) point(name, id string) error {
	dir := m.Dir(name)
	tmp := filepath.Join(dir, "current.vpanel-tmp")
	_ = os.Remove(tmp)
	if err := os.Symlink(filepath.Join("releases", id), tmp); err != nil {
		return err
	}
	cur := filepath.Join(dir, "current")
	// On Linux rename replaces the old link in one step: the service never
	// sees a moment without a program.
	err := os.Rename(tmp, cur)
	if err != nil && runtime.GOOS != "linux" {
		// Other systems (development only) cannot rename over a link.
		_ = os.Remove(cur)
		err = os.Rename(tmp, cur)
	}
	return err
}

// releaseMeta is stored in each release as metaFile.
type releaseMeta struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Exec   string `json:"exec"`
	Files  int    `json:"files"`
}

// Upload stores r as a new release, makes it current and (re)starts the
// project. r is either a Linux binary or a .zip / .tar.gz holding the binary
// and the directories it needs. notes lists anything the administrator
// should know about how the release was put in place.
func (m *Manager) Upload(ctx context.Context, s rpc.ProjectSettings, r io.Reader) (rel rpc.Release, notes []string, err error) {
	name := s.Name
	if err := checkName(name); err != nil {
		return rel, nil, err
	}
	releases := filepath.Join(m.Dir(name), "releases")
	if _, err := os.Stat(releases); err != nil {
		return rel, nil, errors.New("project không tồn tại")
	}
	tmp, err := os.CreateTemp(releases, ".upload-*")
	if err != nil {
		return rel, nil, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, MaxBinary+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return rel, nil, fmt.Errorf("ghi file tải lên: %w", err)
	}
	if n > MaxBinary {
		return rel, nil, fmt.Errorf("file lớn hơn giới hạn %d MB", MaxBinary>>20)
	}
	if n == 0 {
		return rel, nil, errors.New("file rỗng")
	}
	kind, err := sniff(tmpPath)
	if err != nil {
		return rel, nil, err
	}
	if kind == kindUnknown {
		return rel, nil, errors.New("file phải là binary Linux (GOOS=linux go build) hoặc một gói .zip / .tar.gz chứa binary và các thư mục đi kèm")
	}
	if kind == kindELF {
		// Check before creating anything, so a wrong binary leaves no trace.
		if err := checkELF(tmpPath, m.Arch); err != nil {
			return rel, nil, err
		}
	}

	now := m.now().UTC()
	id := now.Format("20060102-150405")
	for i := 1; ; i++ {
		if _, err := os.Lstat(filepath.Join(releases, id)); os.IsNotExist(err) {
			break
		}
		id = fmt.Sprintf("%s-%d", now.Format("20060102-150405"), i)
		if i > 999 {
			return rel, nil, errors.New("quá nhiều bản tải lên trong cùng một giây")
		}
	}
	relDir := filepath.Join(releases, id)
	if err := os.Mkdir(relDir, 0o755); err != nil {
		return rel, nil, err
	}
	// From here on, a failure must not leave a half-made release behind.
	fail := func(err error) (rpc.Release, []string, error) {
		os.RemoveAll(relDir)
		return rpc.Release{}, nil, err
	}
	// Explicit, for the same umask reason as in Create: the app's user must
	// be able to enter the release directory to execute the program.
	if err := os.Chmod(relDir, 0o755); err != nil {
		return fail(err)
	}

	meta := releaseMeta{Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}
	if kind == kindELF {
		if err := os.Rename(tmpPath, filepath.Join(relDir, "app")); err != nil {
			return fail(err)
		}
		meta.Exec, meta.Files = "app", 1
	} else {
		if meta.Files, err = unpack(kind, tmpPath, relDir); err != nil {
			return fail(err)
		}
		if meta.Exec, err = findExec(relDir, s.Exec, name, m.Arch); err != nil {
			return fail(err)
		}
	}
	if err := os.Chmod(filepath.Join(relDir, filepath.FromSlash(meta.Exec)), 0o755); err != nil {
		return fail(err)
	}
	if err := os.Symlink(filepath.FromSlash(meta.Exec), filepath.Join(relDir, appLink)); err != nil {
		return fail(err)
	}
	raw, _ := json.Marshal(meta)
	if err := os.WriteFile(filepath.Join(relDir, metaFile), append(raw, '\n'), 0o644); err != nil {
		return fail(err)
	}
	if err := os.Chmod(filepath.Join(relDir, metaFile), 0o644); err != nil {
		return fail(err)
	}
	if err := m.point(name, id); err != nil {
		return fail(err)
	}
	notes, err = m.syncData(s)
	if err != nil {
		return rel, notes, err
	}
	m.prune(name)
	rel = rpc.Release{ID: id, Time: now.Unix(), Size: meta.Size, SHA256: meta.SHA256, Current: true, Exec: meta.Exec, Files: meta.Files}
	return rel, notes, m.systemctl(ctx, "restart", UnitName(name))
}

// isOurLink reports whether a symlink target was made by syncData.
func isOurLink(target string) bool {
	return strings.HasPrefix(filepath.ToSlash(target), linkBase)
}

// syncData makes the app's working directory reflect the release in use.
//
// Each top-level entry of the release (other than the program itself) shows
// up in the data directory as a symlink through "current", so ./web or
// ./templates resolve to the release's read-only copy and follow a
// rollback. Directories listed as writable are real directories owned by
// the app instead: created empty, or seeded from the release the first time,
// and then left alone forever. Whatever the app itself created is never
// touched; if a release brings an entry of the same name, that is reported.
//
// The data directory is writable by the app, so every operation in it goes
// through an os.Root: a symlink planted there cannot redirect what root
// does to anywhere outside the directory.
func (m *Manager) syncData(s rpc.ProjectSettings) (notes []string, err error) {
	dir := m.Dir(s.Name)
	uid, gid, err := m.ids(s.Name)
	if err != nil {
		return nil, err
	}
	data, err := os.OpenRoot(filepath.Join(dir, "data"))
	if err != nil {
		return nil, err
	}
	defer data.Close()

	own := func(name string) {
		if !m.Dry {
			_ = data.Lchown(name, uid, gid)
		}
	}
	// ourLink reports whether name is a symlink that syncData made.
	ourLink := func(name string) bool {
		st, err := data.Lstat(name)
		if err != nil || st.Mode()&fs.ModeSymlink == 0 {
			return false
		}
		target, err := data.Readlink(name)
		return err == nil && isOurLink(target)
	}
	writable := map[string]bool{}
	for _, w := range s.Writable {
		writable[w] = true
	}

	inRelease := map[string]bool{}
	if cur := m.currentID(s.Name); cur != "" {
		relDir := filepath.Join(dir, "releases", cur)
		execTop := ""
		if raw, rerr := os.ReadFile(filepath.Join(relDir, metaFile)); rerr == nil {
			var meta releaseMeta
			if json.Unmarshal(raw, &meta) == nil && !strings.Contains(meta.Exec, "/") {
				execTop = meta.Exec
			}
		}
		entries, err := os.ReadDir(relDir)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, reservedPrefix) || name == execTop {
				continue
			}
			inRelease[name] = true
			_, lerr := data.Lstat(name)
			exists := lerr == nil
			ours := exists && ourLink(name)
			switch {
			case writable[name] && e.IsDir():
				// A writable directory is a real directory. Seed it from the
				// release only while the app has nothing there: missing, or
				// still empty.
				if ours {
					if err := data.Remove(name); err != nil {
						return notes, err
					}
					exists = false
				}
				if !exists || emptyDir(data, name) {
					if err := copyTree(filepath.Join(relDir, name), data, name, own); err != nil {
						return notes, err
					}
				}
			case !exists:
				// The separator matters only off Linux (development machines).
				if err := data.Symlink(filepath.FromSlash(linkBase+name), name); err != nil {
					return notes, err
				}
			case ours:
				// Already linked; the link goes through "current", so it now
				// points at this release.
			default:
				notes = append(notes, fmt.Sprintf("Bỏ qua %q trong gói: thư mục dữ liệu đã có mục cùng tên do ứng dụng tạo ra.", name))
			}
		}
	}
	// Writable directories exist even when the release does not ship them.
	for name := range writable {
		if ourLink(name) {
			if err := data.Remove(name); err != nil {
				return notes, err
			}
		}
		if _, lerr := data.Lstat(name); lerr != nil {
			if err := data.Mkdir(name, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
				return notes, err
			}
			_ = data.Chmod(name, 0o750)
			own(name)
		}
	}
	// Drop links to things this release no longer has.
	top, err := fs.ReadDir(data.FS(), ".")
	if err != nil {
		return notes, err
	}
	for _, e := range top {
		if e.Type()&fs.ModeSymlink == 0 {
			continue
		}
		target, rerr := data.Readlink(e.Name())
		if rerr != nil || !isOurLink(target) {
			continue
		}
		if !inRelease[path.Base(filepath.ToSlash(target))] {
			_ = data.Remove(e.Name())
		}
	}
	sort.Strings(notes)
	return notes, nil
}

// emptyDir reports whether name is a real directory with nothing in it.
func emptyDir(root *os.Root, name string) bool {
	st, err := root.Lstat(name)
	if err != nil || !st.IsDir() {
		return false
	}
	f, err := root.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	_, err = f.ReadDir(1)
	return errors.Is(err, io.EOF)
}

// copyTree copies the directory src (in a release: regular files and
// directories only) to dst inside root, handing each new entry to own.
func copyTree(src string, root *os.Root, dst string, own func(string)) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			if err := root.Mkdir(target, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
			_ = root.Chmod(target, 0o750)
		case d.Type().IsRegular():
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			out, err := root.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
			if err != nil {
				in.Close()
				return err
			}
			_, err = io.Copy(out, in)
			in.Close()
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
			_ = root.Chmod(target, 0o640)
		default:
			return nil
		}
		own(target)
		return nil
	})
}

// Releases lists a project's uploads, newest first.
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
		raw, err := os.ReadFile(filepath.Join(dir, e.Name(), metaFile))
		if err != nil {
			continue // not a finished release
		}
		var meta releaseMeta
		if json.Unmarshal(raw, &meta) != nil {
			continue
		}
		rel := rpc.Release{ID: e.Name(), Size: meta.Size, SHA256: meta.SHA256, Exec: meta.Exec, Files: meta.Files, Current: e.Name() == cur}
		if t, err := time.ParseInLocation("20060102-150405", e.Name()[:15], time.UTC); err == nil {
			rel.Time = t.Unix()
		}
		out = append(out, rel)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out
}

// prune removes the oldest releases beyond keepReleases, never the current one.
func (m *Manager) prune(name string) {
	kept := 0
	for _, r := range m.Releases(name) {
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
func (m *Manager) Activate(ctx context.Context, s rpc.ProjectSettings, id string) ([]string, error) {
	if err := checkName(s.Name); err != nil {
		return nil, err
	}
	if !reRelease.MatchString(id) {
		return nil, errors.New("mã bản phát hành không hợp lệ")
	}
	if st, err := os.Stat(filepath.Join(m.Dir(s.Name), "releases", id, appLink)); err != nil || !st.Mode().IsRegular() {
		return nil, errors.New("không tìm thấy bản phát hành này")
	}
	if err := m.point(s.Name, id); err != nil {
		return nil, err
	}
	notes, err := m.syncData(s)
	if err != nil {
		return notes, err
	}
	return notes, m.systemctl(ctx, "restart", UnitName(s.Name))
}

// Action starts, stops or restarts a project.
func (m *Manager) Action(ctx context.Context, name, action string) error {
	if err := checkName(name); err != nil {
		return err
	}
	switch action {
	case "start", "restart":
		if !m.hasBinary(name) {
			return errors.New("project chưa có gì để chạy: hãy tải binary hoặc gói lên trước")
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
	idle := rpc.ProjectStatus{State: "stopped"}
	if !has {
		idle.State = "no_binary"
	}
	if m.Dry {
		return idle
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	res, err := m.run.Run(cctx, "systemctl", "show", "--timestamp=unix", UnitName(name),
		"-p", "ActiveState,SubState,MainPID,NRestarts,ActiveEnterTimestamp,MemoryCurrent,CPUUsageNSec,Result,ExecMainCode,ExecMainStatus")
	if err != nil {
		return idle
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
