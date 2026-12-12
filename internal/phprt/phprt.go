// Package phprt provides PHP for the panel's PHP websites: several versions
// side by side (7.4 up to the newest), from the packages Ondřej Surý builds
// (Debian's PHP maintainer) at packages.sury.org, whose signing key is
// checked by fingerprint, or from Ubuntu's own archive where that repository
// has nothing for this release.
//
// The distribution's phpX.Y-fpm service is not used: every website runs its
// own php-fpm master under systemd, as its own account, in a sandbox and a
// memory cgroup (see site.go).
package phprt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpanel/internal/execx"
	"vpanel/internal/pkgs"
)

// Log receives progress lines.
type Log = pkgs.Log

const (
	// RepoURI is Ondřej Surý's PHP repository (it replaced the frozen
	// ppa:ondrej/php for Ubuntu too).
	RepoURI  = "https://packages.sury.org/php/"
	RepoHost = "packages.sury.org"
	// Fingerprint of "DEB.SURY.ORG Automatic Signing Key <deb@sury.org>".
	Fingerprint = "15058500A0235D97F5D10063B188E2B695BD4743"
	repoName    = "php-sury"
	// EtcDir holds /etc/php/X.Y.
	EtcDir = "/etc/php"
)

var keyURLs = []string{
	"https://packages.sury.org/php/apt.gpg",
	"https://keyserver.ubuntu.com/pks/lookup?op=get&search=0x" + Fingerprint,
}

// reMinor: the versions offered, 7.4 and every 8.x / 9.x.
var reMinor = regexp.MustCompile(`^(7\.4|[89]\.[0-9])$`)

// ValidMinor reports whether s is a PHP version the panel offers ("8.3").
func ValidMinor(s string) bool { return reMinor.MatchString(s) }

// Minors lists every version name ValidMinor accepts (for the program
// allowlist: php-fpm7.4, php-fpm8.0 …).
func Minors() []string {
	out := []string{"7.4"}
	for maj := 8; maj <= 9; maj++ {
		for min := 0; min <= 9; min++ {
			out = append(out, fmt.Sprintf("%d.%d", maj, min))
		}
	}
	return out
}

// Programs are the binaries the core may start for PHP.
func Programs() []string {
	out := []string{"phpenmod", "phpdismod", "groupdel"}
	for _, m := range Minors() {
		out = append(out, "php-fpm"+m, "php"+m)
	}
	return out
}

// EOL reports versions that no longer get security fixes from PHP itself.
func EOL(minor string) bool {
	switch minor {
	case "7.4", "8.0", "8.1":
		return true
	}
	return false
}

// Fallback is offered before the repository has been added.
var Fallback = []string{"8.5", "8.4", "8.3", "8.2", "8.1", "8.0", "7.4"}

// Newer compares two minors ("8.10" > "8.9").
func Newer(a, b string) bool {
	pa, pb := splitVer(a), splitVer(b)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return len(pa) > len(pb)
}

func splitVer(s string) []int {
	var out []int
	for _, p := range strings.Split(s, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			break
		}
		out = append(out, n)
	}
	return out
}

// SortNewest sorts minors newest first.
func SortNewest(v []string) {
	sort.Slice(v, func(i, j int) bool { return Newer(v[i], v[j]) })
}

// Upstream turns a package version ("8.3.14-1+ubuntu24.04.1+deb.sury.org+1",
// "1:7.4.33-…") into the PHP release ("8.3.14").
func Upstream(pkgVer string) string {
	if _, rest, ok := strings.Cut(pkgVer, ":"); ok {
		pkgVer = rest
	}
	v, _, _ := strings.Cut(pkgVer, "-")
	v, _, _ = strings.Cut(v, "+")
	v, _, _ = strings.Cut(v, "~")
	return v
}

var reFPMPkg = regexp.MustCompile(`^php([0-9]+\.[0-9]+)-fpm$`)

// ParsePkgNames picks the versions out of `apt-cache pkgnames php` output.
func ParsePkgNames(out string) []string {
	seen := map[string]bool{}
	var v []string
	for _, l := range strings.Split(out, "\n") {
		m := reFPMPkg.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil || !ValidMinor(m[1]) || seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		v = append(v, m[1])
	}
	SortNewest(v)
	return v
}

// ParsePolicy reads the Installed and Candidate lines of `apt-cache policy`
// for one package.
func ParsePolicy(out string) (installed, candidate string) {
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if v, ok := strings.CutPrefix(l, "Installed:"); ok {
			installed = strings.TrimSpace(v)
		}
		if v, ok := strings.CutPrefix(l, "Candidate:"); ok {
			candidate = strings.TrimSpace(v)
		}
	}
	if installed == "(none)" {
		installed = ""
	}
	if candidate == "(none)" {
		candidate = ""
	}
	return installed, candidate
}

