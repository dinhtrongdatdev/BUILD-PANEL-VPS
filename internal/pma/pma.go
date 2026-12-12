// Package pma installs phpMyAdmin for the panel's MariaDB, served by the
// panel's own nginx and one of the PHP versions the panel installed:
//
//   - the official release, pinned here with its SHA-256 (a new release
//     comes with a panel update), unpacked under Dir, owned by root and
//     readable by its own account only (and nginx, through the group);
//   - its own php-fpm, made like a PHP website's (phprt.Site: own account,
//     sandbox, memory cgroup, open_basedir), named SiteName;
//   - its own nginx server on a port of its own, over HTTPS with the
//     panel's certificate, answering only under a secret path (Token), and
//     optionally only to some addresses. A port of its own keeps it on
//     another origin than the panel: a script injected into phpMyAdmin
//     cannot call the panel's API.
package pma

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"vpanel/internal/nginx"
	"vpanel/internal/phprt"
)

// The release the panel installs.
const (
	Version = "5.2.3"
	SHA256  = "12ba1c425fa4071abbd4e7668c9ebdeac0b0755a467a6d6d5026122bb47c102b"
	URL     = "https://files.phpmyadmin.net/phpMyAdmin/" + Version + "/phpMyAdmin-" + Version + "-all-languages.tar.gz"
	// PHPMax is the newest PHP this release supports officially.
	PHPMax = "8.3"
	// PHPMin is the oldest PHP it runs on.
	PHPMin = "7.2"
)

const (
	// Dir holds one folder per release and "current", a link to the live one.
	Dir = "/opt/vpanel-pma"
	// SiteName names its php-fpm (vpanel-php-vpanel-pma.service, account
	// web-vpanel-pma). Websites cannot take this name.
	SiteName = "vpanel-pma"
	// ConfFile is its nginx server. Website files are <name>.conf with
	// names of [a-z0-9-]: the underscore keeps this one apart.
	ConfFile = "vpanel_pma.conf"
	// DefaultPort is offered when none is chosen.
	DefaultPort = 8090
	// MariaDBSocket is where phpMyAdmin reaches the server.
	MariaDBSocket = "/run/mysqld/mysqld.sock"
	// UploadMB bounds imports through phpMyAdmin.
	UploadMB   = 256
	TimeoutSec = 300
	maxArchive = 64 << 20
)

// Current is the live release's folder.
func Current() string { return path.Join(Dir, "current") }

// ConfPath is the nginx file.
func ConfPath() string { return path.Join(nginx.SitesDir, ConfFile) }

// CertDir holds the copy of the panel's certificate nginx serves.
func CertDir() string { return path.Join(nginx.CertDir, SiteName) }

// TempDir is phpMyAdmin's own temporary folder (inside its php-fpm's state,
// which open_basedir allows and the sandbox keeps writable).
func TempDir() string { return path.Join(phprt.StateDir, SiteName, "tmp") }

// AccessLog and ErrorLog of its nginx server.
func AccessLog() string { return path.Join(nginx.LogDir, SiteName+".access.log") }
func ErrorLog() string  { return path.Join(nginx.LogDir, SiteName+".error.log") }

// Settings are what the administrator chose.
type Settings struct {
	PHP   string   `json:"php"`
	Port  int      `json:"port"`
	Token string   `json:"token"`
	Allow []string `json:"allow"`
	// Secret is phpMyAdmin's blowfish_secret (32 characters): it encrypts
	// the login cookie.
	Secret string `json:"secret"`
}

var (
	reToken  = regexp.MustCompile(`^[A-Za-z0-9]{24,64}$`)
	reSecret = regexp.MustCompile(`^[A-Za-z0-9]{32}$`)
)

const alnum = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// RandomString draws n characters of [A-Za-z0-9].
func RandomString(n int) (string, error) {
	b := make([]byte, n)
	out := make([]byte, n)
	for i := 0; i < n; {
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		for _, x := range b {
			// 248 = 4*62: no bias.
			if x < 248 && i < n {
				out[i] = alnum[int(x)%62]
				i++
			}
		}
	}
	return string(out), nil
}

// NewToken is a fresh secret path.
func NewToken() (string, error) { return RandomString(32) }

// NewSecret is a fresh blowfish_secret.
func NewSecret() (string, error) { return RandomString(32) }

