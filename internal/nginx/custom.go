package nginx

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

// Configuration the administrator writes for a website: either snippets
// the panel adds to the server blocks it generates (mode "panel"), or the
// whole file (mode "full"), which the panel then no longer rewrites.
//
// nginx -t is the final judge of the syntax. What is checked here is what
// nginx would accept but the panel must not: directives that load code or
// other files, and file paths outside the places a website may use. nginx's
// master process runs as root and opens log files and certificates itself,
// so an access_log pointed at /etc/cron.d would let anyone who can send a
// request write a root cron job.

const (
	ModePanel = "panel"
	ModeFull  = "full"

	// MaxCustomBytes bounds one snippet or a whole file.
	MaxCustomBytes = 64 << 10
)

// stmt is one directive. Block: it opens a block ({). Parent is the name of
// the block it is in ("" at the top of the text).
type stmt struct {
	name   string
	args   []string
	block  bool
	parent string
	depth  int
	line   int
}

// lex reads nginx configuration text into directives.
func lex(text string) ([]stmt, error) {
	var (
		out     []stmt
		words   []string
		word    strings.Builder
		inWord  bool
		line    = 1
		wLine   = 0 // line where the current statement started
		parents []string
	)
	flush := func() {
		if inWord {
			if len(words) == 0 {
				wLine = line
			}
			words = append(words, word.String())
			word.Reset()
			inWord = false
		}
	}
	parent := func() string {
		if len(parents) == 0 {
			return ""
		}
		return parents[len(parents)-1]
	}
	end := func(block bool) error {
		flush()
		if len(words) == 0 {
			return fmt.Errorf("dòng %d: thiếu tên chỉ thị trước %q", line, map[bool]string{true: "{", false: ";"}[block])
		}
		out = append(out, stmt{name: words[0], args: words[1:], block: block, parent: parent(), depth: len(parents), line: wLine})
		if block {
			parents = append(parents, words[0])
		}
		words = nil
		return nil
	}
	rs := []rune(text)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\n':
			flush()
			line++
		case r == ' ' || r == '\t' || r == '\r':
			flush()
		case r == '#' && !inWord:
			for i < len(rs) && rs[i] != '\n' {
				i++
			}
			i--
		case (r == '"' || r == '\'') && !inWord:
			q := r
			inWord = true
			i++
			for ; i < len(rs) && rs[i] != q; i++ {
				if rs[i] == '\\' && i+1 < len(rs) {
					i++
				}
				if rs[i] == '\n' {
					line++
				}
				word.WriteRune(rs[i])
			}
			if i >= len(rs) {
				return nil, fmt.Errorf("dòng %d: thiếu dấu %c đóng", line, q)
			}
			flush()
		case r == ';':
			if err := end(false); err != nil {
				return nil, err
			}
		case r == '{':
			// ${var} inside a word is a variable, not a block.
			if inWord && strings.HasSuffix(word.String(), "$") {
				for ; i < len(rs) && rs[i] != '}'; i++ {
					word.WriteRune(rs[i])
				}
				if i < len(rs) {
					word.WriteRune('}')
				}
				continue
			}
			if err := end(true); err != nil {
				return nil, err
			}
		case r == '}':
			flush()
			if len(words) > 0 {
				return nil, fmt.Errorf("dòng %d: thiếu dấu ; sau %q", line, words[0])
			}
			if len(parents) == 0 {
				return nil, fmt.Errorf("dòng %d: dấu } thừa", line)
			}
			parents = parents[:len(parents)-1]
		case r == '\\' && i+1 < len(rs):
			inWord = true
			word.WriteRune(r)
			i++
			word.WriteRune(rs[i])
		default:
			if r < 0x20 {
				return nil, fmt.Errorf("dòng %d có ký tự điều khiển", line)
			}
			inWord = true
			word.WriteRune(r)
		}
	}
	flush()
	if len(words) > 0 {
		return nil, fmt.Errorf("dòng %d: thiếu dấu ; sau %q", wLine, words[0])
	}
	if len(parents) > 0 {
		return nil, fmt.Errorf("thiếu dấu } đóng khối %q", parents[len(parents)-1])
	}
	return out, nil
}

