// Package nginx installs nginx and writes its configuration: the main file
// (sized for the VPS), a default server that answers nothing for names the
// panel does not know, and one file per website.
//
// Every value that reaches a file has been validated here (domain names,
// paths, upstream addresses, integers); nothing is copied through as free
// text.
package nginx

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"vpanel/internal/tuner"
)

const (
	MainConf = "/etc/nginx/nginx.conf"
	// SitesDir holds the panel's server blocks, one file per site.
	SitesDir = "/etc/nginx/vpanel"
	// ACMERoot is the webroot for HTTP-01 challenges, shared by every site.
	// Not under /var/lib/vpanel: that directory is root-only, and nginx's
	// workers (www-data) must be able to read the challenge files.
	ACMERoot = "/var/lib/vpanel-acme"
	// LogDir: site logs are <name>.access.log and <name>.error.log here,
	// where the package's logrotate rule already rotates them.
	LogDir = "/var/log/nginx"
	// CertDir holds <site>/fullchain.pem and <site>/privkey.pem.
	CertDir = "/etc/vpanel/certs"
	// WebRoot is where static sites live (the file manager's root).
	WebRoot = "/www/wwwroot"
	// DefaultFile is the catch-all server.
	DefaultFile = "00-default.conf"
)

// Version of nginx; it decides how HTTP/2 is switched on.
type Version struct{ Major, Minor, Patch int }

var reVersion = regexp.MustCompile(`nginx/([0-9]+)\.([0-9]+)\.([0-9]+)`)

// ParseVersion reads `nginx -v` output.
func ParseVersion(s string) (Version, bool) {
	m := reVersion.FindStringSubmatch(s)
	if m == nil {
		return Version{}, false
	}
	a, _ := strconv.Atoi(m[1])
	b, _ := strconv.Atoi(m[2])
	c, _ := strconv.Atoi(m[3])
	return Version{a, b, c}, true
}

func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) }

// http2Directive: nginx 1.25.1 replaced "listen … http2" with "http2 on".
func (v Version) http2Directive() bool {
	return v.Major > 1 || (v.Major == 1 && (v.Minor > 25 || (v.Minor == 25 && v.Patch >= 1)))
}

// Options are facts about the host that change the rendering.
type Options struct {
	Version Version
	IPv6    bool // the host has IPv6: also listen on [::]
}

// RenderMain is /etc/nginx/nginx.conf. The panel owns it: the distribution's
// sites-enabled (and its default site) is not included.
func RenderMain(t tuner.Nginx) string {
	t.WorkerProcesses = max(1, min(t.WorkerProcesses, 64))
	t.WorkerConnections = max(512, min(t.WorkerConnections, 65536))
	t.RlimitNofile = max(t.WorkerConnections*2, min(t.RlimitNofile, 1048576))
	t.SSLSessionCacheMB = max(1, min(t.SSLSessionCacheMB, 256))
	return fmt.Sprintf(`# Managed by VPanel. Change it in the panel; this file is rewritten.
user www-data;
worker_processes %d;
worker_rlimit_nofile %d;
pid /run/nginx.pid;
error_log /var/log/nginx/error.log;
include /etc/nginx/modules-enabled/*.conf;

events {
	worker_connections %d;
	multi_accept on;
}

http {
	sendfile on;
	tcp_nopush on;
	types_hash_max_size 2048;
	server_tokens off;
	include /etc/nginx/mime.types;
	default_type application/octet-stream;

	ssl_protocols TLSv1.2 TLSv1.3;
	ssl_prefer_server_ciphers off;
	ssl_session_cache shared:SSL:%dm;
	ssl_session_timeout 1d;
	ssl_session_tickets off;

	access_log /var/log/nginx/access.log;

	gzip on;
	gzip_vary on;
	gzip_proxied any;
	gzip_comp_level 5;
	gzip_min_length 1024;
	gzip_types text/plain text/css text/xml text/javascript application/json application/javascript application/xml application/rss+xml application/wasm image/svg+xml;

	map $http_upgrade $connection_upgrade {
		default upgrade;
		'' close;
	}

	client_max_body_size 64m;

	include /etc/nginx/conf.d/*.conf;
	include %s/*.conf;
}
`, t.WorkerProcesses, t.RlimitNofile, t.WorkerConnections, t.SSLSessionCacheMB, SitesDir)
}

// RenderDefault answers requests for names no site has: nothing at all on
// port 80 (444 closes the connection) and no TLS handshake on 443, so the
// server does not reveal which sites it hosts.
func RenderDefault(o Options) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	w("# Managed by VPanel: names no site has get nothing.")
	w("server {")
	w("\tlisten 80 default_server;")
	if o.IPv6 {
		w("\tlisten [::]:80 default_server;")
	}
	w("\tserver_name _;")
	w("\taccess_log off;")
	w("\treturn 444;")
	w("}")
	w("server {")
	w("\tlisten 443 ssl default_server;")
	if o.IPv6 {
		w("\tlisten [::]:443 ssl default_server;")
	}
	w("\tserver_name _;")
	w("\taccess_log off;")
	w("\tssl_reject_handshake on;")
	w("}")
	return b.String()
}

