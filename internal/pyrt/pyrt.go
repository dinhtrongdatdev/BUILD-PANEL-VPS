// Package pyrt provides Python for the panel's Python projects: CPython
// builds managed by uv (Astral's python-build-standalone), kept in
// /opt/vpanel/python, apart from Ubuntu's own python3, which apt and
// cloud-init need untouched. Several versions live side by side; each
// project gets its own virtual environment in its folder.
//
// uv itself is pinned here by version and SHA-256 and installed by the panel.
// Every uv command runs as a transient systemd service with a sandbox:
// installing Python as root may only write Python's folder and uv's cache;
// installing a project's packages runs as the project's own user and may
// only write the project's folder, because building a package runs code
// from the internet.
package pyrt

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpanel/internal/execx"
)

const (
	UVVersion = "0.13.13"
	Root      = "/opt/vpanel"
	UVPath    = Root + "/bin/uv"
	PythonDir = Root + "/python"
	// CacheDir is uv's cache for Python downloads (root's).
	CacheDir = "/var/cache/vpanel/uv"
	// Venv is a project's environment, inside its folder.
	Venv = ".venv"
)

type uvAsset struct{ target, sha256 string }

// The release files of UVVersion (github.com/astral-sh/uv/releases).
var uvAssets = map[string]uvAsset{
	"amd64": {"x86_64-unknown-linux-gnu", "f5721ccf97321af0b405ca7d615a830a332848e3dfb293bcd93e95c829ab37a9"},
	"arm64": {"aarch64-unknown-linux-gnu", "0fde2c32458c8679c6abfd391a99a3c313527d777859ac2331aa9882bff0aa9e"},
}

// archNames: how python-build-standalone names the machine.
var archNames = map[string]string{"amd64": "x86_64", "arm64": "aarch64"}

// reMinor: the versions offered. 3.10 reached its end of life in October
// 2026; older ones get no security fixes either.
var reMinor = regexp.MustCompile(`^3\.(1[1-9]|[2-9][0-9])$`)

// ValidMinor reports whether s is a Python version the panel offers ("3.13").
func ValidMinor(s string) bool { return reMinor.MatchString(s) }

// MinorOf turns "3.13.1" into "3.13".
func MinorOf(full string) string {
	p := strings.SplitN(full, ".", 3)
	if len(p) < 2 {
		return ""
	}
	return p[0] + "." + p[1]
}

// Version is an installed Python.
type Version struct {
	Full  string // 3.13.1
	Minor string // 3.13
}

// Manager installs uv and Python, and prepares projects' environments.
type Manager struct {
	Run  *execx.Runner
	Arch string
	Dry  bool
	// Dirs, replaceable in tests.
	UVPath, PythonDir string

	hc      *http.Client
	mu      sync.Mutex
	avail   []string
	availAt time.Time
}

func New(run *execx.Runner, arch string, dry bool) *Manager {
	return &Manager{Run: run, Arch: arch, Dry: dry, UVPath: UVPath, PythonDir: PythonDir,
		hc: &http.Client{Timeout: 5 * time.Minute}}
}

// ---- uv ----

func (m *Manager) stampPath() string { return m.UVPath + ".version" }

// UV is the installed uv's version ("" when there is none).
func (m *Manager) UV() string {
	if _, err := os.Stat(m.UVPath); err != nil {
		return ""
	}
	b, err := os.ReadFile(m.stampPath())
	if err != nil {
		return "?"
	}
	return strings.TrimSpace(string(b))
}

// Log receives progress lines.
type Log interface {
	Printf(format string, a ...any)
	Write(p []byte) (int, error)
}

