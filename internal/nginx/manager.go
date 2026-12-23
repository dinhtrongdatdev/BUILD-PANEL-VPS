package nginx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"vpanel/internal/execx"
	"vpanel/internal/pkgs"
	"vpanel/internal/tuner"
)

// Unit is nginx's service.
const Unit = "nginx"

// Manager installs nginx and applies configuration with a rollback: files
// are written, `nginx -t` checks the whole configuration, nginx reloads;
// anything failing puts every file back as it was.
type Manager struct {
	run *execx.Runner
	pk  *pkgs.Manager
	// Dry: development mode, nothing is installed or reloaded.
	Dry bool
}

func NewManager(run *execx.Runner, dry bool) *Manager {
	return &Manager{run: run, pk: pkgs.New(run), Dry: dry}
}

// Installed returns the installed package version.
func (m *Manager) Installed(ctx context.Context) (string, bool) {
	if m.Dry {
		return "", false
	}
	return m.pk.Installed(ctx, "nginx")
}

// Version asks nginx itself.
func (m *Manager) Version(ctx context.Context) Version {
	res, err := m.run.Run(ctx, "nginx", "-v")
	if err == nil {
		if v, ok := ParseVersion(res.Stdout + res.Stderr); ok {
			return v
		}
	}
	var ee *execx.ExitError
	if errors.As(err, &ee) {
		if v, ok := ParseVersion(ee.Stderr); ok {
			return v
		}
	}
	return Version{1, 24, 0}
}

// HostOptions are the rendering options for this host.
func (m *Manager) HostOptions(ctx context.Context) Options {
	return Options{Version: m.Version(ctx), IPv6: hasIPv6()}
}

// hasIPv6: nginx refuses to start when told to listen on [::] where the
// kernel has IPv6 switched off.
func hasIPv6() bool {
	b, err := os.ReadFile("/proc/net/if_inet6")
	return err == nil && len(strings.TrimSpace(string(b))) > 0
}

// Install installs nginx from Ubuntu's archive (security updates come with
// the system's own) and puts the panel's configuration in place.
func (m *Manager) Install(ctx context.Context, log pkgs.Log, t tuner.Nginx) error {
	if err := m.pk.Update(ctx, log); err != nil {
		return err
	}
	if err := m.pk.Install(ctx, log, "nginx"); err != nil {
		return err
	}
	if v, ok := m.Installed(ctx); ok {
		log.Printf("Đã cài nginx %s", v)
	}
	// Brotli compresses text better than gzip; optional (universe).
	if m.pk.Candidate(ctx, brotliModule) {
		if err := m.pk.Install(ctx, log, brotliModule); err != nil {
			log.Printf("Không cài được module brotli (%v): chỉ nén gzip", err)
		}
	}
	for _, d := range []string{SitesDir, ACMERoot, CertDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
		_ = os.Chmod(d, 0o755)
	}
	// The challenge directory is read by nginx's workers (www-data).
	if err := os.MkdirAll(filepath.Join(ACMERoot, ".well-known", "acme-challenge"), 0o755); err != nil {
		return err
	}
	for _, d := range []string{filepath.Join(ACMERoot, ".well-known"), filepath.Join(ACMERoot, ".well-known", "acme-challenge")} {
		_ = os.Chmod(d, 0o755)
	}
	// Keep the distribution's file once, for reference.
	if _, err := os.Stat(MainConf + ".orig"); os.IsNotExist(err) {
		if b, err := os.ReadFile(MainConf); err == nil {
			_ = os.WriteFile(MainConf+".orig", b, 0o644)
		}
	}
	log.Printf("Cấu hình nginx theo VPS: %d worker, %d kết nối mỗi worker", t.WorkerProcesses, t.WorkerConnections)
	if err := m.Apply(ctx, map[string]string{
		MainConf:                             RenderMain(t),
		filepath.Join(SitesDir, DefaultFile): RenderDefault(m.HostOptions(ctx)),
		BrotliConf:                           brotliFile(),
		TrafficConf:                          RenderTraffic(),
		BlockedConf:                          RenderBlocked(),
	}); err != nil {
		return err
	}
	if _, err := m.run.Run(ctx, "systemctl", "enable", "--now", Unit); err != nil {
		return err
	}
	return nil
}

