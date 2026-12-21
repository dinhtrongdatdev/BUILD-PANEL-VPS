// Package pkgs installs system packages with apt, and adds third-party
// repositories only after checking their signing key's fingerprint.
package pkgs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"vpanel/internal/execx"
)

// Log receives progress lines.
type Log interface {
	Printf(format string, a ...any)
	Write(p []byte) (int, error)
}

var regexpHost = regexp.MustCompile(`^[a-z0-9.-]{1,253}$`)

type Manager struct {
	run *execx.Runner
	hc  *http.Client
}

func New(run *execx.Runner) *Manager {
	return &Manager{run: run, hc: &http.Client{Timeout: 2 * time.Minute}}
}

// Installed reports whether a package is installed.
func (m *Manager) Installed(ctx context.Context, pkg string) (version string, ok bool) {
	res, err := m.run.Run(ctx, "dpkg-query", "-W", "-f=${Status}\t${Version}", pkg)
	if err != nil {
		return "", false
	}
	status, ver, _ := strings.Cut(res.Stdout, "\t")
	if !strings.HasSuffix(status, " installed") {
		return "", false
	}
	return ver, true
}

// Update refreshes the package lists.
func (m *Manager) Update(ctx context.Context, log Log) error {
	log.Printf("$ apt-get update")
	return m.run.RunStream(ctx, execx.Stream{Stdout: log, Stderr: log}, "apt-get", "update", "-q")
}

// Install installs packages without questions, keeping existing config
// files.
func (m *Manager) Install(ctx context.Context, log Log, pkgs ...string) error {
	log.Printf("$ apt-get install %s", strings.Join(pkgs, " "))
	args := append([]string{"install", "-y", "-q", "--no-install-recommends",
		"-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold"}, pkgs...)
	return m.run.RunStream(ctx, execx.Stream{Stdout: log, Stderr: log}, "apt-get", args...)
}

// Candidate reports whether apt knows a package (after Update).
func (m *Manager) Candidate(ctx context.Context, pkg string) bool {
	res, err := m.run.Run(ctx, "apt-cache", "policy", pkg)
	return err == nil && strings.Contains(res.Stdout, "Candidate:") && !strings.Contains(res.Stdout, "Candidate: (none)")
}

// Repo is a third-party apt repository.
type Repo struct {
	Name        string   // file names: /etc/apt/keyrings/<Name>.gpg, sources.list.d/<Name>.sources
	KeyURLs     []string // tried in order
	Fingerprint string   // expected primary key fingerprint, 40 hex chars
	URI         string
	Suite       string
	Components  string
}

func normFP(s string) string { return strings.ToUpper(strings.ReplaceAll(s, " ", "")) }

// fingerprints lists the primary key fingerprints in a key file.
func (m *Manager) fingerprints(ctx context.Context, home, file string) ([]string, error) {
	res, err := m.run.Run(ctx, "gpg", "--homedir", home, "--batch", "--show-keys", "--with-colons", "--with-fingerprint", file)
	if err != nil {
		return nil, err
	}
	var fps []string
	inPub := false
	for _, line := range strings.Split(res.Stdout, "\n") {
		f := strings.Split(line, ":")
		switch {
		case len(f) > 0 && f[0] == "pub":
			inPub = true
		case len(f) > 9 && f[0] == "fpr" && inPub:
			fps = append(fps, normFP(f[9]))
			inPub = false
		case len(f) > 0 && f[0] == "sub":
			inPub = false
		}
	}
	return fps, nil
}

func (m *Manager) fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "vpanel")
	res, err := m.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, 1<<20))
}

// keyPath is where AddRepo keeps a repository's key.
func keyPath(name string) string { return filepath.Join("/etc/apt/keyrings", name+".gpg") }

// RenewKey makes a repository AddRepo added before trust r's key and nothing
// else, for one whose owner changed its key: the old one may have been
// stolen. It reports whether it had to. When the new key cannot be fetched
// the old one is removed all the same: apt then takes nothing from the
// repository until this succeeds.
func (m *Manager) RenewKey(ctx context.Context, log Log, r Repo) (bool, error) {
	if _, err := os.Stat(filepath.Join("/etc/apt/sources.list.d", r.Name+".sources")); err != nil {
		return false, nil // never added
	}
	file := keyPath(r.Name)
	if _, err := os.Stat(file); err == nil && m.run.Has("gpg") {
		home, err := os.MkdirTemp("", "vpanel-key-")
		if err != nil {
			return false, err
		}
		defer os.RemoveAll(home)
		fps, err := m.fingerprints(ctx, home, file)
		if err == nil && len(fps) == 1 && fps[0] == normFP(r.Fingerprint) {
			return false, nil
		}
		if err := os.Remove(file); err != nil {
			return false, err
		}
	}
	return true, m.AddRepo(ctx, log, r)
}

