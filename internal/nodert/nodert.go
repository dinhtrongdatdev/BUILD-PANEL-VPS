// Package nodert provides Node.js for the panel's Node.js projects: the
// official builds from nodejs.org, kept in /opt/vpanel/node, apart from any
// nodejs package of Ubuntu's. Several versions live side by side, one per
// major version: /opt/vpanel/node/24 is a link to the release in use
// (v24.24.0), so projects follow an update at their next start.
//
// Each archive is checked against the SHA-256 list nodejs.org publishes with
// the release (both fetched over HTTPS). Installing a project's packages
// runs as the project's own user in a sandbox and may only write the
// project's folder, because packages run install scripts from the internet.
package nodert

import (
	"archive/tar"
	"bufio"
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
	// Dir holds every installed version.
	Dir     = "/opt/vpanel/node"
	distURL = "https://nodejs.org/dist"

	maxArchive  = 256 << 20
	maxUnpacked = 1 << 30
)

// archNames: how nodejs.org names the machine.
var archNames = map[string]string{"amd64": "x64", "arm64": "arm64"}

// reMajor: the versions offered. Node.js 20 reached its end of life in
// April 2026.
var reMajor = regexp.MustCompile(`^(2[2-9]|[3-9][0-9])$`)

var reFull = regexp.MustCompile(`^v([0-9]{2})\.[0-9]{1,3}\.[0-9]{1,3}$`)

// ValidMajor reports whether s is a Node.js version the panel offers ("24").
func ValidMajor(s string) bool { return reMajor.MatchString(s) }

// MajorOf turns "24.24.0" into "24".
func MajorOf(full string) string {
	m, _, _ := strings.Cut(strings.TrimPrefix(full, "v"), ".")
	return m
}

// Bin is the folder with a major version's node and npm. It leads through
// the version's link: an update does not change it.
func Bin(major string) string { return path.Join(Dir, major, "bin") }

// Version is an installed Node.js.
type Version struct {
	Full  string // 24.24.0
	Major string // 24
}

// Manager installs Node.js, and projects' packages.
type Manager struct {
	Run  *execx.Runner
	Arch string
	Dry  bool
	// Replaceable in tests.
	Dir, URL, LinkDir string

	hc      *http.Client
	mu      sync.Mutex
	avail   []string
	availAt time.Time // when avail (or the last failure) is from
	availEr error
}

func New(run *execx.Runner, arch string, dry bool) *Manager {
	return &Manager{Run: run, Arch: arch, Dry: dry, Dir: Dir, URL: distURL,
		hc: &http.Client{Timeout: 15 * time.Minute}}
}

// Log receives progress lines.
type Log interface {
	Printf(format string, a ...any)
	Write(p []byte) (int, error)
}

// ---- versions ----

// Installed lists the versions in Dir, newest first.
func (m *Manager) Installed() []Version {
	ents, err := os.ReadDir(m.Dir)
	if err != nil {
		return nil
	}
	var out []Version
	for _, e := range ents {
		if !ValidMajor(e.Name()) {
			continue
		}
		target, err := os.Readlink(filepath.Join(m.Dir, e.Name()))
		if err != nil {
			continue
		}
		mm := reFull.FindStringSubmatch(target)
		if mm == nil || mm[1] != e.Name() || !exists(filepath.Join(m.Dir, target, "bin", "node")) {
			continue
		}
		out = append(out, Version{Full: strings.TrimPrefix(target, "v"), Major: e.Name()})
	}
	sort.Slice(out, func(i, j int) bool { return Newer(out[i].Full, out[j].Full) })
	return out
}

// Full is the installed release of a major version ("" when there is none).
func (m *Manager) Full(major string) string {
	for _, v := range m.Installed() {
		if v.Major == major {
			return v.Full
		}
	}
	return ""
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

// Available lists the newest release of each LTS version for this machine,
// newest first (kept for six hours; a failure for one minute).
func (m *Manager) Available(ctx context.Context) ([]string, error) {
	if m.Dry {
		return nil, errors.New("chế độ phát triển")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	keep := 6 * time.Hour
	if m.availEr != nil {
		keep = time.Minute
	}
	if !m.availAt.IsZero() && time.Since(m.availAt) < keep {
		return m.avail, m.availEr
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	b, err := m.get(cctx, m.URL+"/index.json", 16<<20)
	if err == nil {
		m.avail = parseIndex(b, archNames[m.Arch])
		if len(m.avail) == 0 {
			err = errors.New("không đọc được danh sách phiên bản của nodejs.org")
		}
	}
	m.availAt, m.availEr = time.Now(), err
	return m.avail, err
}

// parseIndex reads nodejs.org's index.json: the newest LTS release of each
// version the panel offers that has a Linux build for arch.
func parseIndex(b []byte, arch string) []string {
	var rows []struct {
		Version string   `json:"version"`
		Files   []string `json:"files"`
		LTS     any      `json:"lts"` // false, or the line's name
	}
	if json.Unmarshal(b, &rows) != nil {
		return nil
	}
	best := map[string]string{}
	for _, r := range rows {
		mm := reFull.FindStringSubmatch(r.Version)
		if name, ok := r.LTS.(string); mm == nil || !ok || name == "" || !ValidMajor(mm[1]) {
			continue
		}
		has := false
		for _, f := range r.Files {
			has = has || f == "linux-"+arch
		}
		full := strings.TrimPrefix(r.Version, "v")
		if cur, ok := best[mm[1]]; has && (!ok || Newer(full, cur)) {
			best[mm[1]] = full
		}
	}
	out := make([]string, 0, len(best))
	for _, v := range best {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return Newer(out[i], out[j]) })
	return out
}

func (m *Manager) open(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "vpanel")
	res, err := m.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tải %s: %w", url, err)
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("tải %s: HTTP %d", url, res.StatusCode)
	}
	return res.Body, nil
}