// Directives that load code or read files the panel does not control.
var forbidden = map[string]string{
	"include":                "không cho phép include file khác",
	"load_module":            "không cho phép nạp module",
	"ssl_engine":             "không cho phép đổi engine SSL",
	"ssl_password_file":      "không cho phép đọc file mật khẩu khóa",
	"ssl_dhparam":            "không cho phép đọc file khác",
	"ssl_session_ticket_key": "không cho phép đọc file khác",
	"dav_methods":            "không cho phép WebDAV (khách ghi được file lên máy chủ)",
	"create_full_put_path":   "không cho phép WebDAV",
	"env":                    "không cho phép ở đây",
	"user":                   "không cho phép ở đây",
	"pid":                    "không cho phép ở đây",
	"daemon":                 "không cho phép ở đây",
	"master_process":         "không cho phép ở đây",
	"working_directory":      "không cho phép ở đây",
	"lock_file":              "không cho phép ở đây",
	"worker_processes":       "không cho phép ở đây",
	"http":                   "website không chứa khối http",
	"events":                 "website không chứa khối events",
	"stream":                 "website không chứa khối stream",
	"mail":                   "website không chứa khối mail",
}

// codeLoading: embedded languages (Perl, Lua, njs) run code in nginx.
func codeLoading(name string) bool {
	return strings.HasPrefix(name, "perl") || strings.HasPrefix(name, "js_") || strings.Contains(name, "lua")
}

// Where file arguments may point.
var (
	webPaths   = []string{WebRoot + "/", ACMERoot + "/", "/usr/share/nginx/"}
	logPaths   = []string{LogDir + "/"}
	authPaths  = []string{"/etc/nginx/", WebRoot + "/"}
	cachePaths = []string{"/var/cache/nginx/"}
)

// fileArgs: directives whose first argument is a file or folder, and where
// it may be. Certificates are checked against the site's own folder.
var fileArgs = map[string][]string{
	"root":                  webPaths,
	"alias":                 webPaths,
	"access_log":            logPaths,
	"error_log":             logPaths,
	"auth_basic_user_file":  authPaths,
	"proxy_cache_path":      cachePaths,
	"fastcgi_cache_path":    cachePaths,
	"uwsgi_cache_path":      cachePaths,
	"scgi_cache_path":       cachePaths,
	"client_body_temp_path": cachePaths,
	"proxy_temp_path":       cachePaths,
	"fastcgi_temp_path":     cachePaths,
	"uwsgi_temp_path":       cachePaths,
	"scgi_temp_path":        cachePaths,
}

var certArgs = map[string]bool{
	"ssl_certificate": true, "ssl_certificate_key": true, "ssl_trusted_certificate": true,
	"ssl_client_certificate": true, "ssl_crl": true, "ssl_stapling_file": true,
}

func underAny(p string, prefixes []string) bool {
	for _, pre := range prefixes {
		if strings.HasPrefix(p, pre) {
			return true
		}
	}
	return false
}

// checkPath: absolute, no "..", inside one of the prefixes. Variables are
// allowed in roots ("/www/wwwroot/$host") but not in files nginx's master
// opens as root (logs, caches).
func checkPath(p string, prefixes []string, vars bool) error {
	if !strings.HasPrefix(p, "/") {
		return errors.New("phải là đường dẫn tuyệt đối")
	}
	if strings.Contains(p, "..") {
		return errors.New("không được chứa ..")
	}
	if strings.Contains(p, "$") && !vars {
		return errors.New("không được chứa biến")
	}
	fixed := p
	if i := strings.Index(p, "$"); i >= 0 {
		fixed = p[:i]
	}
	if !underAny(path.Clean(fixed)+"/", prefixes) && !underAny(fixed, prefixes) {
		return fmt.Errorf("chỉ được nằm trong %s", strings.Join(prefixes, ", "))
	}
	return nil
}

// Check is what CheckCustom needs to know about the site.
type Check struct {
	Name    string   // site name: its certificate folder
	Domains []string // the names server_name may use (mode full)
}

// CheckSnippet checks text the panel adds inside its server blocks or
// inside their "location /".
func CheckSnippet(text string, c Check) error {
	if len(text) > MaxCustomBytes {
		return fmt.Errorf("tối đa %d KB", MaxCustomBytes>>10)
	}
	ss, err := lex(text)
	if err != nil {
		return err
	}
	for _, s := range ss {
		if err := checkStmt(s, c); err != nil {
			return err
		}
		switch s.name {
		case "server", "listen", "server_name", "upstream", "map", "geo", "split_clients",
			"limit_req_zone", "limit_conn_zone", "proxy_cache_path", "fastcgi_cache_path", "uwsgi_cache_path", "scgi_cache_path":
			return fmt.Errorf("dòng %d: %s không dùng được ở đây (chỉ dùng khi sửa toàn bộ file)", s.line, s.name)
		}
		if certArgs[s.name] {
			return fmt.Errorf("dòng %d: chứng chỉ do panel quản lý (tab SSL)", s.line)
		}
	}
	return nil
}

