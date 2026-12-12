package phprt

import (
	"strings"
	"testing"
)

func TestVersions(t *testing.T) {
	for _, v := range []string{"7.4", "8.0", "8.3", "8.5", "8.6", "9.0"} {
		if !ValidMinor(v) {
			t.Errorf("%s refused", v)
		}
	}
	for _, v := range []string{"", "7.3", "5.6", "8", "8.10", "8.3.1", "8.3;", "10.0"} {
		if ValidMinor(v) {
			t.Errorf("%q accepted", v)
		}
	}
	got := ParsePkgNames("php8.3-fpm\nphp8.3-cli\nphp7.4-fpm\nphp5.6-fpm\nphp8.6-fpm\nphp-fpm\nphp8.5-fpm\nphp8.3-fpm\n")
	if strings.Join(got, ",") != "8.6,8.5,8.3,7.4" {
		t.Errorf("pkgnames: %v", got)
	}
	inst, cand := ParsePolicy("php8.3-fpm:\n  Installed: 8.3.14-1+ubuntu24.04.1+deb.sury.org+1\n  Candidate: 8.3.15-1+ubuntu24.04.1+deb.sury.org+1\n  Version table:\n")
	if Upstream(inst) != "8.3.14" || Upstream(cand) != "8.3.15" {
		t.Errorf("policy: %q %q", inst, cand)
	}
	if i, c := ParsePolicy("x:\n  Installed: (none)\n  Candidate: (none)\n"); i != "" || c != "" {
		t.Errorf("none: %q %q", i, c)
	}
	if Upstream("8.3.6-0ubuntu0.24.04.3") != "8.3.6" || Upstream("1:7.4.33-1") != "7.4.33" {
		t.Error("upstream")
	}
	if !Newer("8.10", "8.9") || Newer("7.4", "8.0") {
		t.Error("newer")
	}
	if !EOL("7.4") || EOL("8.3") {
		t.Error("eol")
	}
	p := strings.Join(Programs(), " ")
	for _, want := range []string{"php-fpm7.4", "php-fpm8.5", "php8.3", "phpenmod", "phpdismod", "groupdel"} {
		if !strings.Contains(p, want) {
			t.Errorf("program %s not allowed", want)
		}
	}
}

func TestPackages(t *testing.T) {
	b := strings.Join(BasePackages("8.3"), " ")
	for _, want := range []string{"php8.3-fpm", "php8.3-cli", "php8.3-opcache", "php8.3-mysql", "php8.3-intl", "php8.3-mbstring"} {
		if !strings.Contains(b, want) {
			t.Errorf("8.3 base lacks %s: %s", want, b)
		}
	}
	if strings.Contains(b, "imagick") || strings.Contains(b, "php8.3-common php8.3-common") {
		t.Errorf("8.3 base: %s", b)
	}
	if strings.Contains(strings.Join(BasePackages("8.5"), " "), "opcache") {
		t.Error("OPcache is built into 8.5")
	}
	if !strings.Contains(strings.Join(BasePackages("7.4"), " "), "php7.4-json") {
		t.Error("7.4 needs php7.4-json")
	}
	if Package("8.5", "opcache") != "" || Package("8.4", "opcache") != "php8.4-opcache" || Package("8.3", "exif") != "php8.3-common" ||
		Package("8.3", "pdo_mysql") != "php8.3-mysql" || Package("8.3", "nope") != "" {
		t.Error("package names")
	}
}

func TestUserName(t *testing.T) {
	if UserName("shop") != "web-shop" {
		t.Error(UserName("shop"))
	}
	long := strings.Repeat("a", 20) + "-" + strings.Repeat("b", 40)
	u := UserName(long)
	if len(u) > 32 || !strings.HasPrefix(u, "web-aaaa") || u == UserName(long+"c") {
		t.Errorf("long name %q", u)
	}
}

func site() Site {
	return Site{Name: "shop", Minor: "8.3", Root: "/www/wwwroot/shop.example.com", MemoryLimitMB: 256, MaxChildren: 6,
		UploadMB: 64, TimeoutSec: 60, PM: "ondemand", MemoryMaxMB: 1600}
}