func (m *Manager) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	body, err := m.open(ctx, url)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return io.ReadAll(io.LimitReader(body, limit))
}

// Install puts the newest release of a major version in place, or updates
// the version to it. Older releases stay until Prune: running projects
// still use them.
func (m *Manager) Install(ctx context.Context, log Log, major string) error {
	if !ValidMajor(major) {
		return fmt.Errorf("phiên bản Node.js không hợp lệ: %q", major)
	}
	arch, ok := archNames[m.Arch]
	if !ok {
		return fmt.Errorf("không có Node.js cho kiến trúc %s", m.Arch)
	}
	list, err := m.Available(ctx)
	if err != nil {
		return err
	}
	full := ""
	for _, v := range list {
		if MajorOf(v) == major {
			full = v
		}
	}
	if full == "" {
		return fmt.Errorf("nodejs.org không có bản LTS nào của Node.js %s cho máy này", major)
	}
	if m.Full(major) == full {
		log.Printf("Node.js %s đã có sẵn", full)
		return nil
	}

	release := "v" + full
	name := fmt.Sprintf("node-%s-linux-%s.tar.gz", release, arch)
	sums, err := m.get(ctx, m.URL+"/"+release+"/SHASUMS256.txt", 1<<20)
	if err != nil {
		return err
	}
	want := sumOf(string(sums), name)
	if want == "" {
		return fmt.Errorf("không thấy mã SHA-256 của %s", name)
	}
	// The core runs with umask 077, and projects run Node.js as their own
	// users: the modes are set explicitly.
	for _, d := range []string{filepath.Dir(m.Dir), m.Dir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
		if err := os.Chmod(d, 0o755); err != nil {
			return err
		}
	}
	tmp, err := os.MkdirTemp(m.Dir, ".new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	url := m.URL + "/" + release + "/" + name
	log.Printf("Tải Node.js %s: %s", full, url)
	archive := filepath.Join(tmp, "node.tar.gz")
	got, err := m.download(ctx, url, archive)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("Node.js tải về sai mã SHA-256 (%s, cần %s): đã hủy", got, want)
	}
	log.Printf("Mã SHA-256 khớp: %s", want)
	log.Printf("Giải nén vào %s", path.Join(m.Dir, release))
	tree := filepath.Join(tmp, "tree")
	if err := unpack(archive, tree); err != nil {
		return fmt.Errorf("giải nén Node.js: %w", err)
	}
	if !exists(filepath.Join(tree, "bin", "node")) {
		return errors.New("không thấy bin/node trong file tải về")
	}
	dest := filepath.Join(m.Dir, release)
	if err := os.RemoveAll(dest); err != nil { // left over from an interrupted install
		return err
	}
	if err := os.Rename(tree, dest); err != nil {
		return err
	}
	// The link changes in one step: a project starting now finds either release.
	link := filepath.Join(tmp, "link")
	if err := os.Symlink(release, link); err != nil {
		return err
	}
	if err := os.Rename(link, filepath.Join(m.Dir, major)); err != nil {
		return err
	}
	log.Printf("Đã cài Node.js %s", full)
	return nil
}

// Prune removes the releases of a major version that are no longer used.
func (m *Manager) Prune(major string) error {
	keep := m.Full(major)
	if keep == "" {
		return nil
	}
	return m.removeReleases(major, "v"+keep)
}