// ---- sites ----

// Kinds of site.
const (
	KindStatic  = "static"  // files from Root
	KindProxy   = "proxy"   // reverse proxy to Upstream
	KindProject = "project" // reverse proxy to a Go project on 127.0.0.1
)

// Site is what a server block is made from.
type Site struct {
	Name     string
	Domains  []string
	Kind     string
	Root     string // static
	Upstream string // proxy, project: http(s)://host[:port][/path]
	// HTTPS: a certificate is in CertDir/<Name>. ForceHTTPS redirects
	// plain HTTP (except ACME challenges); HSTS adds the header.
	HTTPS      bool
	ForceHTTPS bool
	HSTS       bool
	// MaxBodyMB limits uploads (0 = the main file's 64 MB).
	MaxBodyMB int
	// TimeoutSec for proxied requests (0 = 60). Streaming turns proxy
	// buffering off (server-sent events, long polling).
	TimeoutSec int
	Streaming  bool
	// CustomServer is added to each server block that serves the site,
	// CustomLocation inside its "location /" (checked by CheckSnippet).
	CustomServer   string
	CustomLocation string
}

var (
	reName  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	reLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// ValidName checks a site name (used in file names).
func ValidName(s string) error {
	if !reName.MatchString(s) {
		return errors.New("tên website chỉ gồm chữ thường, số và dấu gạch ngang (tối đa 63 ký tự)")
	}
	return nil
}

// NormalizeDomain lowercases and checks one host name. Internationalised
// names must be given in their xn-- form. Wildcards are refused: HTTP-01
// cannot validate them.
func NormalizeDomain(d string) (string, error) {
	d = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), ".")
	if d == "" || len(d) > 253 {
		return "", errors.New("tên miền trống hoặc quá dài")
	}
	if strings.HasPrefix(d, "*.") {
		return "", fmt.Errorf("không hỗ trợ tên miền wildcard: %s", d)
	}
	if _, err := netip.ParseAddr(d); err == nil {
		return "", fmt.Errorf("%s là địa chỉ IP, cần một tên miền", d)
	}
	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return "", fmt.Errorf("tên miền không hợp lệ: %s", d)
	}
	for _, l := range labels {
		if !reLabel.MatchString(l) {
			return "", fmt.Errorf("tên miền không hợp lệ: %s (tên miền có dấu hãy nhập dạng xn--)", d)
		}
	}
	if reLabel.MatchString(labels[len(labels)-1]) && strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return "", fmt.Errorf("tên miền không hợp lệ: %s", d)
	}
	return d, nil
}

// NormalizeUpstream checks a proxy target: http or https, a host, an
// optional port and path, nothing else.
func NormalizeUpstream(s string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", errors.New("địa chỉ đích phải có dạng http://máy:port hoặc https://tên-miền")
	}
	host := u.Hostname()
	if a, err := netip.ParseAddr(host); err == nil {
		if a.Is6() {
			host = "[" + a.String() + "]"
		} else {
			host = a.String()
		}
	} else if h, err := NormalizeDomain(host); err == nil {
		host = h
	} else if host != "localhost" {
		return "", errors.New("máy đích không hợp lệ")
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return "", errors.New("port đích không hợp lệ")
		}
		host += ":" + strconv.Itoa(n)
	}
	p := u.EscapedPath()
	if p != "" && (!strings.HasPrefix(p, "/") || strings.ContainsAny(p, " ;{}\"'\\$")) {
		return "", errors.New("đường dẫn đích không hợp lệ")
	}
	return u.Scheme + "://" + host + p, nil
}

// cleanRoot checks a static site's folder: inside WebRoot, no tricks.
func cleanRoot(r string) (string, error) {
	c := path.Clean(r)
	if c != r || !strings.HasPrefix(c, WebRoot+"/") || strings.ContainsAny(c, " ;{}\"'\\$\n\t") {
		return "", fmt.Errorf("thư mục website phải nằm trong %s", WebRoot)
	}
	return c, nil
}

// Normalize checks a site and returns its canonical form.
func (s Site) Normalize() (Site, error) {
	if err := ValidName(s.Name); err != nil {
		return s, err
	}
	if len(s.Domains) == 0 || len(s.Domains) > 30 {
		return s, errors.New("cần từ 1 đến 30 tên miền")
	}
	seen := map[string]bool{}
	var doms []string
	for _, d := range s.Domains {
		n, err := NormalizeDomain(d)
		if err != nil {
			return s, err
		}
		if !seen[n] {
			seen[n] = true
			doms = append(doms, n)
		}
	}
	s.Domains = doms
	switch s.Kind {
	case KindStatic:
		r, err := cleanRoot(s.Root)
		if err != nil {
			return s, err
		}
		s.Root, s.Upstream = r, ""
	case KindProxy, KindProject:
		u, err := NormalizeUpstream(s.Upstream)
		if err != nil {
			return s, err
		}
		s.Upstream, s.Root = u, ""
	default:
		return s, errors.New("loại website không hợp lệ")
	}
	if s.MaxBodyMB < 0 || s.MaxBodyMB > 10240 {
		return s, errors.New("giới hạn upload phải từ 0 đến 10240 MB")
	}
	if s.TimeoutSec < 0 || s.TimeoutSec > 86400 {
		return s, errors.New("thời gian chờ phải từ 0 đến 86400 giây")
	}
	if !s.HTTPS {
		s.ForceHTTPS, s.HSTS = false, false
	}
	return s, nil
}

