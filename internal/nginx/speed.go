package nginx

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// What makes a proxied website fast without a change to the application:
// connections kept open to it, several copies of it sharing the visitors,
// and answers of single APIs kept for a few seconds.

const (
	// MaxCacheSec is how long the answer of an API may be kept.
	MaxCacheSec = 300
	// MaxCopies of one project share a website's visitors.
	MaxCopies = 16
	// APICacheHeader tells whether an answer came from the cache (HIT).
	APICacheHeader = "X-Cache"

	upstreamKeep = 32 // idle connections each nginx worker keeps
)

// APICacheDir is where a website's kept answers are.
func APICacheDir(site string) string { return CacheDir + "/" + site + ".api" }

func apiCacheZone(site string) string { return zoneName(site) + "_api" }

// loopbackUpstream splits "http://127.0.0.1:3000/base" into the server and
// the path when the application runs on this machine without TLS. Others
// keep their plain address: it is also the name nginx looks up and asks the
// certificate for.
func loopbackUpstream(target string) (server, path string, ok bool) {
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "http" {
		return "", "", false
	}
	if a, err := netip.ParseAddr(u.Hostname()); err != nil || !a.IsLoopback() {
		return "", "", false
	}
	server = u.Host
	if u.Port() == "" {
		server += ":80"
	}
	return server, strings.TrimPrefix(target, "http://"+u.Host), true
}

// hasDirective reports whether nginx text sets one of the directives.
func hasDirective(text string, names ...string) bool {
	for _, l := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == ';' || r == '{' || r == '}' }) {
		if f := strings.Fields(l); len(f) > 0 && slices.Contains(names, f[0]) {
			return true
		}
	}
	return false
}

// pool is the group of servers a proxied website uses, "" when it goes to
// its address directly.
func (s Site) pool() string {
	if s.Kind != KindProxy && s.Kind != KindProject || s.Paused {
		return ""
	}
	if _, _, ok := loopbackUpstream(s.Upstream); !ok {
		return ""
	}
	// The administrator's own lines may name the address through this.
	if strings.Contains(s.CustomLocation+s.CustomServer, "$proxy_host") {
		return ""
	}
	return apiVar(s.Name) + "_app"
}

func (s Site) checkSpeed() error {
	if len(s.CopyPorts) >= MaxCopies {
		return fmt.Errorf("tối đa %d bản của một app", MaxCopies)
	}
	for _, p := range s.CopyPorts {
		if p < 1 || p > 65535 {
			return fmt.Errorf("port của bản chạy thêm không hợp lệ")
		}
	}
	if len(s.CopyPorts) > 0 && s.pool() == "" {
		return fmt.Errorf("cấu hình nginx bổ sung dùng $proxy_host nên không chia được cho nhiều bản của app")
	}
	for _, r := range s.APIRules {
		if r.CacheSec == 0 {
			continue
		}
		if s.Kind == KindStatic {
			break // nothing to keep; the rule waits for another kind
		}
		if s.Kind != KindPHP {
			// nginx takes no path in the address of a regex location.
			if u, err := url.Parse(s.Upstream); err != nil || strings.Trim(u.Path, "/") != "" {
				return fmt.Errorf("website chuyển tiếp tới một đường dẫn con nên không đệm API được")
			}
		}
		if l := ownLocation(s.CustomServer, r.Path); l != "" {
			return fmt.Errorf("cấu hình nginx bổ sung có “location %s” xử lý riêng API này, nên panel không đệm được", l)
		}
	}
	return nil
}

var reLocation = regexp.MustCompile(`(?m)^\s*location\s+(?:(=|\^~)\s*)?(/\S*)\s*\{`)

// ownLocation is the administrator's own location that answers the path, if
// any. ("/" too: it would be the panel's.) Regex locations are not looked
// at: they come first in the file, so they go on answering.
func ownLocation(text, path string) string {
	fixed, _, _ := strings.Cut(path, "*")
	for _, m := range reLocation.FindAllStringSubmatch(text, -1) {
		if m[1] == "=" && m[2] != path || m[1] != "=" && !strings.HasPrefix(fixed, m[2]) {
			continue
		}
		return m[2]
	}
	return ""
}