// EnsureUV installs the pinned uv unless it is already there.
func (m *Manager) EnsureUV(ctx context.Context, log Log) error {
	if m.UV() == UVVersion {
		return nil
	}
	a, ok := uvAssets[m.Arch]
	if !ok {
		return fmt.Errorf("không có uv cho kiến trúc %s", m.Arch)
	}
	url := fmt.Sprintf("https://github.com/astral-sh/uv/releases/download/%s/uv-%s.tar.gz", UVVersion, a.target)
	log.Printf("Tải uv %s: %s", UVVersion, url)
	if m.Dry {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "vpanel")
	res, err := m.hc.Do(req)
	if err != nil {
		return fmt.Errorf("tải uv: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("tải uv: HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 128<<20))
	if err != nil {
		return fmt.Errorf("tải uv: %w", err)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != a.sha256 {
		return fmt.Errorf("uv tải về sai mã SHA-256 (%s, cần %s): đã hủy", got, a.sha256)
	}
	log.Printf("Mã SHA-256 khớp: %s", a.sha256)
	bin, err := untarFile(data, "uv")
	if err != nil {
		return err
	}
	if err := m.publicDirs(); err != nil {
		return err
	}
	tmp := m.UVPath + ".new"
	if err := os.WriteFile(tmp, bin, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	if err := os.Rename(tmp, m.UVPath); err != nil {
		return err
	}
	return os.WriteFile(m.stampPath(), []byte(UVVersion+"\n"), 0o644)
}

// publicDirs makes uv's and Python's folders, owned by root and readable by
// everyone: projects run uv and Python as their own users. The core runs
// with umask 077, so the mode is set explicitly, also on folders made by an
// earlier version.
func (m *Manager) publicDirs() error {
	for _, d := range []string{filepath.Dir(filepath.Dir(m.UVPath)), filepath.Dir(m.UVPath), m.PythonDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
		if err := os.Chmod(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// untarFile returns the file called name (in any folder) from a .tar.gz.
func untarFile(data []byte, name string) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("không thấy %s trong file tải về", name)
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && filepath.Base(h.Name) == name {
			return io.ReadAll(io.LimitReader(tr, 256<<20))
		}
	}
}

// ---- running uv ----

// sandboxRoot: what a uv command run as root may touch.
func (m *Manager) rootArgs() []string {
	return []string{
		"--wait", "--pipe", "--collect", "--quiet", "--service-type=exec",
		"--description", "VPanel: Python",
		"-p", "ProtectSystem=strict",
		"-p", "ReadWritePaths=" + m.PythonDir + " " + CacheDir,
		"-p", "ProtectHome=yes", "-p", "PrivateTmp=yes", "-p", "PrivateDevices=yes",
		"-p", "NoNewPrivileges=yes", "-p", "ProtectKernelTunables=yes", "-p", "ProtectControlGroups=yes",
		"-E", "UV_PYTHON_INSTALL_DIR=" + m.PythonDir,
		"-E", "UV_CACHE_DIR=" + CacheDir,
		"-E", "HOME=" + CacheDir,
		"-E", "UV_NO_CONFIG=1",
		"-E", "UV_NO_PROGRESS=1",
		"-E", "UV_PYTHON_INSTALL_BIN=0",
	}
}

func (m *Manager) uvRoot(ctx context.Context, out io.Writer, errOut io.Writer, args ...string) error {
	if m.Dry {
		return nil
	}
	if err := m.publicDirs(); err != nil {
		return err
	}
	if err := os.MkdirAll(CacheDir, 0o700); err != nil {
		return err
	}
	a := append(m.rootArgs(), m.UVPath)
	return m.Run.RunStream(ctx, execx.Stream{Stdout: out, Stderr: errOut}, "systemd-run", append(a, args...)...)
}

// ---- Python versions ----

// reInstall is a patch release's folder, e.g. cpython-3.13.1-linux-x86_64-gnu.
var reInstall = regexp.MustCompile(`^cpython-(3\.[0-9]+\.[0-9]+)-linux-([a-z0-9_]+)-gnu$`)

// Installed lists the Python versions in PythonDir, the newest patch of
// each minor version, newest first.
func (m *Manager) Installed() []Version {
	ents, err := os.ReadDir(m.PythonDir)
	if err != nil {
		return nil
	}
	best := map[string]string{}
	for _, e := range ents {
		mm := reInstall.FindStringSubmatch(e.Name())
		if mm == nil || mm[2] != archNames[m.Arch] || !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		minor := MinorOf(mm[1])
		if !ValidMinor(minor) {
			continue
		}
		if cur, ok := best[minor]; !ok || Newer(mm[1], cur) {
			best[minor] = mm[1]
		}
	}
	var out []Version
	for minor, full := range best {
		out = append(out, Version{Full: full, Minor: minor})
	}
	sort.Slice(out, func(i, j int) bool { return Newer(out[i].Full, out[j].Full) })
	return out
}

// IsInstalled reports whether a minor version is installed.
func (m *Manager) IsInstalled(minor string) bool {
	for _, v := range m.Installed() {
		if v.Minor == minor {
			return true
		}
	}
	return false
}

// Newer reports whether dotted version a is after b.
func Newer(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			return x > y
		}
	}
	return len(pa) > len(pb)
}

// Available lists the newest patch of each minor version uv can install
// here, newest first (from uv's own list; kept for six hours).
func (m *Manager) Available(ctx context.Context) ([]string, error) {
	m.mu.Lock()
	if m.avail != nil && time.Since(m.availAt) < 6*time.Hour {
		out := m.avail
		m.mu.Unlock()
		return out, nil
	}
	m.mu.Unlock()
	if m.UV() == "" {
		return nil, errors.New("chưa cài uv")
	}
	var out, errb bytes.Buffer
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := m.uvRoot(cctx, &out, &errb, "python", "list", "--only-downloads", "--output-format", "json"); err != nil {
		return nil, fmt.Errorf("%v %s", err, strings.TrimSpace(errb.String()))
	}
	list := parseDownloads(out.Bytes(), archNames[m.Arch])
	m.mu.Lock()
	m.avail, m.availAt = list, time.Now()
	m.mu.Unlock()
	return list, nil
}

// parseDownloads reads `uv python list --output-format json`: the newest
// default (not free-threaded, not debug) CPython of each minor version.
func parseDownloads(b []byte, arch string) []string {
	var rows []map[string]any
	if json.Unmarshal(b, &rows) != nil {
		return nil
	}
	best := map[string]string{}
	for _, r := range rows {
		key, _ := r["key"].(string)
		mm := reInstall.FindStringSubmatch(key)
		if mm == nil || (arch != "" && mm[2] != arch) {
			continue
		}
		minor := MinorOf(mm[1])
		if !ValidMinor(minor) {
			continue
		}
		if cur, ok := best[minor]; !ok || Newer(mm[1], cur) {
			best[minor] = mm[1]
		}
	}
	out := make([]string, 0, len(best))
	for _, v := range best {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return Newer(out[i], out[j]) })
	return out
}

