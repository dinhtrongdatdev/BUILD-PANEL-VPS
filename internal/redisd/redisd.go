// Package redisd installs and configures Redis (or Valkey, its open-source
// fork, where the distribution ships that instead) for local use only:
// loopback, protected mode, a password by default and a memory limit.
package redisd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"vpanel/internal/execx"
	"vpanel/internal/pkgs"
	"vpanel/internal/rpc"
)

const Addr = "127.0.0.1:6379"

// Settings are what the panel keeps for Redis.
type Settings struct {
	PasswordEnabled bool   `json:"password_enabled"`
	Password        string `json:"password"`
	MaxMemoryMB     int    `json:"maxmemory_mb"`
	Policy          string `json:"policy"`
}

var Policies = map[string]bool{
	"noeviction": true, "allkeys-lru": true, "volatile-lru": true,
	"allkeys-lfu": true, "volatile-lfu": true, "volatile-ttl": true,
}

var rePassword = regexp.MustCompile(`^[A-Za-z0-9]{16,128}$`)

// DefaultMaxMemory is a tenth of the RAM, between 64 MB and 1 GB.
func DefaultMaxMemory(memMB int) int { return min(max(memMB/10, 64), 1024) }

// Validate checks settings before they reach the config file.
func (s Settings) Validate(memMB int) error {
	if s.PasswordEnabled && !rePassword.MatchString(s.Password) {
		return errors.New("mật khẩu Redis không hợp lệ")
	}
	if s.MaxMemoryMB < 16 || (memMB > 0 && s.MaxMemoryMB > memMB*3/4) {
		return fmt.Errorf("giới hạn RAM của Redis phải từ 16 MB đến %d MB", memMB*3/4)
	}
	if !Policies[s.Policy] {
		return errors.New("chính sách giải phóng bộ nhớ không hợp lệ")
	}
	return nil
}

// flavor describes the installed server.
type flavor struct {
	name, pkg, unit, dir, main, user string
}

var flavors = []flavor{
	{"redis", "redis-server", "redis-server.service", "/etc/redis", "redis.conf", "redis"},
	{"valkey", "valkey-server", "valkey-server.service", "/etc/valkey", "valkey.conf", "valkey"},
}

type Manager struct {
	run *execx.Runner
	pk  *pkgs.Manager
}

func NewManager(run *execx.Runner) *Manager { return &Manager{run: run, pk: pkgs.New(run)} }

func (m *Manager) detect(ctx context.Context) (flavor, string, bool) {
	for _, f := range flavors {
		if v, ok := m.pk.Installed(ctx, f.pkg); ok {
			return f, v, true
		}
	}
	return flavor{}, "", false
}

// Unit returns the systemd unit of the installed server, or "".
func (m *Manager) Unit(ctx context.Context) string {
	f, _, ok := m.detect(ctx)
	if !ok {
		return ""
	}
	return f.unit
}

// Installed reports the installed version.
func (m *Manager) Installed(ctx context.Context) (string, bool) {
	_, v, ok := m.detect(ctx)
	return v, ok
}

// Render produces the panel's include file. It is read after the main
// file, so its directives win.
func Render(s Settings) string {
	var b strings.Builder
	b.WriteString("# Managed by VPanel. Change it in the panel; this file is rewritten.\n")
	b.WriteString("bind 127.0.0.1 -::1\n")
	b.WriteString("protected-mode yes\n")
	b.WriteString("port 6379\n")
	fmt.Fprintf(&b, "maxmemory %dmb\n", s.MaxMemoryMB)
	fmt.Fprintf(&b, "maxmemory-policy %s\n", s.Policy)
	if s.PasswordEnabled {
		fmt.Fprintf(&b, "requirepass %s\n", s.Password)
	}
	return b.String()
}

// Fingerprint of the Redis package signing key (packages.redis.io/gpg; the
// same key is published on keyserver.ubuntu.com and keys.openpgp.org).
const Fingerprint = "54318FA4052D1E61A6B6F7BB5F4349D6BF53AA0C"

const repoURI = "https://packages.redis.io/deb"

// Install installs the newest stable Redis from the official repository
// and applies settings. Patch releases then come in automatically.
func (m *Manager) Install(ctx context.Context, log pkgs.Log, s Settings) error {
	code := pkgs.Codename()
	if !reCodename.MatchString(code) || !m.pk.Available(ctx, repoURI, code) {
		return fmt.Errorf("kho chính thức của Redis chưa có bản cho Ubuntu %q", code)
	}
	if err := m.pk.AddRepo(ctx, log, pkgs.Repo{
		Name:        "redis",
		KeyURLs:     []string{"https://packages.redis.io/gpg"},
		Fingerprint: Fingerprint,
		URI:         repoURI,
		Suite:       code,
		Components:  "main",
	}); err != nil {
		return err
	}
	if err := pkgs.AutoUpdate("redis", "packages.redis.io"); err != nil {
		log.Printf("Không bật được tự cập nhật bản vá: %v", err)
	}
	if err := m.pk.Update(ctx, log); err != nil {
		return err
	}
	if err := m.pk.Install(ctx, log, "redis"); err != nil {
		return err
	}
	if v, ok := m.pk.Installed(ctx, "redis-server"); ok {
		log.Printf("Đã cài redis-server %s", v)
	}
	return m.Apply(ctx, log, s)
}