// poolBlock goes before the server blocks.
func (s Site) poolBlock(w func(string, ...any)) {
	name := s.pool()
	if name == "" {
		return
	}
	server, _, _ := loopbackUpstream(s.Upstream)
	w("# The application: connections to it stay open and are used again.")
	w("upstream %s {", name)
	if len(s.CopyPorts) > 0 {
		if s.Sticky {
			w("\thash $binary_remote_addr consistent;")
		} else {
			w("\tleast_conn;")
		}
		// A copy that is down refuses at once and the next one is asked:
		// counting its failures would only shut out copies that are slow.
		w("\tserver %s max_fails=0;", server)
		for _, p := range s.CopyPorts {
			w("\tserver 127.0.0.1:%d max_fails=0;", p)
		}
	} else {
		w("\tserver %s;", server)
	}
	w("\tkeepalive %d;", upstreamKeep)
	// Shorter than any server keeps them (Node.js: 5 s, gunicorn: 2 s), so
	// that a request never meets a connection the application is closing.
	w("\tkeepalive_timeout 1s;")
	w("}")
	w("map $http_upgrade $%s_conn {", apiVar(s.Name))
	w("\tdefault upgrade;")
	w("\t'' '';")
	w("}")
}

// proxyTarget is what goes into proxy_pass, and the value of the
// Connection header.
func (s Site) proxyTarget() (pass, connection string) {
	if p := s.pool(); p != "" {
		_, path, _ := loopbackUpstream(s.Upstream)
		return "http://" + p + path, "$" + apiVar(s.Name) + "_conn"
	}
	return s.Upstream, "$connection_upgrade"
}

// proxyExtras are the lines of a proxied location that go with the pool.
func (s Site) proxyExtras(w func(string, ...any)) {
	if s.pool() == "" {
		return
	}
	if !hasDirective(s.CustomLocation, "proxy_redirect") {
		// An application that redirects to its own address: nginx knew it
		// from proxy_pass, which now has another name.
		from := strings.TrimSuffix(s.Upstream, "/") + "/"
		w("\t\tproxy_redirect %s /;", from)
		for _, p := range s.CopyPorts {
			w("\t\tproxy_redirect http://127.0.0.1:%d/ /;", p)
		}
	}
	if len(s.CopyPorts) > 0 && !hasDirective(s.CustomLocation, "proxy_next_upstream") {
		// Only when a copy is down or dies: a slow answer is not asked for
		// a second time. A POST that was sent is never repeated.
		w("\t\tproxy_next_upstream error;")
	}
}

// ---- answers kept for a few seconds ----

// cachedRules are the APIs whose answers are kept.
func (s Site) cachedRules() []APIRule {
	if s.Paused || s.Kind == KindStatic {
		return nil
	}
	var out []APIRule
	for _, r := range s.APIRules {
		if r.CacheSec > 0 {
			out = append(out, r)
		}
	}
	return out
}

// harmlessCookies are set by analytics, advertising and Cloudflare: they do
// not tell the application who is signed in.
const harmlessCookies = `_ga|_ga_[A-Za-z0-9]+|_gid|_gat[A-Za-z0-9_-]*|_gcl_[a-z]+|_fbp|_fbc|_ttp|_tt_[a-z_]+|_clck|_clsk|_hj[A-Za-z0-9_]+|_ym_[a-z]+|_pk_[A-Za-z0-9._]+|__utm[a-z]+|__cf_bm|__cflb|cf_clearance|_cfuvid`

// identityHeaders carry who is asking, besides Authorization and cookies.
var identityHeaders = []string{"authorization", "proxy_authorization", "x_api_key", "api_key", "apikey", "x_auth_token", "x_access_token",
	"x_token", "token", "access_token", "auth_token", "x_session_id", "x_session_token", "x_session", "x_user_id", "x_user_token", "x_client_token",
	"x_csrf_token", "x_xsrf_token", "x_tenant_id", "x_shop_id", "cf_access_jwt_assertion", "upgrade", "range"}