// CheckFull checks a whole site file and lists what it breaks.
func CheckFull(text string, c Check, hasCert bool) (warnings []string, err error) {
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("file cấu hình đang trống")
	}
	if len(text) > MaxCustomBytes {
		return nil, fmt.Errorf("tối đa %d KB", MaxCustomBytes>>10)
	}
	ss, err := lex(text)
	if err != nil {
		return nil, err
	}
	domains := map[string]bool{}
	for _, d := range c.Domains {
		domains[d] = true
	}
	servers, acme80, http80, tls := 0, false, false, false
	var cur struct{ port80, port443, acme, cert bool }
	closeServer := func() {
		if cur.port80 {
			http80 = true
			if cur.acme {
				acme80 = true
			}
		}
		if cur.port443 && cur.cert {
			tls = true
		}
		cur.port80, cur.port443, cur.acme, cur.cert = false, false, false, false
	}
	for _, s := range ss {
		if err := checkStmt(s, c); err != nil {
			return nil, err
		}
		if s.depth == 0 {
			switch s.name {
			case "server":
				closeServer()
				servers++
			case "upstream", "map", "geo", "split_clients", "limit_req_zone", "limit_conn_zone",
				"proxy_cache_path", "fastcgi_cache_path", "uwsgi_cache_path", "scgi_cache_path":
			default:
				return nil, fmt.Errorf("dòng %d: ở ngoài cùng chỉ được có khối server (và upstream, map, limit_req_zone…)", s.line)
			}
			continue
		}
		switch s.name {
		case "listen":
			if s.parent != "server" || len(s.args) == 0 {
				return nil, fmt.Errorf("dòng %d: listen phải nằm trong server", s.line)
			}
			switch s.args[0] {
			case "80", "[::]:80", "0.0.0.0:80":
				cur.port80 = true
			case "443", "[::]:443", "0.0.0.0:443":
				cur.port443 = true
			default:
				return nil, fmt.Errorf("dòng %d: website chỉ nghe port 80 và 443", s.line)
			}
			for _, a := range s.args[1:] {
				if a != "ssl" && a != "http2" {
					return nil, fmt.Errorf("dòng %d: listen chỉ nhận thêm ssl hoặc http2 (không dùng %s)", s.line, a)
				}
			}
		case "server_name":
			for _, n := range s.args {
				if !domains[strings.ToLower(n)] {
					return nil, fmt.Errorf("dòng %d: tên miền %s chưa thuộc website này: thêm nó ở tab Tổng quan trước", s.line, n)
				}
			}
		case "location":
			for _, a := range s.args {
				if strings.Contains(a, "/.well-known/acme-challenge") {
					cur.acme = true
				}
			}
		case "ssl_certificate":
			cur.cert = true
		}
	}
	closeServer()
	if servers == 0 {
		return nil, errors.New("file cần ít nhất một khối server")
	}
	if !http80 {
		warnings = append(warnings, "Không có khối server nghe port 80: Let's Encrypt không xác minh được tên miền, chứng chỉ sẽ không gia hạn được.")
	} else if !acme80 {
		warnings = append(warnings, "Khối port 80 thiếu location /.well-known/acme-challenge/: chứng chỉ Let's Encrypt sẽ không gia hạn được.")
	}
	if hasCert && !tls {
		warnings = append(warnings, "Website có chứng chỉ SSL nhưng file không có khối port 443 dùng nó: truy cập https sẽ không vào website này.")
	}
	return warnings, nil
}

// checkStmt: forbidden directives and file paths.
func checkStmt(s stmt, c Check) error {
	if why, ok := forbidden[s.name]; ok {
		return fmt.Errorf("dòng %d: %s: %s", s.line, s.name, why)
	}
	if codeLoading(s.name) {
		return fmt.Errorf("dòng %d: %s: không cho phép chạy mã trong nginx", s.line, s.name)
	}
	if pre, ok := fileArgs[s.name]; ok && len(s.args) > 0 {
		a := s.args[0]
		if (s.name == "access_log" || s.name == "error_log") && (a == "off" || strings.HasPrefix(a, "syslog:") || a == "stderr") {
			return nil
		}
		if err := checkPath(a, pre, s.name == "root" || s.name == "alias"); err != nil {
			return fmt.Errorf("dòng %d: %s %s: %v", s.line, s.name, a, err)
		}
	}
	if certArgs[s.name] && len(s.args) > 0 {
		own := CertDir + "/" + c.Name + "/"
		if err := checkPath(s.args[0], []string{own}, false); err != nil {
			return fmt.Errorf("dòng %d: %s: chỉ dùng chứng chỉ của website này (%s)", s.line, s.name, own)
		}
	}
	return nil
}

// indent puts text one level inside a block.
func indent(text, prefix string) []string {
	var out []string
	for _, l := range strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r", ""), "\n"), "\n") {
		if strings.TrimSpace(l) == "" {
			out = append(out, "")
			continue
		}
		out = append(out, prefix+l)
	}
	return out
}