// Version is an installed PHP.
type Version struct {
	Minor   string
	Full    string // "8.3.14"
	Upgrade string // newer release apt can install, or ""
}

type Manager struct {
	run *execx.Runner
	pk  *pkgs.Manager
	// Dry: development mode, nothing is installed and nothing is found.
	Dry bool

	// Installed asks apt about each version: pages that poll get a copy
	// at most this old.
	mu       sync.Mutex
	cache    []Version
	cachedAt time.Time
}

const installedTTL = 20 * time.Second

// forget drops the cached list after a change.
func (m *Manager) forget() {
	m.mu.Lock()
	m.cache, m.cachedAt = nil, time.Time{}
	m.mu.Unlock()
}

func New(run *execx.Runner, dry bool) *Manager {
	return &Manager{run: run, pk: pkgs.New(run), Dry: dry}
}

// FPM is the php-fpm binary of a version.
func FPM(minor string) string { return "/usr/sbin/php-fpm" + minor }

// ServiceUnit is the distribution's own service, kept stopped.
func ServiceUnit(minor string) string { return "php" + minor + "-fpm.service" }

// IsInstalled reports whether a version's php-fpm is there.
func (m *Manager) IsInstalled(minor string) bool {
	if m.Dry || !ValidMinor(minor) {
		return false
	}
	_, err := os.Stat(FPM(minor))
	return err == nil
}