func TestRenderPool(t *testing.T) {
	out, err := RenderPool(site())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"[shop]",
		"user = web-shop",
		"listen = /run/vpanel-php/shop/fpm.sock",
		"listen.mode = 0660",
		"pm = ondemand",
		"pm.max_children = 6",
		"pm.process_idle_timeout = 30s",
		"pm.max_requests = 500",
		"request_terminate_timeout = 70s",
		"security.limit_extensions = .php",
		"php_admin_value[open_basedir] = /www/wwwroot/shop.example.com/:/var/lib/vpanel-php/shop/:",
		"php_admin_value[disable_functions] = exec,passthru,shell_exec,system,proc_open,popen",
		"php_admin_value[memory_limit] = 256M",
		"php_admin_value[upload_max_filesize] = 64M",
		"php_admin_value[post_max_size] = 65M",
		"php_admin_value[session.save_path] = /var/lib/vpanel-php/shop/sessions",
		"php_admin_flag[display_errors] = off",
		"slowlog = /var/log/vpanel-php/shop/slow.log",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	s := site()
	s.AllowExec, s.PM = true, "dynamic"
	out, _ = RenderPool(s)
	if strings.Contains(out, "disable_functions") || !strings.Contains(out, "pm.max_spare_servers") {
		t.Errorf("allow exec / dynamic:\n%s", out)
	}
	for name, mut := range map[string]func(*Site){
		"name":       func(s *Site) { s.Name = "Shop" },
		"version":    func(s *Site) { s.Minor = "5.6" },
		"root":       func(s *Site) { s.Root = "/www/wwwroot/a/../b" },
		"root colon": func(s *Site) { s.Root = "/www/a:/etc" },
		"memory":     func(s *Site) { s.MemoryLimitMB = 1 },
		"children":   func(s *Site) { s.MaxChildren = 0 },
		"timeout":    func(s *Site) { s.TimeoutSec = 99999 },
	} {
		s := site()
		mut(&s)
		if _, err := RenderPool(s); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRenderUnit(t *testing.T) {
	out, err := RenderUnit(site())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"User=web-shop",
		"ExecStart=/usr/sbin/php-fpm8.3 --nodaemonize --fpm-config /etc/vpanel/php/shop/php-fpm.conf",
		"ExecReload=/bin/kill -USR2 $MAINPID",
		"RuntimeDirectory=vpanel-php/shop",
		"RuntimeDirectoryMode=0750",
		"MemoryMax=1600M",
		"TasksMax=56",
		"NoNewPrivileges=yes",
		"ProtectSystem=strict",
		"ReadWritePaths=/www/wwwroot/shop.example.com /var/lib/vpanel-php/shop /var/log/vpanel-php/shop",
		"PrivateTmp=yes",
		"RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	// JIT and PCRE's JIT need writable+executable memory.
	if strings.Contains(out, "MemoryDenyWriteExecute") {
		t.Error("MemoryDenyWriteExecute breaks the JIT")
	}
}

func TestINI(t *testing.T) {
	auto := Defaults(128)
	s, err := ApplyValues("8.3", auto, map[string]string{"jit": "on", "opcache_mb": "256", "validate": "off"}, 4000)
	if err != nil {
		t.Fatal(err)
	}
	out := RenderINI("8.3", s)
	for _, want := range []string{"opcache.memory_consumption = 256", "opcache.jit = tracing", "opcache.jit_buffer_size = 64M",
		"opcache.validate_timestamps = 0", "expose_php = Off", "realpath_cache_size = 4096K", "cgi.fix_pathinfo = 0"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if out := RenderINI("8.3", auto); !strings.Contains(out, "opcache.jit = off") || !strings.Contains(out, "opcache.jit_buffer_size = 0") {
		t.Errorf("JIT is off by default:\n%s", out)
	}
	if strings.Contains(RenderINI("7.4", auto), "jit") {
		t.Error("7.4 has no JIT")
	}
	for _, bad := range []map[string]string{{"opcache_mb": "1"}, {"jit": "maybe"}, {"nope": "1"}, {"interned_mb": "200", "opcache_mb": "64"}} {
		if _, err := ApplyValues("8.3", auto, bad, 4000); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if _, err := ApplyValues("7.4", auto, map[string]string{"jit": "on"}, 4000); err == nil {
		t.Error("JIT on 7.4 accepted")
	}
	if err := ValidCustom("max_input_vars = 3000\n; comment\ndate.timezone = \"Asia/Ho_Chi_Minh\"\n"); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"extension = evil.so", "open_basedir = /", "disable_functions=", "foo", "a = b\nc = d;e", "auto_prepend_file = /tmp/x.php"} {
		if ValidCustom(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestExtensions(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range Extensions {
		if seen[e.Module] || e.Pkg == "" || e.Label == "" {
			t.Errorf("extension %+v", e)
		}
		seen[e.Module] = true
	}
	for _, want := range []string{"mysqli", "pdo_mysql", "gd", "imagick", "intl", "mbstring", "zip", "curl", "redis", "opcache", "bcmath", "soap", "exif"} {
		if !seen[want] {
			t.Errorf("%s missing", want)
		}
	}
	if !Builtin("8.5", "opcache") || Builtin("8.4", "opcache") || Builtin("8.5", "gd") {
		t.Error("builtin")
	}
}
