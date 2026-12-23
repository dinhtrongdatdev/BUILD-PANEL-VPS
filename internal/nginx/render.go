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
	// CacheDir holds each PHP website's FastCGI cache (<CacheDir>/<name>).
	CacheDir = "/var/cache/nginx/vpanel"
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

// HTTP2Directive reports whether this nginx wants "http2 on" rather than
// "listen … http2" (for server blocks written outside this package).
func (v Version) HTTP2Directive() bool { return v.http2Directive() }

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
	# Room for many long names (customers' domains added through the API).
	server_names_hash_max_size 4096;
	server_names_hash_bucket_size 128;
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
	KindPHP     = "php"     // files from Root, .php through the website's php-fpm
)

// DefaultNoExecDirs: upload folders where a .php file is never run (a
// shell uploaded through a form stays a dead file).
var DefaultNoExecDirs = []string{"wp-content/uploads", "uploads", "storage", "files", "media"}

// Site is what a server block is made from.
type Site struct {
	Name     string
	Domains  []string
	Kind     string
	Root     string // static
	Upstream string // proxy, project: http(s)://host[:port][/path]
	// CloudflareOnly refuses visitors who connect to this server directly.
	CloudflareOnly bool
	// Paused answers everybody with a notice and 503.
	Paused bool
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
	// AllowHidden (proxied sites) lets requests for hidden paths (/.env,
	// /.git/config) reach the application; they are refused otherwise.
	AllowHidden bool
	// CustomServer is added to each server block that serves the site,
	// CustomLocation inside its "location /" (checked by CheckSnippet).
	CustomServer   string
	CustomLocation string
	// PHP: the website's php-fpm socket, an optional FastCGI cache of
	// pages (CacheMinutes long), and extra folders where .php never runs.
	PHPSocket    string
	FastCGICache bool
	CacheMinutes int
	NoExecDirs   []string
	// RateLimit: requests per second one address may make (0 = no limit),
	// RateBurst how many above that are let through at once before the rest
	// get 429. A page with its images and scripts is many requests.
	RateLimit int
	RateBurst int
	// APIRules limit single APIs or keep room for them (apilimit.go);
	// OthersMax is how many requests at once the rest gets then.
	APIRules  []APIRule
	OthersMax int
	// CopyPorts: more copies of the application on this machine that share
	// the visitors with Upstream. Sticky keeps a visitor on one copy.
	CopyPorts []int
	Sticky    bool
	// Custom are the customers' own names added through the API (served
	// like Domains, not counted in their limit). One with HasCert gets its
	// own HTTPS server with the certificate in CustomCertDir(name).
	Custom []CustomDomain
}

// CustomDomain is a customer's name attached to a site.
type CustomDomain struct {
	Name    string
	HasCert bool
}

// MaxCustomDomains bounds the customers' names of one site.
const MaxCustomDomains = 5000