// Installed lists the installed versions, newest first.
func (m *Manager) Installed(ctx context.Context) []Version {
	if m.Dry {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cache != nil && time.Since(m.cachedAt) < installedTTL {
		return append([]Version(nil), m.cache...)
	}
	paths, _ := filepath.Glob("/usr/sbin/php-fpm*")
	var out []Version
	for _, p := range paths {
		minor := strings.TrimPrefix(filepath.Base(p), "php-fpm")
		if !ValidMinor(minor) {
			continue
		}
		v := Version{Minor: minor, Full: minor}
		if res, err := m.run.Run(ctx, "apt-cache", "policy", "php"+minor+"-fpm"); err == nil {
			inst, cand := ParsePolicy(res.Stdout)
			if inst != "" {
				v.Full = Upstream(inst)
			}
			if cand != "" && inst != "" && cand != inst {
				v.Upgrade = Upstream(cand)
			}
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return Newer(out[i].Minor, out[j].Minor) })
	if out == nil {
		out = []Version{}
	}
	m.cache, m.cachedAt = out, time.Now()
	return append([]Version(nil), out...)
}

func repoFile() string { return filepath.Join("/etc/apt/sources.list.d", repoName+".sources") }

// RepoAdded reports whether the sury repository is configured.
func (m *Manager) RepoAdded() bool {
	_, err := os.Stat(repoFile())
	return err == nil
}

// Available lists the versions apt can install now, newest first; before
// the repository is added, the usual list (what Install will find there).
func (m *Manager) Available(ctx context.Context) []string {
	if m.Dry {
		return append([]string(nil), Fallback...)
	}
	var have []string
	if res, err := m.run.Run(ctx, "apt-cache", "pkgnames", "php"); err == nil {
		have = ParsePkgNames(res.Stdout)
	}
	if m.RepoAdded() && len(have) > 0 {
		return have
	}
	seen := map[string]bool{}
	out := []string{}
	for _, v := range append(have, Fallback...) {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	SortNewest(out)
	return out
}

// ensureRepo adds the sury repository when it publishes for this Ubuntu.
// It returns false (and no error) when it does not: only Ubuntu's own PHP
// can be installed then.
func (m *Manager) ensureRepo(ctx context.Context, log Log) (bool, error) {
	if m.RepoAdded() {
		return true, nil
	}
	code := pkgs.Codename()
	if code == "" || !m.pk.Available(ctx, RepoURI, code) {
		log.Printf("Kho %s chưa có bản cho Ubuntu %q: chỉ dùng được PHP của kho Ubuntu", RepoHost, code)
		return false, nil
	}
	if err := m.pk.AddRepo(ctx, log, pkgs.Repo{
		Name: repoName, KeyURLs: keyURLs, Fingerprint: Fingerprint,
		URI: RepoURI, Suite: code, Components: "main",
	}); err != nil {
		return false, err
	}
	if err := pkgs.AutoUpdate("php", RepoHost); err != nil {
		log.Printf("Không bật được tự cập nhật bản vá: %v", err)
	}
	return true, nil
}

// ReloadHook reloads every website's php-fpm after each dpkg run, so a
// patch release (installed by hand or by unattended-upgrades) is picked up:
// php-fpm re-executes its binary on USR2 without dropping requests.
const ReloadHook = "/etc/apt/apt.conf.d/80vpanel-php"

const reloadHookText = "// Added by VPanel: websites' php-fpm pick up PHP updates.\n" +
	"DPkg::Post-Invoke { \"/usr/bin/systemctl reload --no-block 'vpanel-php-*.service' >/dev/null 2>&1 || true\"; };\n"

// Install installs a version with the base extensions and stops the
// distribution's shared service (websites run their own).
func (m *Manager) Install(ctx context.Context, log Log, minor string) error {
	defer m.forget()
	if !ValidMinor(minor) {
		return errors.New("phiên bản PHP không hợp lệ")
	}
	sury, err := m.ensureRepo(ctx, log)
	if err != nil {
		return err
	}
	if err := m.pk.Update(ctx, log); err != nil {
		return err
	}
	if !m.pk.Candidate(ctx, "php"+minor+"-fpm") {
		if !sury {
			return fmt.Errorf("kho Ubuntu không có PHP %s, và kho %s chưa hỗ trợ bản Ubuntu này", minor, RepoHost)
		}
		return fmt.Errorf("không tìm thấy gói php%s-fpm", minor)
	}
	var want []string
	for _, p := range BasePackages(minor) {
		if m.pk.Candidate(ctx, p) {
			want = append(want, p)
		} else {
			log.Printf("Bỏ qua %s: không có trong kho", p)
		}
	}
	if err := m.pk.Install(ctx, log, want...); err != nil {
		return err
	}
	if v, ok := m.pk.Installed(ctx, "php"+minor+"-fpm"); ok {
		log.Printf("Đã cài PHP %s", Upstream(v))
	}
	m.stopShared(ctx, log, minor)
	if err := writeAtomic(LogrotateConf, logrotateText, 0o644); err != nil {
		return err
	}
	return writeAtomic(ReloadHook, reloadHookText, 0o644)
}

// LogrotateConf rotates the websites' PHP logs.
const LogrotateConf = "/etc/logrotate.d/vpanel-php"

const logrotateText = "# Added by VPanel: PHP logs of the websites.\n" +
	"/var/log/vpanel-php/*/*.log {\n\tweekly\n\trotate 4\n\tmaxsize 50M\n\tcompress\n\tdelaycompress\n" +
	"\tmissingok\n\tnotifempty\n\tcopytruncate\n}\n"

// stopShared: the package starts phpX.Y-fpm with a default pool for
// www-data. Nothing uses it.
func (m *Manager) stopShared(ctx context.Context, log Log, minor string) {
	if _, err := m.run.Run(ctx, "systemctl", "disable", "--now", ServiceUnit(minor)); err == nil {
		log.Printf("Tắt dịch vụ chung %s: mỗi website chạy php-fpm riêng", ServiceUnit(minor))
	}
}

// Packages lists the installed packages of a version.
func (m *Manager) Packages(ctx context.Context, minor string) []string {
	// Exit 1 when one pattern matches nothing; the output is still good.
	res, _ := m.run.Run(ctx, "dpkg-query", "-W", "-f=${Package}\t${Status}\n", "php"+minor+"-*")
	var out []string
	for _, l := range strings.Split(res.Stdout, "\n") {
		name, st, ok := strings.Cut(l, "\t")
		if ok && strings.HasSuffix(st, " installed") && strings.HasPrefix(name, "php"+minor+"-") {
			out = append(out, name)
		}
	}
	return out
}

// Upgrade installs the newest release of a version's packages.
func (m *Manager) Upgrade(ctx context.Context, log Log, minor string) error {
	defer m.forget()
	if !m.IsInstalled(minor) {
		return errors.New("PHP " + minor + " chưa được cài")
	}
	if err := m.pk.Update(ctx, log); err != nil {
		return err
	}
	p := m.Packages(ctx, minor)
	if len(p) == 0 {
		return errors.New("không tìm thấy gói của PHP " + minor)
	}
	log.Printf("$ apt-get install --only-upgrade %s", strings.Join(p, " "))
	args := append([]string{"install", "-y", "-q", "--only-upgrade",
		"-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold"}, p...)
	if err := m.run.RunStream(ctx, execx.Stream{Stdout: log, Stderr: log}, "apt-get", args...); err != nil {
		return err
	}
	m.stopShared(ctx, log, minor)
	return nil
}

// Uninstall removes a version's packages and the panel's files for it.
// The caller makes sure no website uses it.
func (m *Manager) Uninstall(ctx context.Context, log Log, minor string) error {
	if !ValidMinor(minor) {
		return errors.New("phiên bản PHP không hợp lệ")
	}
	defer m.forget()
	_, _ = m.run.Run(ctx, "systemctl", "disable", "--now", ServiceUnit(minor))
	p := m.Packages(ctx, minor)
	if err := m.pk.Remove(ctx, log, p...); err != nil {
		return err
	}
	for _, f := range []string{IniPath(minor), CustomPath(minor)} {
		_ = os.Remove(f)
	}
	m.forget()
	if len(m.Installed(ctx)) == 0 {
		_ = os.Remove(ReloadHook)
		_ = os.Remove(LogrotateConf)
	}
	return nil
}