// NormalizeAllow checks the addresses allowed in: IPs or CIDRs, in their
// canonical form, without duplicates. Empty means anyone.
func NormalizeAllow(in []string) ([]string, error) {
	if len(in) > 50 {
		return nil, errors.New("tối đa 50 IP/dải mạng được phép")
	}
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		var p netip.Prefix
		if strings.Contains(s, "/") {
			var err error
			if p, err = netip.ParsePrefix(s); err != nil {
				return nil, fmt.Errorf("dải mạng không hợp lệ: %s", s)
			}
			p = p.Masked()
		} else {
			a, err := netip.ParseAddr(s)
			if err != nil || a.Zone() != "" {
				return nil, fmt.Errorf("IP không hợp lệ: %s", s)
			}
			a = a.Unmap()
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if p.Addr().Is4In6() {
			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
		}
		if p.Bits() == 0 {
			return nil, fmt.Errorf("%s là mọi địa chỉ: để trống danh sách nếu muốn cho mọi IP vào", s)
		}
		v := p.String()
		if p.IsSingleIP() {
			v = p.Addr().String()
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out, nil
}

// PHPSupported reports whether a PHP version can run this release, and
// whether it is beyond the newest one it supports officially.
func PHPSupported(minor string) (ok, beyond bool) {
	if !phprt.ValidMinor(minor) || phprt.Newer(PHPMin, minor) {
		return false, false
	}
	return true, phprt.Newer(minor, PHPMax)
}

// Normalize checks settings (the port's neighbours are the caller's).
func (s Settings) Normalize() (Settings, error) {
	if ok, _ := PHPSupported(s.PHP); !ok {
		return s, errors.New("hãy chọn một phiên bản PHP đã cài")
	}
	if s.Port < 1024 || s.Port > 65535 {
		return s, errors.New("cổng phải từ 1024 đến 65535")
	}
	if !reToken.MatchString(s.Token) {
		return s, errors.New("đường dẫn bí mật không hợp lệ")
	}
	if !reSecret.MatchString(s.Secret) {
		return s, errors.New("khóa mã hóa cookie không hợp lệ")
	}
	a, err := NormalizeAllow(s.Allow)
	if err != nil {
		return s, err
	}
	s.Allow = a
	return s, nil
}

// Path is the secret path phpMyAdmin answers under.
func (s Settings) Path() string { return "/" + s.Token + "/" }

// Site is its php-fpm: a few workers, enough memory and time for imports.
func Site(minor string, memMaxMB int) phprt.Site {
	return phprt.Site{Name: SiteName, Minor: minor, Root: Dir, PM: "ondemand",
		MemoryLimitMB: 256, MaxChildren: 4, UploadMB: UploadMB, TimeoutSec: TimeoutSec, MemoryMaxMB: memMaxMB}
}

// RenderConfig is config.inc.php.
func RenderConfig(s Settings) (string, error) {
	s, err := s.Normalize()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	w("<?php")
	w("// Managed by VPanel: phpMyAdmin. Change it in the panel; this file is rewritten.")
	w("declare(strict_types=1);")
	w("")
	w("$cfg['blowfish_secret'] = '%s';", s.Secret)
	w("")
	w("$i = 1;")
	w("$cfg['Servers'][$i]['auth_type'] = 'cookie';")
	w("$cfg['Servers'][$i]['host'] = 'localhost';")
	w("$cfg['Servers'][$i]['socket'] = '%s';", MariaDBSocket)
	w("$cfg['Servers'][$i]['compress'] = false;")
	w("$cfg['Servers'][$i]['AllowNoPassword'] = false;")
	// MariaDB's root signs in through the system's root account only
	// (unix_socket): it has nothing to do here.
	w("$cfg['Servers'][$i]['AllowRoot'] = false;")
	w("")
	w("$cfg['TempDir'] = '%s';", TempDir())
	w("$cfg['UploadDir'] = '';")
	w("$cfg['SaveDir'] = '';")
	// Not longer than the PHP sessions behind it (session.gc_maxlifetime).
	w("$cfg['LoginCookieValidity'] = 1440;")
	w("$cfg['VersionCheck'] = false;")
	w("$cfg['SendErrorReports'] = 'never';")
	w("$cfg['ShowPhpInfo'] = false;")
	w("$cfg['DefaultLang'] = 'vi';")
	return b.String(), nil
}

// RenderNginx is its server block.
func RenderNginx(s Settings, o nginx.Options) (string, error) {
	s, err := s.Normalize()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	tok := s.Token
	w("# Managed by VPanel: phpMyAdmin. Change it in the panel; this file is rewritten.")
	w("server {")
	listen := "\tlisten %s%d ssl;"
	if !o.Version.HTTP2Directive() {
		listen = "\tlisten %s%d ssl http2;"
	}
	w(listen, "", s.Port)
	if o.IPv6 {
		w(listen, "[::]:", s.Port)
	}
	if o.Version.HTTP2Directive() {
		w("\thttp2 on;")
	}
	w("\tserver_name _;")
	w("\tssl_certificate %s/fullchain.pem;", CertDir())
	w("\tssl_certificate_key %s/privkey.pem;", CertDir())
	// Plain HTTP sent to this port is sent to HTTPS.
	w("\terror_page 497 =301 https://$host:$server_port$request_uri;")
	w("\taccess_log %s;", AccessLog())
	w("\terror_log %s;", ErrorLog())
	w("\tclient_max_body_size %dm;", UploadMB)
	w("\troot %s;", Current())
	for _, a := range s.Allow {
		w("\tallow %s;", a)
	}
	if len(s.Allow) > 0 {
		w("\tdeny all;")
	}
	// The secret path must not leave in a Referer header.
	w("\tadd_header Referrer-Policy \"no-referrer\" always;")
	w("\tadd_header X-Content-Type-Options \"nosniff\" always;")
	w("\tadd_header Strict-Transport-Security \"max-age=31536000\" always;")
	w("\t# Anything outside the secret path: the connection is closed.")
	w("\tlocation / {")
	w("\t\treturn 444;")
	w("\t}")
	w("\tlocation = /%s {", tok)
	w("\t\treturn 301 /%s/;", tok)
	w("\t}")
	w("\t# Hidden files and phpMyAdmin's internals are never served.")
	w("\tlocation ~ /\\. {")
	w("\t\treturn 404;")
	w("\t}")
	w("\tlocation ~ ^/%s/(?:(?:libraries|templates|vendor|setup|sql|src|tmp|locale|examples)/|(?:composer\\.(?:json|lock)|package\\.json|yarn\\.lock|config\\.sample\\.inc\\.php|ChangeLog|README|RELEASE-DATE-.*|LICENSE|CONTRIBUTING\\.md)$) {", tok)
	w("\t\treturn 404;")
	w("\t}")
	w("\tlocation ~ ^/%s/((?:[A-Za-z0-9_-]+/)*[A-Za-z0-9_.-]+\\.php)$ {", tok)
	w("\t\tset $pma_script $1;")
	w("\t\tif (!-f $document_root/$pma_script) {")
	w("\t\t\treturn 404;")
	w("\t\t}")
	w("\t\tinclude fastcgi_params;")
	w("\t\tfastcgi_param SCRIPT_FILENAME $realpath_root/$pma_script;")
	w("\t\tfastcgi_param SCRIPT_NAME /%s/$pma_script;", tok)
	w("\t\tfastcgi_param DOCUMENT_ROOT $realpath_root;")
	w("\t\tfastcgi_param HTTPS on;")
	w("\t\tfastcgi_param HTTP_PROXY \"\";")
	w("\t\tfastcgi_pass unix:%s;", phprt.Socket(SiteName))
	w("\t\tfastcgi_buffer_size 32k;")
	w("\t\tfastcgi_buffers 16 16k;")
	w("\t\tfastcgi_connect_timeout 10s;")
	w("\t\tfastcgi_send_timeout %ds;", TimeoutSec)
	w("\t\tfastcgi_read_timeout %ds;", TimeoutSec)
	w("\t}")
	w("\tlocation /%s/ {", tok)
	w("\t\talias %s/;", Current())
	w("\t\tindex index.php;")
	w("\t\texpires 7d;")
	w("\t}")
	w("}")
	return b.String(), nil
}

// ---- the release on disk ----

// Manager fetches and unpacks releases. Its fields are for tests.
type Manager struct {
	Dir    string // Dir
	URL    string
	SHA256 string
	Client *http.Client
}

func New() *Manager {
	return &Manager{Dir: Dir, URL: URL, SHA256: SHA256, Client: &http.Client{Timeout: 5 * time.Minute}}
}

// Log receives progress lines.
type Log interface {
	Printf(format string, a ...any)
}

// Installed is the live release ("" when none).
func (m *Manager) Installed() string {
	t, err := os.Readlink(filepath.Join(m.Dir, "current"))
	if err != nil {
		return ""
	}
	v := filepath.Base(t)
	if _, err := os.Stat(filepath.Join(m.Dir, v, "index.php")); err != nil {
		return ""
	}
	return v
}

// Fetch downloads the release, checks its SHA-256, unpacks it into
// Dir/<version>, and makes it the live one. Older releases are removed.
// gid is the group that may read it (-1: unchanged, for tests).
func (m *Manager) Fetch(ctx context.Context, log Log, version string, gid int) error {
	if err := os.MkdirAll(m.Dir, 0o750); err != nil {
		return err
	}
	if err := own(m.Dir, gid, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(m.Dir, ".download-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	log.Printf("Tải %s", m.URL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "vpanel")
	resp, err := m.Client.Do(req)
	if err != nil {
		return fmt.Errorf("không tải được phpMyAdmin: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("không tải được phpMyAdmin: máy chủ trả về %s", resp.Status)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, maxArchive+1))
	if err != nil {
		return fmt.Errorf("không tải được phpMyAdmin: %w", err)
	}
	if n > maxArchive {
		return errors.New("file tải về lớn bất thường, đã dừng")
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if sum != m.SHA256 {
		return fmt.Errorf("SHA-256 không khớp (nhận %s, cần %s): file tải về đã bị thay đổi, không cài", sum, m.SHA256)
	}
	log.Printf("Đã kiểm tra SHA-256: %s", sum)
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	dest := filepath.Join(m.Dir, version)
	stage := dest + ".new"
	_ = os.RemoveAll(stage)
	if err := unpack(tmp, stage); err != nil {
		_ = os.RemoveAll(stage)
		return fmt.Errorf("giải nén phpMyAdmin: %w", err)
	}
	// The setup wizard writes configuration from the web: never needed here.
	_ = os.RemoveAll(filepath.Join(stage, "setup"))
	if _, err := os.Stat(filepath.Join(stage, "index.php")); err != nil {
		_ = os.RemoveAll(stage)
		return errors.New("bản phpMyAdmin tải về thiếu index.php")
	}
	if err := OwnTree(stage, gid); err != nil {
		_ = os.RemoveAll(stage)
		return err
	}
	_ = os.RemoveAll(dest)
	if err := os.Rename(stage, dest); err != nil {
		return err
	}
	log.Printf("Đã giải nén vào %s", dest)
	return nil
}

// Activate points "current" at a release and removes the others.
func (m *Manager) Activate(version string) error {
	link := filepath.Join(m.Dir, "current")
	tmp := link + ".new"
	_ = os.Remove(tmp)
	if err := os.Symlink(version, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, link); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	ents, _ := os.ReadDir(m.Dir)
	for _, e := range ents {
		if e.IsDir() && e.Name() != version {
			_ = os.RemoveAll(filepath.Join(m.Dir, e.Name()))
		}
	}
	return nil
}

// WriteConfig writes config.inc.php into the live release, readable by the
// group only (it holds the cookie secret).
func (m *Manager) WriteConfig(s Settings, gid int) error {
	text, err := RenderConfig(s)
	if err != nil {
		return err
	}
	v := m.Installed()
	if v == "" {
		return errors.New("phpMyAdmin chưa được cài")
	}
	p := filepath.Join(m.Dir, v, "config.inc.php")
	tmp := p + ".vpanel-tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o640); err != nil {
		return err
	}
	if err := own(tmp, gid, 0o640); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, p)
}

// Remove deletes every release.
func (m *Manager) Remove() error { return os.RemoveAll(m.Dir) }

// unpack extracts the release's tar.gz, dropping its top folder. Only
// files and folders are taken; nothing may land outside dest.
func unpack(r io.Reader, dest string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	if err := os.MkdirAll(dest, 0o750); err != nil {
		return err
	}
	var total int64
	for {
		hd, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if strings.HasPrefix(hd.Name, "/") || slices.Contains(strings.Split(hd.Name, "/"), "..") || strings.Contains(hd.Name, "\\") {
			return fmt.Errorf("đường dẫn lạ trong file nén: %s", hd.Name)
		}
		name := strings.TrimPrefix(path.Clean("/"+hd.Name), "/")
		// Drop the top folder (phpMyAdmin-X-all-languages/).
		_, rel, ok := strings.Cut(name, "/")
		if !ok || rel == "" {
			continue
		}
		target := filepath.Join(dest, filepath.FromSlash(rel))
		if !strings.HasPrefix(target, filepath.Clean(dest)+string(os.PathSeparator)) {
			return fmt.Errorf("đường dẫn lạ trong file nén: %s", hd.Name)
		}
		switch hd.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o750); err != nil {
				return err
			}
		case tar.TypeReg:
			total += hd.Size
			if total > 512<<20 {
				return errors.New("nội dung giải nén quá lớn")
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, io.LimitReader(tr, hd.Size))
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		default:
			// Links and devices are not part of a release.
		}
	}
}

// OwnTree gives a release to root and the group: folders 0750, files 0640.
func OwnTree(root string, gid int) error {
	return filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		mode := os.FileMode(0o640)
		if d.IsDir() {
			mode = 0o750
		}
		return own(p, gid, mode)
	})
}

func own(p string, gid int, mode os.FileMode) error {
	if gid >= 0 {
		if err := os.Lchown(p, 0, gid); err != nil {
			return err
		}
	}
	return os.Chmod(p, mode)
}