func (m *Manager) forget() {
	m.mu.Lock()
	m.availAt = time.Time{}
	m.mu.Unlock()
}

// Install installs a minor version (its newest patch).
func (m *Manager) Install(ctx context.Context, log Log, minor string) error {
	if !ValidMinor(minor) {
		return fmt.Errorf("phiên bản Python không hợp lệ: %q", minor)
	}
	if err := m.EnsureUV(ctx, log); err != nil {
		return err
	}
	log.Printf("$ uv python install %s", minor)
	defer m.forget()
	return m.uvRoot(ctx, log, log, "python", "install", "--no-bin", minor)
}

// Upgrade brings a minor version to its newest patch (security fixes).
// Projects' environments follow it at their next start.
func (m *Manager) Upgrade(ctx context.Context, log Log, minor string) error {
	if !ValidMinor(minor) {
		return fmt.Errorf("phiên bản Python không hợp lệ: %q", minor)
	}
	if err := m.EnsureUV(ctx, log); err != nil {
		return err
	}
	log.Printf("$ uv python install --upgrade %s", minor)
	return m.uvRoot(ctx, log, log, "python", "install", "--no-bin", "--upgrade", minor)
}

// Uninstall removes a minor version.
func (m *Manager) Uninstall(ctx context.Context, log Log, minor string) error {
	if !ValidMinor(minor) {
		return fmt.Errorf("phiên bản Python không hợp lệ: %q", minor)
	}
	log.Printf("$ uv python uninstall %s", minor)
	defer m.forget()
	return m.uvRoot(ctx, log, log, "python", "uninstall", minor)
}

