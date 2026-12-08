// Package sysupdate lists and installs operating system updates (apt), and
// reads what a reboot would change.
//
// Upgrading runs outside the panel's processes, as `vpanel apt-upgrade` in
// a transient systemd unit: a library update may restart the panel itself,
// and dpkg must never be killed halfway because of that.
package sysupdate

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"vpanel/internal/rpc"
)

const (
	// Dir holds the upgrade's log and result (root only).
	Dir = "/var/lib/vpanel/apt"
	// ListsDir is apt's package lists; its newest file says when they were
	// last downloaded.
	ListsDir = "/var/lib/apt/lists"
)

func LogPath() string    { return filepath.Join(Dir, "upgrade.log") }
func ResultPath() string { return filepath.Join(Dir, "last.json") }

// ---- reading apt's plan ----

// "Inst name [current] (candidate origin1, origin2 [arch])" and
// "Remv name [current]", as `apt-get -s` prints them in the C locale.
var (
	reInst = regexp.MustCompile(`^Inst (\S+) (?:\[([^\]]+)\] )?\((\S+) ([^\[]*?)(?: \[[^\]]+\])?\)`)
	reRemv = regexp.MustCompile(`^Remv (\S+)`)
)

// ParseSimulation reads `apt-get -s dist-upgrade`.
func ParseSimulation(out string) (pkgs []rpc.PackageUpdate, removals []string) {
	pkgs, removals = []rpc.PackageUpdate{}, []string{}
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		l := sc.Text()
		if m := reInst.FindStringSubmatch(l); m != nil {
			origins := strings.Split(m[4], ",")
			p := rpc.PackageUpdate{Name: m[1], Current: m[2], Candidate: m[3]}
			var short []string
			for _, o := range origins {
				o = strings.TrimSpace(o)
				if o == "" {
					continue
				}
				// "Ubuntu:24.04/noble-security" → "noble-security"
				if i := strings.LastIndex(o, "/"); i >= 0 {
					o = o[i+1:]
				}
				if strings.HasSuffix(o, "-security") {
					p.Security = true
				}
				short = append(short, o)
			}
			p.Origin = strings.Join(short, ", ")
			pkgs = append(pkgs, p)
			continue
		}
		if m := reRemv.FindStringSubmatch(l); m != nil {
			removals = append(removals, m[1])
		}
	}
	sort.Slice(pkgs, func(i, j int) bool {
		if pkgs[i].Security != pkgs[j].Security {
			return pkgs[i].Security
		}
		return pkgs[i].Name < pkgs[j].Name
	})
	return pkgs, removals
}

// ListsAt is when the package lists were last downloaded.
func ListsAt() time.Time {
	var t time.Time
	entries, err := os.ReadDir(ListsDir)
	if err != nil {
		return t
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), "_InRelease") && !strings.HasSuffix(e.Name(), "_Release") {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().After(t) {
			t = info.ModTime()
		}
	}
	return t
}

// RebootRequired reads the files Ubuntu's packages leave when a reboot is
// needed.
func RebootRequired() (bool, []string) {
	if _, err := os.Stat("/var/run/reboot-required"); err != nil {
		return false, []string{}
	}
	pkgs := []string{}
	if b, err := os.ReadFile("/var/run/reboot-required.pkgs"); err == nil {
		seen := map[string]bool{}
		for _, l := range strings.Fields(string(b)) {
			if !seen[l] {
				seen[l] = true
				pkgs = append(pkgs, l)
			}
		}
	}
	return true, pkgs
}

// KernelRunning is the running kernel's release.
func KernelRunning() string {
	b, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return strings.TrimSpace(string(b))
}

var reKernel = regexp.MustCompile(`^vmlinuz-([0-9]+)\.([0-9]+)\.([0-9]+)-([0-9]+)(-[a-z0-9-]+)?$`)

// KernelLatest is the newest kernel installed in /boot.
func KernelLatest() string {
	entries, err := os.ReadDir("/boot")
	if err != nil {
		return ""
	}
	best, bestKey := "", [4]int{}
	for _, e := range entries {
		m := reKernel.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		var k [4]int
		for i := 0; i < 4; i++ {
			k[i], _ = strconv.Atoi(m[i+1])
		}
		if best == "" || less(bestKey, k) {
			best, bestKey = strings.TrimPrefix(e.Name(), "vmlinuz-"), k
		}
	}
	return best
}

