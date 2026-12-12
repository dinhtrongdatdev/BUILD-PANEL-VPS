package pma

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"vpanel/internal/nginx"
)

type nopLog struct{}

func (nopLog) Printf(string, ...any) {}

func good() Settings {
	return Settings{PHP: "8.3", Port: 8090, Token: strings.Repeat("aB3", 10), Secret: strings.Repeat("x", 32)}
}

func TestRandom(t *testing.T) {
	a, _ := NewToken()
	b, _ := NewToken()
	if a == b || !reToken.MatchString(a) {
		t.Fatalf("tokens: %q %q", a, b)
	}
	s, _ := NewSecret()
	if !reSecret.MatchString(s) {
		t.Fatalf("secret: %q", s)
	}
}

func TestNormalize(t *testing.T) {
	s, err := good().Normalize()
	if err != nil || len(s.Allow) != 0 {
		t.Fatalf("%+v %v", s, err)
	}
	for name, mod := range map[string]func(*Settings){
		"php 5.6":     func(s *Settings) { s.PHP = "5.6" },
		"php empty":   func(s *Settings) { s.PHP = "" },
		"low port":    func(s *Settings) { s.Port = 80 },
		"high port":   func(s *Settings) { s.Port = 70000 },
		"short token": func(s *Settings) { s.Token = "abc" },
		"token path":  func(s *Settings) { s.Token = strings.Repeat("a", 30) + "/../" },
		"secret":      func(s *Settings) { s.Secret = "short" },
		"allow junk":  func(s *Settings) { s.Allow = []string{"1.2.3.4; deny all"} },
		"allow all":   func(s *Settings) { s.Allow = []string{"0.0.0.0/0"} },
	} {
		s := good()
		mod(&s)
		if _, err := s.Normalize(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	a, err := NormalizeAllow([]string{" 203.0.113.7 ", "203.0.113.7", "198.51.100.9/24", "::ffff:192.0.2.1", "2001:db8::1/64", ""})
	want := []string{"203.0.113.7", "198.51.100.0/24", "192.0.2.1", "2001:db8::/64"}
	if err != nil || fmt.Sprint(a) != fmt.Sprint(want) {
		t.Fatalf("allow: %v %v", a, err)
	}
	if ok, beyond := PHPSupported("8.4"); !ok || !beyond {
		t.Fatal("8.4 runs, beyond the official range")
	}
	if ok, beyond := PHPSupported("8.3"); !ok || beyond {
		t.Fatal("8.3 is supported")
	}
	if ok, _ := PHPSupported("7.1"); ok {
		t.Fatal("7.1 is too old")
	}
}

func TestRenderConfig(t *testing.T) {
	c, err := RenderConfig(good())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"$cfg['blowfish_secret'] = '" + strings.Repeat("x", 32) + "';",
		"['auth_type'] = 'cookie';",
		"['socket'] = '/run/mysqld/mysqld.sock';",
		"['AllowRoot'] = false;",
		"['AllowNoPassword'] = false;",
		"$cfg['TempDir'] = '/var/lib/vpanel-php/vpanel-pma/tmp';",
		"$cfg['VersionCheck'] = false;",
	} {
		if !strings.Contains(c, want) {
			t.Errorf("config lacks %q:\n%s", want, c)
		}
	}
}

func TestRenderNginx(t *testing.T) {
	s := good()
	s.Allow = []string{"203.0.113.7", "2001:db8::/64"}
	tok := s.Token
	c, err := RenderNginx(s, nginx.Options{Version: nginx.Version{Major: 1, Minor: 24}, IPv6: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"\tlisten 8090 ssl http2;",
		"\tlisten [::]:8090 ssl http2;",
		"\tssl_certificate /etc/vpanel/certs/vpanel-pma/fullchain.pem;",
		"\tallow 203.0.113.7;\n\tallow 2001:db8::/64;\n\tdeny all;",
		"\tlocation / {\n\t\treturn 444;",
		"\tlocation = /" + tok + " {\n\t\treturn 301 /" + tok + "/;",
		"\tlocation /" + tok + "/ {\n\t\talias /opt/vpanel-pma/current/;",
		"fastcgi_pass unix:/run/vpanel-php/vpanel-pma/fpm.sock;",
		"Referrer-Policy \"no-referrer\"",
		"(?:libraries|templates|vendor|setup|",
	} {
		if !strings.Contains(c, want) {
			t.Errorf("nginx lacks %q:\n%s", want, c)
		}
	}
	// The internals' deny comes before the PHP location (regexes match in order).
	if strings.Index(c, "libraries|") > strings.Index(c, "\\.php)$") {
		t.Error("internals are matched after PHP")
	}
	n, _ := RenderNginx(good(), nginx.Options{Version: nginx.Version{Major: 1, Minor: 26}})
	if !strings.Contains(n, "\tlisten 8090 ssl;\n\thttp2 on;") || strings.Contains(n, "[::]") || strings.Contains(n, "deny all") {
		t.Errorf("newer nginx, no IPv6, no list:\n%s", n)
	}
	bad := good()
	bad.Token = "x"
	if _, err := RenderNginx(bad, nginx.Options{}); err == nil {
		t.Error("bad token rendered")
	}
}

type entry struct {
	name string
	body string
	typ  byte
}

func archive(t *testing.T, entries []entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o644, Typeflag: e.typ, Size: int64(len(e.body))}
		if e.typ == tar.TypeDir {
			h.Size, h.Mode = 0, 0o755
		}
		if e.typ == tar.TypeSymlink {
			h.Size, h.Linkname = 0, "/etc/passwd"
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			_, _ = tw.Write([]byte(e.body))
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func serve(t *testing.T, body []byte) (*Manager, string) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	t.Cleanup(ts.Close)
	sum := sha256.Sum256(body)
	dir := t.TempDir()
	return &Manager{Dir: dir, URL: ts.URL, SHA256: hex.EncodeToString(sum[:]), Client: ts.Client()}, dir
}

func TestFetch(t *testing.T) {
	top := "phpMyAdmin-9.9.9-all-languages/"
	body := archive(t, []entry{
		{top, "", tar.TypeDir},
		{top + "index.php", "<?php // pma", tar.TypeReg},
		{top + "js/dist/app.js", "x", tar.TypeReg},
		{top + "setup/index.php", "<?php // wizard", tar.TypeReg},
		{top + "link", "", tar.TypeSymlink},
	})
	m, dir := serve(t, body)
	ctx := context.Background()
	if m.Installed() != "" {
		t.Fatal("installed before fetching")
	}
	if err := m.Fetch(ctx, nopLog{}, "9.9.9", -1); err != nil {
		t.Fatal(err)
	}
	if err := m.Activate("9.9.9"); err != nil {
		t.Skipf("symlinks unavailable here: %v", err)
	}
	if m.Installed() != "9.9.9" {
		t.Fatalf("installed: %q", m.Installed())
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "current", "js", "dist", "app.js")); string(b) != "x" {
		t.Fatal("file not unpacked through current")
	}
	if _, err := os.Stat(filepath.Join(dir, "9.9.9", "setup")); err == nil {
		t.Fatal("the setup wizard was kept")
	}
	if _, err := os.Lstat(filepath.Join(dir, "9.9.9", "link")); err == nil {
		t.Fatal("a link from the archive was created")
	}
	if err := m.WriteConfig(good(), -1); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "9.9.9", "config.inc.php")); !strings.Contains(string(b), "blowfish_secret") {
		t.Fatal("config not written")
	}

	// A newer release replaces the old one. (Windows cannot rename a link
	// over a link to a folder; the panel runs on Linux.)
	if runtime.GOOS == "windows" {
		return
	}
	m2, _ := serve(t, archive(t, []entry{{"phpMyAdmin-10/index.php", "<?php", tar.TypeReg}}))
	m2.Dir = dir
	if err := m2.Fetch(ctx, nopLog{}, "10.0.0", -1); err != nil {
		t.Fatal(err)
	}
	if err := m2.Activate("10.0.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "9.9.9")); err == nil || m2.Installed() != "10.0.0" {
		t.Fatalf("old release kept, or new one not live: %q", m2.Installed())
	}
	if err := m2.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("not removed")
	}
}