var (
	reSocket = regexp.MustCompile(`^/run/[a-z0-9][a-z0-9/._-]{0,200}\.sock$`)
	reNoExec = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,63}(/[A-Za-z0-9_-][A-Za-z0-9._-]{0,63}){0,7}$`)
	reName   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	reLabel  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// ValidName checks a site name (used in file names).
func ValidName(s string) error {
	if !reName.MatchString(s) {
		return errors.New("tên website chỉ gồm chữ thường, số và dấu gạch ngang (tối đa 63 ký tự)")
	}
	return nil
}

// NormalizeSiteDomain is NormalizeDomain for a site's own names, which may
// also be one-level wildcards ("*.example.com"): nginx serves them, and the
// certificate is uploaded (Let's Encrypt gives wildcards through DNS only).
func NormalizeSiteDomain(d string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(d))
	if !strings.HasPrefix(t, "*.") {
		return NormalizeDomain(d)
	}
	n, err := NormalizeDomain(t[2:])
	if err != nil {
		return "", fmt.Errorf("tên miền wildcard không hợp lệ: %s", t)
	}
	return "*." + n, nil
}

// IsWildcard tells a "*.example.com" name.
func IsWildcard(d string) bool { return strings.HasPrefix(d, "*.") }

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
	if s.RateLimit < 0 || s.RateLimit > MaxRate || s.RateBurst < 0 || s.RateBurst > MaxBurst {
		return s, fmt.Errorf("giới hạn tốc độ phải từ 1 đến %d request/giây, cho vượt tối đa %d", MaxRate, MaxBurst)
	}
	if len(s.Domains) == 0 || len(s.Domains) > 30 {
		return s, errors.New("cần từ 1 đến 30 tên miền")
	}
	seen := map[string]bool{}
	var doms []string
	for _, d := range s.Domains {
		n, err := NormalizeSiteDomain(d)
		if err != nil {
			return s, err
		}
		if !seen[n] {
			seen[n] = true
			doms = append(doms, n)
		}
	}
	s.Domains = doms
	if len(s.Custom) > MaxCustomDomains {
		return s, fmt.Errorf("tối đa %d tên miền khách cho một website", MaxCustomDomains)
	}
	var custom []CustomDomain
	for _, cd := range s.Custom {
		n, err := NormalizeDomain(cd.Name)
		if err != nil {
			return s, err
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		custom = append(custom, CustomDomain{Name: n, HasCert: cd.HasCert})
	}
	s.Custom = custom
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
	case KindPHP:
		r, err := cleanRoot(s.Root)
		if err != nil {
			return s, err
		}
		if !reSocket.MatchString(s.PHPSocket) || strings.Contains(s.PHPSocket, "..") {
			return s, errors.New("socket PHP không hợp lệ")
		}
		dirs, err := NormalizeNoExec(s.NoExecDirs)
		if err != nil {
			return s, err
		}
		s.Root, s.Upstream, s.NoExecDirs = r, "", dirs
		if s.CacheMinutes <= 0 {
			s.CacheMinutes = 10
		}
		if s.CacheMinutes > 1440 {
			return s, errors.New("thời gian giữ cache tối đa 1440 phút")
		}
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
	if s.Kind != KindProject {
		s.CopyPorts, s.Sticky = nil, false
	}
	s, err := s.checkAPIRules()
	if err != nil {
		return s, err
	}
	return s, s.checkSpeed()
}

// NormalizeNoExec checks the extra folders where PHP must not run
// (relative to the website's folder) and drops duplicates of the defaults.
func NormalizeNoExec(dirs []string) ([]string, error) {
	if len(dirs) > 20 {
		return nil, errors.New("tối đa 20 thư mục cấm chạy PHP")
	}
	seen := map[string]bool{}
	for _, d := range DefaultNoExecDirs {
		seen[d] = true
	}
	out := []string{}
	for _, d := range dirs {
		d = strings.Trim(strings.TrimSpace(d), "/")
		if d == "" {
			continue
		}
		if !reNoExec.MatchString(d) || strings.Contains(d, "..") {
			return nil, fmt.Errorf("thư mục cấm chạy PHP không hợp lệ: %s", d)
		}
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out, nil
}

// zoneName is the FastCGI cache zone of a site.
// RateZone is the name of a site's rate limit (in its error log's refusals).
func RateZone(site string) string { return "vpanel_rl_" + strings.ReplaceAll(site, "-", "_") }

func zoneName(site string) string { return "vpanel_" + strings.ReplaceAll(site, "-", "_") }

// regexDirs makes an alternation of folder names for a location regex.
func regexDirs(dirs []string) string {
	q := make([]string, 0, len(dirs))
	for _, d := range dirs {
		q = append(q, regexp.QuoteMeta(d))
	}
	return strings.Join(q, "|")
}

// The largest rate limit and burst a site may set.
const (
	MaxRate  = 10000
	MaxBurst = 100000
)

// pausedPage is written inside double quotes: it has none of its own, and no $.
const pausedPage = `<!doctype html><html lang='vi'><meta charset='utf-8'><meta name='viewport' content='width=device-width'>` +
	`<title>Website đang bảo trì</title><body style='font-family:system-ui,sans-serif;display:grid;place-items:center;min-height:90vh;margin:0;text-align:center'>` +
	`<h1 style='font-size:1.4rem;font-weight:600;padding:0 1rem'>Website đang bảo trì trong ít phút, vui lòng thử lại sau</h1></body></html>`

// RenderSite produces the site's file.
func RenderSite(s Site, o Options) (string, error) {
	s, err := s.Normalize()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	names := strings.Join(s.Domains, " ")
	// logs: what every server block of the site has, its logs and its
	// rate limit (whose refusals go to its error log, for the panel).
	logs := func() {
		w("\taccess_log %s/%s.access.log %s;", LogDir, s.Name, LogFormat)
		w("\terror_log %s/%s.error.log;", LogDir, s.Name)
		if s.RateLimit > 0 {
			w("\tlimit_req zone=%s burst=%d nodelay;", RateZone(s.Name), s.RateBurst)
			w("\tlimit_req_status 429;")
			// The site's error log keeps "error" and above: a refusal logged
			// any lower never reaches the panel, which bans from it.
			w("\tlimit_req_log_level error;")
		}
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
	php := func() {
		w("\troot %s;", s.Root)
		w("\tindex index.php index.html index.htm;")
		if s.FastCGICache {
			// Pages are cached only for anonymous GET/HEAD requests without a
			// query string; signed-in users, carts and admin pages always
			// reach PHP. A response with Set-Cookie or "no-cache" is never
			// stored (nginx honours PHP's headers).
			w("\tset $vpanel_nocache 0;")
			w("\tif ($request_method !~ ^(GET|HEAD)$) { set $vpanel_nocache 1; }")
			w("\tif ($query_string != \"\") { set $vpanel_nocache 1; }")
			w("\tif ($request_uri ~* \"/wp-admin/|/wp-login\\.php|/xmlrpc\\.php|/wp-json/|/admin|/login|/cart|/checkout|/my-account|/feed/|sitemap.*\\.xml\") { set $vpanel_nocache 1; }")
			w("\tif ($http_cookie ~* \"wordpress_logged_in|wp-postpass|comment_author|woocommerce_items_in_cart|woocommerce_cart_hash|PHPSESSID|laravel_session|XSRF-TOKEN\") { set $vpanel_nocache 1; }")
			w("\tadd_header X-Cache $upstream_cache_status;")
		}
		w("\tlocation / {")
		w("\t\ttry_files $uri $uri/ /index.php$is_args$args;")
		custom(s.CustomLocation, "\t\t")
		w("\t}")
		w("\t# Hidden files (.env, .git…), backups, logs and dependency lists are never served.")
		w("\tlocation ~ /\\.(?!well-known/) {")
		w("\t\tdeny all;")
		w("\t}")
		w("\tlocation ~* \\.(?:ini|log|sql|sqlite|bak|old|orig|swp|dist|sh|env)$ {")
		w("\t\tdeny all;")
		w("\t}")
		w("\tlocation ~* (?:^|/)(?:composer\\.(?:json|lock)|package(?:-lock)?\\.json|auth\\.json|wp-config\\.php\\.\\w+)$ {")
		w("\t\tdeny all;")
		w("\t}")
		w("\t# Upload folders: a .php file there is never run.")
		w("\tlocation ~* ^/(?:%s)/.*\\.(?:php[0-9]?|phtml|phar|pht)$ {", regexDirs(append(append([]string{}, DefaultNoExecDirs...), s.NoExecDirs...)))
		w("\t\tdeny all;")
		w("\t}")
		// fastcgi hands the request to PHP. script is what runs: the file the
		// path names, or index.php for an API whose answers are kept.
		fastcgi := func(script string) {
			w("\t\tinclude fastcgi_params;")
			// The resolved path: open_basedir and OPcache see the real file,
			// and a deployment that swaps a symlink is picked up at once.
			w("\t\tfastcgi_param SCRIPT_FILENAME $realpath_root%s;", script)
			if script != "$fastcgi_script_name" {
				w("\t\tfastcgi_param SCRIPT_NAME %s;", script)
				w("\t\tfastcgi_param DOCUMENT_URI %s;", script)
			}
			w("\t\tfastcgi_param DOCUMENT_ROOT $realpath_root;")
			w("\t\tfastcgi_param HTTP_PROXY \"\";")
			w("\t\tfastcgi_pass unix:%s;", s.PHPSocket)
			w("\t\tfastcgi_index index.php;")
			w("\t\tfastcgi_buffer_size 32k;")
			w("\t\tfastcgi_buffers 16 16k;")
			w("\t\tfastcgi_busy_buffers_size 64k;")
			t := s.TimeoutSec
			if t == 0 {
				t = 60
			}
			w("\t\tfastcgi_connect_timeout 10s;")
			w("\t\tfastcgi_send_timeout %ds;", t)
			w("\t\tfastcgi_read_timeout %ds;", t)
		}
		for _, r := range s.cachedRules() {
			s.phpCached(w, r, fastcgi)
		}
		w("\tlocation ~ \\.php$ {")
		// Only files that exist: no path-info tricks (cgi.fix_pathinfo is off too).
		w("\t\ttry_files $uri =404;")
		fastcgi("$fastcgi_script_name")
		if s.FastCGICache {
			w("\t\tfastcgi_cache %s;", zoneName(s.Name))
			w("\t\tfastcgi_cache_key \"$scheme$request_method$host$request_uri\";")
			w("\t\tfastcgi_cache_valid 200 301 302 %dm;", s.CacheMinutes)
			w("\t\tfastcgi_cache_valid 404 1m;")
			w("\t\tfastcgi_cache_use_stale error timeout updating invalid_header http_500 http_503;")
			w("\t\tfastcgi_cache_background_update on;")
			w("\t\tfastcgi_cache_lock on;")
			w("\t\tfastcgi_cache_bypass $vpanel_nocache;")
			w("\t\tfastcgi_no_cache $vpanel_nocache;")
		}
		w("\t}")
		w("\t# Static files: cached by browsers for 30 days, not logged.")
		w("\tlocation ~* \\.(?:%s)$ {", AssetExts)
		w("\t\texpires 30d;")
		w("\t\taccess_log off;")
		w("\t\ttry_files $uri /index.php$is_args$args;")
		w("\t}")
	}
	// direct closes the connection of whoever did not come through
	// Cloudflare, and refuses who is banned. Server-level, so it goes before every location; the
	// variable is TrafficConf's.
	direct := func() {
		if s.CloudflareOnly {
			w("\t# Visitors from Cloudflare only: a direct connection gets no answer.")
			w("\tif ($vpanel_direct) {")
			w("\t\treturn 444;")
			w("\t}")
		}
		w("\t# Banned addresses (BlockedConf).")
		w("\tif ($vpanel_blocked) {")
		w("\t\treturn 403;")
		w("\t}")
	}
	content := func() {
		if s.Paused {
			w("\tlocation / {")
			w("\t\ttypes { }") // or /x.css would be sent as a style sheet
			w("\t\tdefault_type \"text/html; charset=utf-8\";")
			w("\t\tadd_header Retry-After 300 always;")
			w("\t\tadd_header Cache-Control no-store always;")
			w("\t\treturn 503 \"%s\";", pausedPage)
			w("\t}")
			return
		}
		s.apiLimits(w)
		if len(s.cachedRules()) > 0 && !(s.Kind == KindPHP && s.FastCGICache) {
			w("\tadd_header %s $upstream_cache_status;", APICacheHeader)
		}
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
		case KindPHP:
			php()
		default:
			t := s.TimeoutSec
			if t == 0 {
				t = 60
			}
			pass, connection := s.proxyTarget()
			proxy := func(cached bool) {
				if cached {
					// Without a trailing "/": nginx takes no path here.
					pass = strings.TrimSuffix(pass, "/")
				}
				w("\t\tproxy_pass %s;", pass)
				w("\t\tproxy_http_version 1.1;")
				w("\t\tproxy_set_header Host $host;")
				w("\t\tproxy_set_header X-Real-IP $remote_addr;")
				w("\t\tproxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;")
				w("\t\tproxy_set_header X-Forwarded-Proto $scheme;")
				w("\t\tproxy_set_header X-Forwarded-Host $host;")
				w("\t\tproxy_set_header Upgrade $http_upgrade;")
				w("\t\tproxy_set_header Connection %s;", connection)
				w("\t\tproxy_connect_timeout 10s;")
				w("\t\tproxy_send_timeout %ds;", t)
				w("\t\tproxy_read_timeout %ds;", t)
				s.proxyExtras(w)
				if cached {
					// Kept as plain text; nginx compresses it for each visitor.
					w("\t\tproxy_set_header Accept-Encoding \"\";")
				} else if s.Streaming {
					w("\t\tproxy_buffering off;")
					w("\t\tproxy_cache off;")
				}
				if strings.HasPrefix(s.Upstream, "https://") {
					w("\t\tproxy_ssl_server_name on;")
				}
				custom(s.CustomLocation, "\t\t")
			}
			w("\tlocation / {")
			proxy(false)
			w("\t}")
			if !s.AllowHidden {
				// An application that serves its own folder by mistake must
				// not hand out its secrets. After the administrator's own
				// locations, which win (regex locations match in order).
				w("\t# Hidden files (.env, .git…) are never asked of the application.")
				w("\tlocation ~ /\\.(?!well-known/) {")
				w("\t\tdeny all;")
				w("\t}")
			}
			for _, r := range s.cachedRules() {
				w("\tlocation ~* \"%s\" {", apiRegex(r.Path))
				proxy(true)
				s.cacheLines(w, r)
				w("\t}")
			}
		}
	}

	w("# Managed by VPanel: website %s. Change it in the panel; this file is rewritten.", s.Name)
	if s.RateLimit > 0 {
		// 10 MB holds about 160 000 addresses.
		w("limit_req_zone $binary_remote_addr zone=%s:10m rate=%dr/s;", RateZone(s.Name), s.RateLimit)
	}
	s.apiZones(w)
	s.poolBlock(w)
	s.cacheZones(w)
	if s.Kind == KindPHP && s.FastCGICache {
		w("fastcgi_cache_path %s/%s levels=1:2 keys_zone=%s:16m max_size=1024m inactive=%dm use_temp_path=off;",
			CacheDir, s.Name, zoneName(s.Name), max(60, s.CacheMinutes*2))
	}
	names80 := names
	names443 := names
	var ownCert []string
	for _, cd := range s.Custom {
		names80 += " " + cd.Name
		if cd.HasCert {
			ownCert = append(ownCert, cd.Name)
		} else {
			names443 += " " + cd.Name
		}
	}
	w("server {")
	w("\tlisten 80;")
	if o.IPv6 {
		w("\tlisten [::]:80;")
	}
	w("\tserver_name %s;", names80)
	logs()
	direct()
	acme()
	if s.HTTPS && s.ForceHTTPS {
		w("\tlocation / {")
		w("\t\treturn 301 https://$host$request_uri;")
		w("\t}")
	} else {
		content()
	}
	w("}")

	https := func(serverName, certDir string) {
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
		w("\tserver_name %s;", serverName)
		w("\tssl_certificate %s/fullchain.pem;", certDir)
		w("\tssl_certificate_key %s/privkey.pem;", certDir)
		if s.HSTS {
			w("\tadd_header Strict-Transport-Security \"max-age=31536000\" always;")
		}
		logs()
		direct()
		acme()
		content()
		w("}")
	}
	if s.HTTPS {
		https(names443, CertDir+"/"+s.Name)
	}
	for _, d := range ownCert {
		w("# Tên miền khách %s: chứng chỉ riêng.", d)
		https(d, CustomCertDir(d))
	}
	return b.String(), nil
}