func less(a, b [4]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// OSName is PRETTY_NAME from os-release.
func OSName() string {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return ""
}

// AutoSecurity reports whether unattended-upgrades runs (the default on
// Ubuntu, and what the panel's setup turns on).
func AutoSecurity() bool {
	b, err := os.ReadFile("/etc/apt/apt.conf.d/20auto-upgrades")
	if err != nil {
		return false
	}
	return strings.Contains(string(b), `Unattended-Upgrade "1"`)
}

// ---- running an upgrade ----

// Result is what the last upgrade left for the panel.
type Result struct {
	Mode     string `json:"mode"`
	Started  int64  `json:"started"`
	Finished int64  `json:"finished"`
	OK       bool   `json:"ok"`
	Error    string `json:"error,omitempty"`
	Upgraded int    `json:"upgraded"`
}

func WriteResult(r Result) error {
	if err := os.MkdirAll(Dir, 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(r)
	if err := os.WriteFile(ResultPath()+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(ResultPath()+".tmp", ResultPath())
}

func ReadResult() (Result, bool) {
	var r Result
	b, err := os.ReadFile(ResultPath())
	if err != nil || json.Unmarshal(b, &r) != nil {
		return Result{}, false
	}
	return r, true
}

// aptEnv: no questions, no service restarts by needrestart (a reboot or the
// panel's own restart handles that), keep existing configuration files.
var aptEnv = []string{
	"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C", "LANG=C",
	"DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_MODE=l", "APT_LISTCHANGES_FRONTEND=none", "UCF_FORCE_CONFFOLD=1",
}

var aptOpts = []string{"-y", "-q", "-o", "DPkg::Lock::Timeout=600",
	"-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold"}

func apt(ctx context.Context, w io.Writer, args ...string) error {
	fmt.Fprintf(w, "$ apt-get %s\n", strings.Join(args, " "))
	cmd := exec.CommandContext(ctx, "/usr/bin/apt-get", args...)
	cmd.Env, cmd.Dir, cmd.Stdout, cmd.Stderr = aptEnv, "/", w, w
	return cmd.Run()
}

func simulate(ctx context.Context) ([]rpc.PackageUpdate, []string, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/apt-get", "-s", "-q", "dist-upgrade")
	cmd.Env, cmd.Dir = aptEnv, "/"
	out, err := cmd.Output()
	if err != nil {
		return nil, nil, err
	}
	p, r := ParseSimulation(string(out))
	return p, r, nil
}

// Upgrade is `vpanel apt-upgrade`: refresh the lists, then install either
// the security updates or everything, logging to LogPath.
func Upgrade(ctx context.Context, securityOnly bool) error {
	if err := os.MkdirAll(Dir, 0o700); err != nil {
		return err
	}
	lf, err := os.OpenFile(LogPath(), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer lf.Close()
	res := Result{Mode: "all", Started: time.Now().Unix()}
	if securityOnly {
		res.Mode = "security"
	}
	_ = WriteResult(res)
	err = upgrade(ctx, lf, securityOnly, &res)
	res.Finished = time.Now().Unix()
	if err != nil {
		res.Error = err.Error()
		fmt.Fprintf(lf, "\nTHẤT BẠI: %v\n", err)
	} else {
		res.OK = true
		fmt.Fprintf(lf, "\nXong: đã cập nhật %d gói.\n", res.Upgraded)
	}
	_ = WriteResult(res)
	return err
}

func upgrade(ctx context.Context, w io.Writer, securityOnly bool, res *Result) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	if err := apt(ctx, w, "update", "-q"); err != nil {
		return fmt.Errorf("không tải được danh sách gói: %w", err)
	}
	pkgs, _, err := simulate(ctx)
	if err != nil {
		return fmt.Errorf("apt-get không tính được bản cập nhật: %w", err)
	}
	if securityOnly {
		var names []string
		for _, p := range pkgs {
			if p.Security && p.Current != "" {
				names = append(names, p.Name)
			}
		}
		if len(names) == 0 {
			fmt.Fprintln(w, "Không có bản vá bảo mật nào cần cài.")
			return nil
		}
		res.Upgraded = len(names)
		return apt(ctx, w, append(append(append([]string{}, aptOpts...), "install", "--only-upgrade"), names...)...)
	}
	if len(pkgs) == 0 {
		fmt.Fprintln(w, "Hệ thống đã cập nhật đầy đủ.")
		return nil
	}
	res.Upgraded = len(pkgs)
	if err := apt(ctx, w, append(append([]string{}, aptOpts...), "dist-upgrade")...); err != nil {
		return err
	}
	// Old kernels and libraries nothing uses any more (keeps /boot from
	// filling up).
	return apt(ctx, w, append(append([]string{}, aptOpts...), "autoremove")...)
}

// Simulate is the plan for the panel (no network: it uses the lists as they
// are).
func Simulate(ctx context.Context) ([]rpc.PackageUpdate, []string, error) {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return simulate(cctx)
}