func (m *Manager) removeReleases(major, except string) error {
	ents, err := os.ReadDir(m.Dir)
	if err != nil {
		return err
	}
	for _, e := range ents {
		if mm := reFull.FindStringSubmatch(e.Name()); mm != nil && mm[1] == major && e.Name() != except {
			if err := os.RemoveAll(filepath.Join(m.Dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// Uninstall removes a major version.
func (m *Manager) Uninstall(log Log, major string) error {
	if !ValidMajor(major) {
		return fmt.Errorf("phiên bản Node.js không hợp lệ: %q", major)
	}
	log.Printf("Xóa %s", path.Join(m.Dir, major))
	if err := os.Remove(filepath.Join(m.Dir, major)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return m.removeReleases(major, "")
}

// sumOf finds a file's hash in SHASUMS256.txt.
func sumOf(sums, name string) string {
	sc := bufio.NewScanner(strings.NewReader(sums))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) == 2 && f[1] == name && len(f[0]) == 64 {
			return strings.ToLower(f[0])
		}
	}
	return ""
}

// download saves url to name and returns its SHA-256.
func (m *Manager) download(ctx context.Context, url, name string) (string, error) {
	body, err := m.open(ctx, url)
	if err != nil {
		return "", err
	}
	defer body.Close()
	f, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, maxArchive+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", fmt.Errorf("tải Node.js: %w", err)
	}
	if n > maxArchive {
		return "", errors.New("file Node.js tải về lớn bất thường: đã hủy")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// unpack extracts a Node.js archive into dest without its top folder.
// Everything is written through an os.Root: no entry can leave dest. Man
// pages (share) are left out; the headers (include) are what packages with
// native code are built against.
func unpack(archive, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	zr, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		return err
	}
	if err := os.Mkdir(dest, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(dest, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	made := map[string]bool{".": true}
	var mkdir func(d string) error
	mkdir = func(d string) error {
		if made[d] {
			return nil
		}
		if err := mkdir(path.Dir(d)); err != nil {
			return err
		}
		if err := root.Mkdir(d, 0o755); err != nil && !os.IsExist(err) {
			return err
		}
		made[d] = true
		return root.Chmod(d, 0o755)
	}
	left := int64(maxUnpacked)
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		_, name, ok := strings.Cut(path.Clean(h.Name), "/")
		if !ok {
			continue
		}
		if top, _, _ := strings.Cut(name, "/"); top != "bin" && top != "lib" && top != "include" && name != "LICENSE" {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := mkdir(name); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := mkdir(path.Dir(name)); err != nil {
				return err
			}
			if left -= h.Size; left < 0 {
				return errors.New("nội dung lớn bất thường")
			}
			mode := os.FileMode(0o644)
			if h.Mode&0o100 != 0 {
				mode = 0o755
			}
			w, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
			if err != nil {
				return err
			}
			_, err = io.Copy(w, tr)
			if cerr := w.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
			if err := root.Chmod(name, mode); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := mkdir(path.Dir(name)); err != nil {
				return err
			}
			if err := root.Symlink(filepath.FromSlash(h.Linkname), name); err != nil {
				return err
			}
		}
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// ---- the version the server's shell uses ----

// LinkDir is where the shell finds the default version's programs.
const LinkDir = "/usr/local/bin"

// tools are the programs linked into LinkDir.
var tools = []string{"node", "npm", "npx", "corepack"}

// linkTarget is where LinkDir's entry for a tool of a major version points:
// through the version's link, so updates follow.
func (m *Manager) linkTarget(major, tool string) string {
	return filepath.Join(m.Dir, major, "bin", tool)
}

// Default is the major version the shell (the panel's Terminal, SSH) runs
// as node, npm and npx: "" when there is none, or when LinkDir's node is not
// the panel's (Foreign then says so).
func (m *Manager) Default() (major string, foreign bool) {
	p := filepath.Join(m.links(), "node")
	target, err := os.Readlink(p)
	if err != nil {
		_, statErr := os.Lstat(p)
		return "", statErr == nil // a real file: someone else's node
	}
	rel, err := filepath.Rel(m.Dir, target)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", true
	}
	if mj, _, _ := strings.Cut(filepath.ToSlash(rel), "/"); ValidMajor(mj) {
		return mj, false
	}
	return "", true
}

func (m *Manager) links() string {
	if m.LinkDir != "" {
		return m.LinkDir
	}
	return LinkDir
}

// SetDefault makes the shell run major's node, npm and npx ("" removes the
// panel's links). Programs in LinkDir that are not the panel's are never
// replaced.
func (m *Manager) SetDefault(major string) error {
	if major != "" && (!ValidMajor(major) || m.Full(major) == "") {
		return fmt.Errorf("chưa cài Node.js %s", major)
	}
	if _, foreign := m.Default(); foreign {
		return errors.New("máy đã có node cài theo cách khác trong " + m.links() + ": panel không thay nó")
	}
	if m.Dry {
		return nil
	}
	if err := os.MkdirAll(m.links(), 0o755); err != nil {
		return err
	}
	for _, t := range tools {
		p := filepath.Join(m.links(), t)
		if target, err := os.Readlink(p); err == nil {
			if rel, err := filepath.Rel(m.Dir, target); err != nil || strings.HasPrefix(rel, "..") {
				continue // someone else's link
			}
		} else if _, err := os.Lstat(p); err == nil {
			continue // a real program of someone else's
		}
		if major == "" || !exists(m.linkTarget(major, t)) {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return err
			}
			continue
		}
		tmp := p + ".vpanel-new"
		_ = os.Remove(tmp)
		if err := os.Symlink(m.linkTarget(major, t), tmp); err != nil {
			return err
		}
		if err := os.Rename(tmp, p); err != nil {
			return err
		}
	}
	return nil
}