// ApplyMain rewrites the main file and the default server.
func (m *Manager) ApplyMain(ctx context.Context, t tuner.Nginx) error {
	return m.Apply(ctx, map[string]string{
		MainConf:                             RenderMain(t),
		filepath.Join(SitesDir, DefaultFile): RenderDefault(m.HostOptions(ctx)),
		BrotliConf:                           brotliFile(),
		TrafficConf:                          RenderTraffic(),
		BlockedConf:                          RenderBlocked(),
	})
}

type fileState struct {
	path    string
	data    []byte
	existed bool
}

func (f fileState) restore() {
	if f.existed {
		_ = writeFile(f.path, f.data)
	} else {
		_ = os.Remove(f.path)
	}
}

func writeFile(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".vpanel-tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// makeCacheDir makes the folder of the websites' caches. nginx's workers
// (www-data) must get through; the core's umask is 077.
func makeCacheDir() error {
	if err := os.MkdirAll(CacheDir, 0o755); err != nil {
		return err
	}
	for _, d := range []string{filepath.Dir(CacheDir), CacheDir} {
		_ = os.Chmod(d, 0o755)
	}
	return nil
}

// Apply writes files ("" deletes one), checks the configuration and reloads
// nginx. On any failure every file is put back and the error says why.
func (m *Manager) Apply(ctx context.Context, files map[string]string) error {
	if m.Dry {
		return nil
	}
	for _, content := range files {
		if strings.Contains(content, CacheDir) {
			if err := makeCacheDir(); err != nil {
				return err
			}
			break
		}
	}
	var saved []fileState
	restore := func() {
		for _, f := range saved {
			f.restore()
		}
	}
	for p, content := range files {
		b, err := os.ReadFile(p)
		saved = append(saved, fileState{path: p, data: b, existed: err == nil})
		if content == "" {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				restore()
				return err
			}
			continue
		}
		if err := writeFile(p, []byte(content)); err != nil {
			restore()
			return err
		}
	}
	if err := m.Test(ctx); err != nil {
		restore()
		return err
	}
	if err := m.reload(ctx); err != nil {
		restore()
		_ = m.reload(ctx)
		return err
	}
	return nil
}

// Test runs `nginx -t` and returns its complaint.
func (m *Manager) Test(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, err := m.run.Run(cctx, "nginx", "-t", "-q")
	var ee *execx.ExitError
	if errors.As(err, &ee) {
		msg := strings.TrimSpace(ee.Stderr)
		msg = strings.ReplaceAll(msg, "nginx: [emerg] ", "")
		msg = strings.ReplaceAll(msg, "nginx: configuration file /etc/nginx/nginx.conf test failed", "")
		return fmt.Errorf("cấu hình nginx không hợp lệ: %s", strings.TrimSpace(msg))
	}
	return err
}