// ---- a project's environment ----

// Project is what preparing a project's environment needs.
type Project struct {
	User   string // the project's system account
	Dir    string // its folder, on disk
	Python string // minor version
	// Server is installed into the environment when the project's code
	// does not bring it ("gunicorn", "uvicorn", or "").
	Server string
	// NoBuild: install ready-made wheels only, never build from source.
	NoBuild bool
}

// VenvPython is the project environment's interpreter.
func VenvPython(dir string) string { return path.Join(dir, Venv, "bin", "python") }

// Code is what a project's folder holds, for the steps on its page: whether
// code was uploaded, which file lists its packages and whether the file it
// starts from is there.
type Code struct {
	// Files: entries in the folder besides .venv (at most codeCountMax).
	Files int `json:"files"`
	// Deps: "uv.lock", "requirements.txt", "pyproject.toml" or "" (none),
	// the file Prepare installs from.
	Deps string `json:"deps"`
	// Entry: the file the app starts from, relative to the folder
	// ("app.py", "mysite/wsgi.py"); "" when it cannot be told (python -m …).
	Entry      string `json:"entry"`
	EntryFound bool   `json:"entry_found"`
}

const codeCountMax = 1000

func emptyDir(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	_, err = f.Readdirnames(1)
	return err == io.EOF
}

// Inspect reads a project folder. app is "module:variable" for gunicorn and
// uvicorn; args the command after python otherwise (app == "").
func Inspect(dir, app string, args []string) Code {
	var c Code
	if f, err := os.Open(dir); err == nil {
		for c.Files < codeCountMax {
			entries, err := f.ReadDir(64)
			for _, e := range entries {
				// The folders the panel makes for the app to write are
				// not code until something is put in them.
				if e.Name() == Venv || (e.IsDir() && emptyDir(filepath.Join(dir, e.Name()))) {
					continue
				}
				if c.Files < codeCountMax {
					c.Files++
				}
			}
			if err != nil {
				break
			}
		}
		f.Close()
	}
	switch {
	case exists(filepath.Join(dir, "uv.lock")) && exists(filepath.Join(dir, "pyproject.toml")):
		c.Deps = "uv.lock"
	case exists(filepath.Join(dir, "requirements.txt")):
		c.Deps = "requirements.txt"
	case exists(filepath.Join(dir, "pyproject.toml")):
		c.Deps = "pyproject.toml"
	}
	var candidates []string
	if app != "" {
		mod, _, _ := strings.Cut(app, ":")
		if mod != "" && !strings.Contains(mod, "/") {
			p := strings.ReplaceAll(mod, ".", "/")
			candidates = []string{p + ".py", p + "/__init__.py"}
		}
	} else if len(args) > 0 && strings.HasSuffix(args[0], ".py") && !strings.HasPrefix(args[0], "-") {
		candidates = []string{path.Clean(strings.TrimPrefix(args[0], "./"))}
	}
	if len(candidates) > 0 && !strings.HasPrefix(candidates[0], "../") && !path.IsAbs(candidates[0]) {
		c.Entry = candidates[0]
		for _, p := range candidates {
			if exists(filepath.Join(dir, filepath.FromSlash(p))) {
				c.Entry, c.EntryFound = p, true
				break
			}
		}
	}
	return c
}