func TestFetchRefuses(t *testing.T) {
	ctx := context.Background()
	body := archive(t, []entry{{"p/index.php", "<?php", tar.TypeReg}})
	m, dir := serve(t, body)
	m.SHA256 = strings.Repeat("0", 64)
	if err := m.Fetch(ctx, nopLog{}, "1.0", -1); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("wrong checksum: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "1.0")); err == nil {
		t.Fatal("unpacked despite the checksum")
	}

	for name, entries := range map[string][]entry{
		"escape":   {{"p/../../evil.php", "x", tar.TypeReg}, {"p/index.php", "<?php", tar.TypeReg}},
		"absolute": {{"/p/index.php", "x", tar.TypeReg}},
		"no index": {{"p/readme.txt", "x", tar.TypeReg}},
	} {
		m, dir := serve(t, archive(t, entries))
		if err := m.Fetch(ctx, nopLog{}, "1.0", -1); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil.php")); err == nil {
			t.Errorf("%s: wrote outside", name)
		}
		if _, err := os.Stat(filepath.Join(dir, "1.0")); err == nil {
			t.Errorf("%s: release kept", name)
		}
	}

	m, _ = serve(t, []byte("not a gzip"))
	if err := m.Fetch(ctx, nopLog{}, "1.0", -1); err == nil {
		t.Error("garbage accepted")
	}
}