// reload applies the configuration; a stopped nginx is started instead.
func (m *Manager) reload(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if _, err := m.run.Run(cctx, "systemctl", "is-active", "--quiet", Unit); err != nil {
		_, err := m.run.Run(cctx, "systemctl", "start", Unit)
		return err
	}
	before := workers()
	if _, err := m.run.Run(cctx, "systemctl", "reload", Unit); err != nil {
		return err
	}
	// "nginx -s reload" only signals the master. It starts workers with the
	// new configuration, waits a moment, then tells the old ones to stop;
	// until they do, they still take new connections with the old
	// configuration. Wait until they are gone, so a site just added answers
	// straight away.
	if len(before) == 0 {
		// No view of the workers (no /proc children list): a short pause.
		time.Sleep(500 * time.Millisecond)
		return nil
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		now := workers()
		fresh, old := false, false
		for pid := range now {
			if before[pid] {
				old = true
			} else {
				fresh = true
			}
		}
		if fresh && !old {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil
}

// workers are the PIDs of the nginx master's children.
func workers() map[string]bool {
	out := map[string]bool{}
	b, err := os.ReadFile("/run/nginx.pid")
	if err != nil {
		return out
	}
	pid := strings.TrimSpace(string(b))
	c, err := os.ReadFile("/proc/" + pid + "/task/" + pid + "/children")
	if err != nil {
		return out
	}
	for _, p := range strings.Fields(string(c)) {
		out[p] = true
	}
	return out
}

// SiteFile is where a site's server blocks live.
func SiteFile(name string) string { return filepath.Join(SitesDir, name+".conf") }

// SiteCertDir is where a site's certificate lives.
func SiteCertDir(name string) string { return filepath.Join(CertDir, name) }

// CustomCertDir is where a customer's name attached through the API keeps
// its own certificate. "_custom" cannot be a site name.
func CustomCertDir(domain string) string { return CertDir + "/_custom/" + domain }

// AccessLog and ErrorLog of a site.
func AccessLog(name string) string { return filepath.Join(LogDir, name+".access.log") }
func ErrorLog(name string) string  { return filepath.Join(LogDir, name+".error.log") }

// Uninstall stops nginx and removes it (keeping the panel's site files and
// certificates, so reinstalling brings the sites back).
func (m *Manager) Uninstall(ctx context.Context, log pkgs.Log) error {
	_, _ = m.run.Run(ctx, "systemctl", "disable", "--now", Unit)
	return m.pk.Remove(ctx, log, "nginx", "nginx-core", "nginx-full", "nginx-light")
}

// BrotliConf switches brotli compression on (beside gzip) when the
// module is loaded; it is removed otherwise, or nginx -t would fail.
const BrotliConf = "/etc/nginx/conf.d/vpanel-brotli.conf"

// brotliModule is Ubuntu's package of the brotli filter (universe).
const brotliModule = "libnginx-mod-http-brotli-filter"

// BrotliLoaded reports whether the brotli filter module is enabled.
func BrotliLoaded() bool {
	m, _ := filepath.Glob("/etc/nginx/modules-enabled/*brotli-filter*.conf")
	return len(m) > 0
}

// RenderBrotli is BrotliConf: the same types as gzip, level 5 (a good
// trade between CPU and size for on-the-fly compression).
func RenderBrotli() string {
	return "# Managed by VPanel: brotli compression (browsers that do not support it get gzip).\n" +
		"brotli on;\n" +
		"brotli_comp_level 5;\n" +
		"brotli_min_length 1024;\n" +
		"brotli_types text/plain text/css text/xml text/javascript application/json application/javascript application/xml application/rss+xml application/wasm image/svg+xml;\n"
}

// brotliFile is the BrotliConf entry of an Apply: its text, or "" (removed).
func brotliFile() string {
	if BrotliLoaded() {
		return RenderBrotli()
	}
	return ""
}

// EnsureBrotli installs the brotli module when the archive has it and
// switches compression on. Without it, gzip alone stays.
func (m *Manager) EnsureBrotli(ctx context.Context, log pkgs.Log) error {
	if m.Dry {
		return nil
	}
	if _, ok := m.Installed(ctx); !ok {
		return nil
	}
	if !BrotliLoaded() {
		if !m.pk.Candidate(ctx, brotliModule) {
			log.Printf("Kho Ubuntu không có %s: chỉ nén gzip", brotliModule)
			return nil
		}
		if err := m.pk.Install(ctx, log, brotliModule); err != nil {
			log.Printf("Không cài được module brotli (%v): chỉ nén gzip", err)
			return nil
		}
	}
	if !BrotliLoaded() {
		return nil
	}
	log.Printf("Bật nén brotli cho nginx")
	return m.Apply(ctx, map[string]string{BrotliConf: RenderBrotli()})
}