// VenvVersion reads the Python version of a project's environment
// ("3.13.1"), or "" when it has none.
func VenvVersion(dir string) string {
	f, err := os.Open(filepath.Join(dir, Venv, "pyvenv.cfg"))
	if err != nil {
		return ""
	}
	defer f.Close()
	v := parseVenvCfg(f)
	// The environment follows its minor version's newest patch: the
	// interpreter it leads to says which one runs now.
	if real, err := filepath.EvalSymlinks(filepath.Join(dir, Venv, "bin", "python")); err == nil {
		if p := patchFromPath(filepath.ToSlash(real)); p != "" && (v == "" || MinorOf(p) == MinorOf(v)) {
			return p
		}
	}
	return v
}

// patchFromPath finds the release in an interpreter's path
// (.../cpython-3.13.11-linux-x86_64-gnu/bin/python3.13 → 3.13.11).
func patchFromPath(p string) string {
	for _, seg := range strings.Split(p, "/") {
		if m := reInstall.FindStringSubmatch(seg); m != nil {
			return m[1]
		}
	}
	return ""
}

func parseVenvCfg(r io.Reader) string {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "version_info", "version":
			v = strings.TrimSpace(v)
			// version_info may be "3.13.1.final.0"
			if p := strings.Split(v, "."); len(p) >= 3 {
				return strings.Join(p[:3], ".")
			}
			return v
		}
	}
	return ""
}

// userArgs: what a command run as the project's user may touch.
func (m *Manager) userArgs(p Project) []string {
	cache := path.Join(p.Dir, ".cache")
	return []string{
		"--wait", "--pipe", "--collect", "--quiet", "--service-type=exec",
		"--description", "VPanel: Python packages for " + p.User,
		"--uid=" + p.User, "--gid=" + p.User,
		"--working-directory=" + p.Dir,
		"-p", "ProtectSystem=strict",
		"-p", "ReadWritePaths=" + p.Dir,
		"-p", "ProtectHome=yes", "-p", "PrivateTmp=yes", "-p", "PrivateDevices=yes",
		"-p", "NoNewPrivileges=yes", "-p", "ProtectKernelTunables=yes", "-p", "ProtectKernelModules=yes",
		"-p", "ProtectControlGroups=yes", "-p", "RestrictSUIDSGID=yes", "-p", "LockPersonality=yes",
		"-p", "CapabilityBoundingSet=", "-p", "Nice=10", "-p", "MemoryMax=2G",
		"-E", "UV_PYTHON_INSTALL_DIR=" + m.PythonDir,
		"-E", "UV_PYTHON_DOWNLOADS=never",
		"-E", "UV_MANAGED_PYTHON=1",
		"-E", "UV_CACHE_DIR=" + path.Join(cache, "uv"),
		"-E", "HOME=" + cache,
		"-E", "UV_NO_PROGRESS=1",
		"-E", "UV_LINK_MODE=copy",
		"-E", "UV_PROJECT_ENVIRONMENT=" + path.Join(p.Dir, Venv),
		"-E", "UV_PYTHON_INSTALL_BIN=0",
	}
}