var reCodename = regexp.MustCompile(`^[a-z]{3,20}$`)

// Apply writes the include file and restarts the server.
func (m *Manager) Apply(ctx context.Context, log pkgs.Log, s Settings) error {
	f, _, ok := m.detect(ctx)
	if !ok {
		return errors.New("Redis chưa được cài")
	}
	main := filepath.Join(f.dir, f.main)
	inc := filepath.Join(f.dir, "vpanel.conf")
	// The file holds the password: readable by root and the server only.
	if err := os.WriteFile(inc+".tmp", []byte(Render(s)), 0o640); err != nil {
		return err
	}
	if err := os.Chmod(inc+".tmp", 0o640); err != nil {
		return err
	}
	_, _ = m.run.Run(ctx, "chown", "root:"+f.user, inc+".tmp")
	if err := os.Rename(inc+".tmp", inc); err != nil {
		return err
	}
	cur, err := os.ReadFile(main)
	if err != nil {
		return err
	}
	line := "include " + inc
	if !strings.Contains(string(cur), "\n"+line+"\n") {
		add := "\n# Added by VPanel: its settings come last and win.\n" + line + "\n"
		if err := os.WriteFile(main, append(cur, []byte(add)...), 0o640); err != nil {
			return err
		}
	}
	if log != nil {
		log.Printf("Cấu hình: chỉ nghe 127.0.0.1, giới hạn %d MB, %s, mật khẩu %v", s.MaxMemoryMB, s.Policy, s.PasswordEnabled)
	}
	if _, err := m.run.Run(ctx, "systemctl", "enable", f.unit); err != nil {
		return err
	}
	if _, err := m.run.Run(ctx, "systemctl", "restart", f.unit); err != nil {
		return err
	}
	for i := 0; i < 20; i++ {
		if _, err = m.info(s); err == nil {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("Redis không trả lời sau khi khởi động lại: %w", err)
}

// info talks RESP to the server: AUTH (if needed) then INFO.
func (m *Manager) info(s Settings) (map[string]string, error) {
	c, err := net.DialTimeout("tcp", Addr, 2*time.Second)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	r := bufio.NewReader(c)
	if s.PasswordEnabled {
		fmt.Fprintf(c, "*2\r\n$4\r\nAUTH\r\n$%d\r\n%s\r\n", len(s.Password), s.Password)
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(line, "+OK") {
			return nil, errors.New("Redis từ chối mật khẩu")
		}
	}
	fmt.Fprint(c, "*1\r\n$4\r\nINFO\r\n")
	head, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(head, "$") {
		return nil, errors.New(strings.TrimSpace(head))
	}
	n, err := strconv.Atoi(strings.TrimSpace(head[1:]))
	if err != nil || n < 0 || n > 1<<20 {
		return nil, errors.New("phản hồi INFO không hợp lệ")
	}
	buf := make([]byte, n+2)
	if _, err := ioReadFull(r, buf); err != nil {
		return nil, err
	}
	return ParseInfo(string(buf[:n])), nil
}

// ParseInfo reads INFO output into a map. Keyspace lines ("db0:keys=3,...")
// are summed into "keys".
func ParseInfo(s string) map[string]string {
	out := map[string]string{}
	var keys int64
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		k, v, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		out[k] = v
		if strings.HasPrefix(k, "db") {
			for _, part := range strings.Split(v, ",") {
				if n, ok := strings.CutPrefix(part, "keys="); ok {
					if x, err := strconv.ParseInt(n, 10, 64); err == nil {
						keys += x
					}
				}
			}
		}
	}
	out["keys"] = strconv.FormatInt(keys, 10)
	return out
}

func ioReadFull(r *bufio.Reader, buf []byte) (int, error) {
	n := 0
	for n < len(buf) {
		k, err := r.Read(buf[n:])
		n += k
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// Status reports the server's state.
func (m *Manager) Status(ctx context.Context, s Settings) *rpc.RedisStatus {
	st := &rpc.RedisStatus{Listen: Addr, PasswordEnabled: s.PasswordEnabled, Password: s.Password,
		MaxMemoryMB: s.MaxMemoryMB, Policy: s.Policy}
	if !s.PasswordEnabled {
		st.Password = ""
	}
	f, v, ok := m.detect(ctx)
	if !ok {
		return st
	}
	st.Installed, st.Flavor, st.Version = true, f.name, v
	if _, err := m.run.Run(ctx, "systemctl", "is-active", "--quiet", f.unit); err != nil {
		return st
	}
	st.Running = true
	if info, err := m.info(s); err == nil {
		if ver := info["redis_version"]; ver != "" {
			st.Version = ver
		}
		if ver := info["valkey_version"]; ver != "" {
			st.Version = ver
		}
		if b, err := strconv.ParseFloat(info["used_memory"], 64); err == nil {
			st.UsedMemoryMB = float64(int(b/(1<<20)*10)) / 10
		}
		st.Keys, _ = strconv.ParseInt(info["keys"], 10, 64)
	}
	return st
}