// cacheZones goes before the server blocks. Everything here errs towards
// asking the application: an answer meant for one person must never be
// given to another.
func (s Site) cacheZones(w func(string, ...any)) {
	rules := s.cachedRules()
	if len(rules) == 0 {
		return
	}
	v, longest := apiVar(s.Name), 0
	for _, r := range rules {
		longest = max(longest, r.CacheSec)
	}
	kind := "proxy"
	if s.Kind == KindPHP {
		kind = "fastcgi"
	}
	w("# Đệm kết quả API (sửa trong panel: Website → API)")
	w("%s_cache_path %s levels=1:2 keys_zone=%s:4m max_size=256m inactive=%ds use_temp_path=off;",
		kind, APICacheDir(s.Name), apiCacheZone(s.Name), max(60, longest*2))
	w("# Signed in or not known: any cookie but those of analytics.")
	w("map $http_cookie $%s_ck {", v)
	w("\tdefault 1;")
	w("\t'' '';")
	w("\t\"~^(?:\\s*(?:%s)=[^;]*(?:;|$))+\\s*$\" '';", harmlessCookies)
	w("}")
	w("map \"%s\" $%s_id {", "$http_"+strings.Join(identityHeaders, "$http_"), v)
	w("\tdefault 1;")
	w("\t'' '';")
	w("}")
	w("map $http_accept $%s_ev {", v)
	w("\tdefault '';")
	w("\t\"~*text/event-stream\" 1;")
	w("}")
	w("# What the application says is private is not kept.")
	w("map \"$upstream_http_cache_control|$upstream_http_pragma\" $%s_no {", v)
	w("\tdefault '';")
	// What Laravel and Symfony put on every answer the developer said
	// nothing about.
	w("\t\"no-cache, private|\" '';")
	w("\t\"~*(?:private|no-store|no-cache|max-age=0)\" 1;")
	w("}")
}

// cacheLines go into the location of an API whose answers are kept.
func (s Site) cacheLines(w func(string, ...any), r APIRule) {
	k, v := "proxy", apiVar(s.Name)
	if s.Kind == KindPHP {
		k = "fastcgi"
	}
	w("\t\t%s_cache %s;", k, apiCacheZone(s.Name))
	// The headers an answer often depends on without the application saying so.
	w("\t\t%s_cache_key \"$scheme|$request_method|$host|$request_uri|$http_accept|$http_accept_language|$http_origin|$http_x_requested_with\";", k)
	w("\t\t%s_cache_methods GET HEAD;", k)
	if k == "proxy" {
		w("\t\tproxy_cache_convert_head off;")
	}
	w("\t\t%s_cache_valid 200 %ds;", k, r.CacheSec)
	// Errors for a moment, or everybody waiting would be let in one by one.
	w("\t\t%s_cache_valid any 1s;", k)
	// How long is the administrator's choice, not the application's; what it
	// says is private is honoured above ("_no"), and Set-Cookie by nginx.
	w("\t\t%s_ignore_headers Cache-Control Expires;", k)
	w("\t\t%s_cache_bypass $%s_ck $%s_id $%s_ev;", k, v, v, v)
	w("\t\t%s_no_cache $%s_ck $%s_id $%s_ev $%s_no;", k, v, v, v, v)
	// One request asks the application, the others wait for its answer or
	// get the one before.
	w("\t\t%s_cache_lock on;", k)
	w("\t\t%s_cache_lock_timeout 1s;", k)
	if !hasDirective(s.CustomLocation, k+"_cache_use_stale") {
		w("\t\t%s_cache_use_stale updating error timeout http_503;", k)
	}
}

// phpCached is the location of a PHP website's API whose answers are kept:
// the PHP file itself, or index.php (Laravel, WordPress…) for any other
// path.
func (s Site) phpCached(w func(string, ...any), r APIRule, fastcgi func(script string)) {
	w("\tlocation ~* \"%s\" {", apiRegex(r.Path))
	if strings.HasSuffix(strings.ToLower(r.Path), ".php") {
		w("\t\ttry_files $uri =404;")
		fastcgi("$fastcgi_script_name")
	} else {
		fastcgi("/index.php")
	}
	s.cacheLines(w, r)
	w("\t}")
}