func (m *Manager) asUser(ctx context.Context, log Log, p Project, prog string, args ...string) error {
	if m.Dry {
		return nil
	}
	a := append(m.userArgs(p), prog)
	return m.Run.RunStream(ctx, execx.Stream{Stdout: log, Stderr: log}, "systemd-run", append(a, args...)...)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// Prepare makes the project's environment with its Python version and
// installs its packages: from uv.lock (uv sync), requirements.txt or
// pyproject.toml, plus the web server it is started with. Then the
// project's code is compiled to bytecode: the running app may not write
// its own folder.
func (m *Manager) Prepare(ctx context.Context, log Log, p Project) error {
	if !ValidMinor(p.Python) {
		return fmt.Errorf("phiên bản Python không hợp lệ: %q", p.Python)
	}
	if !m.IsInstalled(p.Python) && !m.Dry {
		return fmt.Errorf("chưa cài Python %s: cài trong Ứng dụng → Python trước", p.Python)
	}
	if m.UV() == "" && !m.Dry {
		return errors.New("chưa cài uv: cài một bản Python trong Ứng dụng → Python trước")
	}
	if !m.Dry {
		if err := m.publicDirs(); err != nil {
			return err
		}
	}
	uv := m.UVPath
	venv := path.Join(p.Dir, Venv)
	have := VenvVersion(p.Dir)
	switch {
	case have == "":
		log.Printf("$ uv venv --python %s %s", p.Python, venv)
		if err := m.asUser(ctx, log, p, uv, "venv", "--python", p.Python, "--no-python-downloads", venv); err != nil {
			return fmt.Errorf("tạo môi trường Python: %w", err)
		}
	case MinorOf(have) != p.Python:
		log.Printf("Môi trường đang dùng Python %s, project cần %s: tạo lại", have, p.Python)
		if err := m.asUser(ctx, log, p, uv, "venv", "--clear", "--python", p.Python, "--no-python-downloads", venv); err != nil {
			return fmt.Errorf("tạo lại môi trường Python: %w", err)
		}
	default:
		log.Printf("Môi trường Python %s đã có: %s", have, venv)
	}
	py := VenvPython(p.Dir)
	build := []string{}
	if p.NoBuild {
		build = []string{"--no-build"}
	}
	switch {
	case exists(filepath.Join(p.Dir, "uv.lock")) && exists(filepath.Join(p.Dir, "pyproject.toml")):
		log.Printf("$ uv sync --frozen --no-dev")
		args := append([]string{"sync", "--frozen", "--no-dev", "--compile-bytecode", "--python", py}, build...)
		if err := m.asUser(ctx, log, p, uv, args...); err != nil {
			return fmt.Errorf("cài thư viện (uv sync): %w", err)
		}
	case exists(filepath.Join(p.Dir, "requirements.txt")):
		log.Printf("$ uv pip install -r requirements.txt")
		args := append([]string{"pip", "install", "--python", py, "--compile-bytecode", "-r", "requirements.txt"}, build...)
		if err := m.asUser(ctx, log, p, uv, args...); err != nil {
			return fmt.Errorf("cài thư viện (requirements.txt): %w", err)
		}
	case exists(filepath.Join(p.Dir, "pyproject.toml")):
		log.Printf("$ uv pip install -r pyproject.toml")
		args := append([]string{"pip", "install", "--python", py, "--compile-bytecode", "-r", "pyproject.toml"}, build...)
		if err := m.asUser(ctx, log, p, uv, args...); err != nil {
			return fmt.Errorf("cài thư viện (pyproject.toml): %w", err)
		}
	default:
		log.Printf("Không có requirements.txt, pyproject.toml hay uv.lock: không cài thêm thư viện nào")
	}
	if p.Server != "" && !exists(filepath.Join(venv, "bin", p.Server)) {
		log.Printf("$ uv pip install %s", p.Server)
		args := append([]string{"pip", "install", "--python", py, "--compile-bytecode", p.Server}, build...)
		if err := m.asUser(ctx, log, p, uv, args...); err != nil {
			return fmt.Errorf("cài %s: %w", p.Server, err)
		}
	}
	log.Printf("$ python -m compileall (mã của project)")
	if err := m.asUser(ctx, log, p, py, "-m", "compileall", "-q", "-j", "0",
		"-x", `(^|/)\.(venv|cache|git)(/|$)`, p.Dir); err != nil {
		// A file with a syntax error is the app's problem, not the install's.
		log.Printf("Cảnh báo: có file Python không biên dịch được (%v); app vẫn chạy được nếu không dùng tới nó", err)
	}
	return nil
}