// AddRepo installs the repository's key (after checking its fingerprint)
// and its sources file. The key is bound to this repository only
// (Signed-By), never trusted for others.
func (m *Manager) AddRepo(ctx context.Context, log Log, r Repo) error {
	if !m.run.Has("gpg") {
		if err := m.Update(ctx, log); err != nil {
			return err
		}
		if err := m.Install(ctx, log, "gpg"); err != nil {
			return err
		}
	}
	keyDir := "/etc/apt/keyrings"
	if err := os.MkdirAll(keyDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "vpanel-key-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	// A throwaway keyring: nothing is imported into root's own.
	home := filepath.Join(tmp, "gnupg")
	if err := os.Mkdir(home, 0o700); err != nil {
		return err
	}
	want := normFP(r.Fingerprint)
	var key []byte
	var lastErr error
	for _, u := range r.KeyURLs {
		log.Printf("Tải khóa ký từ %s", u)
		data, err := m.fetch(ctx, u)
		if err != nil {
			lastErr = fmt.Errorf("%s: %w", u, err)
			continue
		}
		file := filepath.Join(tmp, "key")
		if err := os.WriteFile(file, data, 0o600); err != nil {
			return err
		}
		fps, err := m.fingerprints(ctx, home, file)
		if err != nil {
			lastErr = err
			continue
		}
		match := false
		for _, fp := range fps {
			if fp == want {
				match = true
			}
		}
		if !match {
			lastErr = fmt.Errorf("khóa tải từ %s có vân tay %v, không khớp vân tay mong đợi %s: từ chối cài", u, fps, want)
			log.Printf("%v", lastErr)
			continue
		}
		key = data
		log.Printf("Vân tay khóa khớp: %s", want)
		break
	}
	if key == nil {
		if lastErr == nil {
			lastErr = errors.New("không tải được khóa ký")
		}
		return lastErr
	}
	// apt wants a binary keyring for a .gpg file.
	keyPath := keyPath(r.Name)
	if bytes.HasPrefix(bytes.TrimSpace(key), []byte("-----BEGIN")) {
		armored := filepath.Join(tmp, "key.asc")
		if err := os.WriteFile(armored, key, 0o600); err != nil {
			return err
		}
		if _, err := m.run.Run(ctx, "gpg", "--homedir", home, "--batch", "--yes", "--dearmor", "-o", keyPath+".tmp", armored); err != nil {
			return err
		}
	} else if err := os.WriteFile(keyPath+".tmp", key, 0o644); err != nil {
		return err
	}
	if err := os.Chmod(keyPath+".tmp", 0o644); err != nil {
		return err
	}
	if err := os.Rename(keyPath+".tmp", keyPath); err != nil {
		return err
	}
	sources := fmt.Sprintf("# Added by VPanel.\nTypes: deb\nURIs: %s\nSuites: %s\nComponents: %s\nSigned-By: %s\n",
		r.URI, r.Suite, r.Components, keyPath)
	src := filepath.Join("/etc/apt/sources.list.d", r.Name+".sources")
	if err := os.WriteFile(src, []byte(sources), 0o644); err != nil {
		return err
	}
	log.Printf("Đã thêm kho %s (%s %s)", r.URI, r.Suite, r.Components)
	return nil
}

// Available reports whether a repository publishes packages for suite
// (its dists/<suite>/Release exists, following mirror redirects).
//
// A redirect counts as "there": mirror.mariadb.org answers 404 for a release
// it does not have and redirects to a regional mirror for one it has.
// Following that redirect only adds a slow foreign server to the check.
func (m *Manager) Available(ctx context.Context, uri, suite string) bool {
	ok, _ := m.probe(ctx, uri, suite)
	return ok
}

// probe is Available that also says whether the answer was definite (an
// HTTP status, as opposed to a network error).
func (m *Manager) probe(ctx context.Context, uri, suite string) (ok, definite bool) {
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodHead, strings.TrimSuffix(uri, "/")+"/dists/"+suite+"/Release", nil)
	if err != nil {
		return false, true
	}
	req.Header.Set("User-Agent", "vpanel")
	c := *m.hc
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := c.Do(req)
	if err != nil {
		return false, false
	}
	res.Body.Close()
	return res.StatusCode == http.StatusOK || (res.StatusCode >= 300 && res.StatusCode < 400), true
}

// AvailableMany probes several repositories at once. known is false when a
// probe failed on the network rather than with an answer.
func (m *Manager) AvailableMany(ctx context.Context, uris []string, suite string) (ok []bool, known bool) {
	ok = make([]bool, len(uris))
	def := make([]bool, len(uris))
	var wg sync.WaitGroup
	for i, u := range uris {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok[i], def[i] = m.probe(ctx, u, suite)
		}()
	}
	wg.Wait()
	known = true
	for _, d := range def {
		known = known && d
	}
	return ok, known
}

// AutoUpdate lets unattended-upgrades install updates from a third-party
// repository too (by default it only takes Ubuntu's security updates). The
// repository URI pins a release series, so this brings patch releases
// within the series, never a jump to a new major version.
func AutoUpdate(name, host string) error {
	if !regexpHost.MatchString(host) {
		return fmt.Errorf("pkgs: invalid host %q", host)
	}
	conf := fmt.Sprintf("// Added by VPanel: install updates from %s automatically.\nUnattended-Upgrade::Origins-Pattern { \"site=%s\"; };\n", host, host)
	return os.WriteFile(filepath.Join("/etc/apt/apt.conf.d", "52vpanel-"+name), []byte(conf), 0o644)
}

// Codename returns the Ubuntu codename (noble, resolute...).
func Codename() string {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "VERSION_CODENAME="); ok {
			return strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return ""
}

// Remove uninstalls packages, keeping their configuration files.
func (m *Manager) Remove(ctx context.Context, log Log, pkgs ...string) error {
	var present []string
	for _, p := range pkgs {
		if _, ok := m.Installed(ctx, p); ok {
			present = append(present, p)
		}
	}
	if len(present) == 0 {
		return nil
	}
	log.Printf("$ apt-get remove %s", strings.Join(present, " "))
	return m.run.RunStream(ctx, execx.Stream{Stdout: log, Stderr: log}, "apt-get", append([]string{"remove", "-y", "-q"}, present...)...)
}