// RenderSite produces the site's file.
func RenderSite(s Site, o Options) (string, error) {
	s, err := s.Normalize()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	names := strings.Join(s.Domains, " ")
	logs := func() {
		w("\taccess_log %s/%s.access.log;", LogDir, s.Name)
		w("\terror_log %s/%s.error.log;", LogDir, s.Name)
	}
	acme := func() {
		// Before any redirect: Let's Encrypt fetches the challenge over
		// plain HTTP.
		w("\tlocation ^~ /.well-known/acme-challenge/ {")
		w("\t\troot %s;", ACMERoot)
		w("\t\tdefault_type text/plain;")
		w("\t\ttry_files $uri =404;")
		w("\t}")
	}
	custom := func(text, prefix string) {
		if strings.TrimSpace(text) == "" {
			return
		}
		w("%s# Cấu hình bổ sung (sửa trong panel: Website → Cấu hình nginx)", prefix)
		for _, l := range indent(text, prefix) {
			w("%s", l)
		}
		w("%s# Hết cấu hình bổ sung", prefix)
	}
	content := func() {
		custom(s.CustomServer, "\t")
		if s.MaxBodyMB > 0 {
			w("\tclient_max_body_size %dm;", s.MaxBodyMB)
		}
		switch s.Kind {
		case KindStatic:
			w("\troot %s;", s.Root)
			w("\tindex index.html index.htm;")
			w("\tlocation / {")
			w("\t\ttry_files $uri $uri/ =404;")
			custom(s.CustomLocation, "\t\t")
			w("\t}")
			w("\t# Hidden files (.env, .git…) are never served.")
			w("\tlocation ~ /\\.(?!well-known/) {")
			w("\t\tdeny all;")
			w("\t}")
		default:
			t := s.TimeoutSec
			if t == 0 {
				t = 60
			}
			w("\tlocation / {")
			w("\t\tproxy_pass %s;", s.Upstream)
			w("\t\tproxy_http_version 1.1;")
			w("\t\tproxy_set_header Host $host;")
			w("\t\tproxy_set_header X-Real-IP $remote_addr;")
			w("\t\tproxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;")
			w("\t\tproxy_set_header X-Forwarded-Proto $scheme;")
			w("\t\tproxy_set_header X-Forwarded-Host $host;")
			w("\t\tproxy_set_header Upgrade $http_upgrade;")
			w("\t\tproxy_set_header Connection $connection_upgrade;")
			w("\t\tproxy_connect_timeout 10s;")
			w("\t\tproxy_send_timeout %ds;", t)
			w("\t\tproxy_read_timeout %ds;", t)
			if s.Streaming {
				w("\t\tproxy_buffering off;")
				w("\t\tproxy_cache off;")
			}
			if strings.HasPrefix(s.Upstream, "https://") {
				w("\t\tproxy_ssl_server_name on;")
			}
			custom(s.CustomLocation, "\t\t")
			w("\t}")
		}
	}

	w("# Managed by VPanel: website %s. Change it in the panel; this file is rewritten.", s.Name)
	w("server {")
	w("\tlisten 80;")
	if o.IPv6 {
		w("\tlisten [::]:80;")
	}
	w("\tserver_name %s;", names)
	logs()
	acme()
	if s.HTTPS && s.ForceHTTPS {
		w("\tlocation / {")
		w("\t\treturn 301 https://$host$request_uri;")
		w("\t}")
	} else {
		content()
	}
	w("}")

	if s.HTTPS {
		w("server {")
		if o.Version.http2Directive() {
			w("\tlisten 443 ssl;")
			if o.IPv6 {
				w("\tlisten [::]:443 ssl;")
			}
			w("\thttp2 on;")
		} else {
			w("\tlisten 443 ssl http2;")
			if o.IPv6 {
				w("\tlisten [::]:443 ssl http2;")
			}
		}
		w("\tserver_name %s;", names)
		w("\tssl_certificate %s/%s/fullchain.pem;", CertDir, s.Name)
		w("\tssl_certificate_key %s/%s/privkey.pem;", CertDir, s.Name)
		if s.HSTS {
			w("\tadd_header Strict-Transport-Security \"max-age=31536000\" always;")
		}
		logs()
		acme()
		content()
		w("}")
	}
	return b.String(), nil
}
