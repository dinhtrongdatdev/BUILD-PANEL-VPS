package goapp

import (
	"bytes"
	"context"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vpanel/internal/execx"
	"vpanel/internal/files"
	"vpanel/internal/rpc"
)

func settings() rpc.ProjectSettings {
	return rpc.ProjectSettings{Name: "shop-api", Exec: "/www/wwwroot/shop/server", Port: 8081}
}

func TestValidate(t *testing.T) {
	s := settings()
	if err := Validate(&s, 2); err != nil {
		t.Fatal(err)
	}
	if s.Sandbox != SandboxStrict || s.Args == nil || s.Env == nil || s.Dir != "/www/wwwroot/shop" {
		t.Fatalf("defaults not applied: %+v", s)
	}
	s = settings()
	s.Exec, s.Dir = "/www/wwwroot/shop/bin/api", "/www/wwwroot/shop/"
	if err := Validate(&s, 2); err != nil || s.Dir != "/www/wwwroot/shop" {
		t.Fatalf("explicit dir: %+v %v", s, err)
	}
	bad := map[string]func(*rpc.ProjectSettings){
		"upper-case name":        func(s *rpc.ProjectSettings) { s.Name = "Shop" },
		"name too long":          func(s *rpc.ProjectSettings) { s.Name = "a" + strings.Repeat("b", 28) },
		"privileged port":        func(s *rpc.ProjectSettings) { s.Port = 80 },
		"no program":             func(s *rpc.ProjectSettings) { s.Exec = "" },
		"program outside root":   func(s *rpc.ProjectSettings) { s.Exec = "/usr/bin/env" },
		"program is the root":    func(s *rpc.ProjectSettings) { s.Exec = "/www/wwwroot" },
		"program with ..":        func(s *rpc.ProjectSettings) { s.Exec = "/www/wwwroot/shop/../../../bin/sh" },
		"program with a space":   func(s *rpc.ProjectSettings) { s.Exec = "/www/wwwroot/my shop/server" },
		"program with a quote":   func(s *rpc.ProjectSettings) { s.Exec = `/www/wwwroot/shop/se"rver` },
		"program with percent":   func(s *rpc.ProjectSettings) { s.Exec = "/www/wwwroot/shop/%h" },
		"folder is the root":     func(s *rpc.ProjectSettings) { s.Dir = "/www/wwwroot" },
		"folder outside":         func(s *rpc.ProjectSettings) { s.Dir = "/etc" },
		"newline in argument":    func(s *rpc.ProjectSettings) { s.Args = []string{"a\nExecStartPre=/bin/sh"} },
		"reserved PORT":          func(s *rpc.ProjectSettings) { s.Env = []rpc.EnvVar{{Key: "PORT", Value: "1"}} },
		"newline in env value":   func(s *rpc.ProjectSettings) { s.Env = []rpc.EnvVar{{Key: "A", Value: "1\nB=2"}} },
		"unknown sandbox":        func(s *rpc.ProjectSettings) { s.Sandbox = "none" },
		"cpu above the machine":  func(s *rpc.ProjectSettings) { s.CPUQuotaPct = 300 },
		"tiny memory limit":      func(s *rpc.ProjectSettings) { s.MemoryMaxMB = 4 },
		"duplicate env key":      func(s *rpc.ProjectSettings) { s.Env = []rpc.EnvVar{{Key: "A", Value: "1"}, {Key: "A", Value: "2"}} },
		"lower-case env key":     func(s *rpc.ProjectSettings) { s.Env = []rpc.EnvVar{{Key: "path", Value: "x"}} },
		"wwwroot look-alike dir": func(s *rpc.ProjectSettings) { s.Exec = "/www/wwwroot2/shop/server" },
	}
	for name, mutate := range bad {
		s := settings()
		mutate(&s)
		if err := Validate(&s, 2); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if !Contains("/www/wwwroot/a", "/www/wwwroot/a/b") || Contains("/www/wwwroot/a", "/www/wwwroot/ab") || !Contains("/www/wwwroot/a", "/www/wwwroot/a") {
		t.Error("Contains")
	}
}

func TestQuoting(t *testing.T) {
	cases := map[string]string{
		`plain`:        `"plain"`,
		`two words`:    `"two words"`,
		`50%`:          `"50%%"`,
		`$HOME`:        `"$$HOME"`,
		`say "hi"`:     `"say \"hi\""`,
		`back\slash`:   `"back\\slash"`,
		`--dsn=u:p@/d`: `"--dsn=u:p@/d"`,
	}
	for in, want := range cases {
		if got := quoteExec(in); got != want {
			t.Errorf("quoteExec(%q) = %s, want %s", in, got, want)
		}
	}
	// In an environment file nothing is expanded: only \ and " are special.
	if got := quoteEnv(`p@ss"w\rd $x 100%`); got != `"p@ss\"w\\rd $x 100%"` {
		t.Errorf("quoteEnv: %s", got)
	}
}

func TestRenderUnitAndEnv(t *testing.T) {
	s := rpc.ProjectSettings{
		Name: "shop-api", Exec: "/www/wwwroot/shop/bin/server", Dir: "/www/wwwroot/shop", Port: 8081,
		Sandbox: SandboxStrict, MemoryMaxMB: 200, CPUQuotaPct: 150,
		Args: []string{"--config", "/etc/x y.toml", "100%"},
		Env:  []rpc.EnvVar{{Key: "DB_DSN", Value: `user:p"w@/db`}},
	}
	if err := Validate(&s, 4); err != nil {
		t.Fatal(err)
	}
	same := func(p string) string { return p }
	unit := RenderUnit(s, same, "/etc/vpanel/apps/shop-api.env")
	for _, want := range []string{
		"User=app-shop-api\n",
		"Group=app-shop-api\n",
		"WorkingDirectory=/www/wwwroot/shop\n",
		`ExecStart=/www/wwwroot/shop/bin/server "--config" "/etc/x y.toml" "100%%"` + "\n",
		"EnvironmentFile=/etc/vpanel/apps/shop-api.env\n",
		"ConditionPathExists=/www/wwwroot/shop/bin/server\n",
		"Restart=always\n",
		"StartLimitIntervalSec=0\n",
		"WantedBy=multi-user.target\n",
		"MemoryHigh=170M\n",
		"MemoryMax=200M\n",
		"CPUQuota=150%\n",
		"NoNewPrivileges=yes\n",
		"CapabilityBoundingSet=\n",
		"ProtectSystem=strict\n",
		"ReadWritePaths=/www/wwwroot/shop\n",
		"MemoryDenyWriteExecute=yes\n",
		"SystemCallFilter=@system-service\n",
		"SystemCallErrorNumber=EPERM\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit is missing %q", strings.TrimSpace(want))
		}
	}
	if strings.Contains(unit, "~@resources") || strings.Contains(unit, "User=root") || strings.Count(unit, "ExecStart") != 1 {
		t.Error("unit contains a directive it must not")
	}
	env := RenderEnv(s)
	for _, want := range []string{"PORT=8081\n", "GOMEMLIMIT=153MiB\n", `DB_DSN="user:p\"w@/db"` + "\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("env file is missing %q in:\n%s", strings.TrimSpace(want), env)
		}
	}
	s.Sandbox, s.AllowJIT = SandboxCompat, true
	compat := RenderUnit(s, same, "/e")
	if !strings.Contains(compat, "NoNewPrivileges=yes") || strings.Contains(compat, "ProtectSystem") || strings.Contains(compat, "SystemCallFilter") {
		t.Errorf("compat profile:\n%s", compat)
	}
	// Development machines map the logical paths elsewhere.
	moved := RenderUnit(settings(), func(p string) string { return "/tmp/dev" + p }, "/e")
	if !strings.Contains(moved, "ExecStart=/tmp/dev/www/wwwroot/shop/server") {
		t.Errorf("physical mapping not applied:\n%s", moved)
	}
}

func TestParseJournal(t *testing.T) {
	out := `{"__CURSOR":"s=aa;i=1","__REALTIME_TIMESTAMP":"1796548000123456","PRIORITY":"6","_PID":"4242","SYSLOG_IDENTIFIER":"app-shop-api","MESSAGE":"listening on 127.0.0.1:8081"}
not json at all
{"__CURSOR":"s=aa;i=2","__REALTIME_TIMESTAMP":"1796548001000000","PRIORITY":"3","_PID":"4242","MESSAGE":[112,97,110,105,99,255]}
{"__CURSOR":"s=aa;i=3","__REALTIME_TIMESTAMP":"1796548002000000","PRIORITY":"5","_PID":"1","SYSLOG_IDENTIFIER":"systemd","MESSAGE":"vpanel-app-shop-api.service: Main process exited, code=killed, status=9/KILL"}
`
	entries, cursor := ParseJournal(out)
	if len(entries) != 3 || cursor != "s=aa;i=3" {
		t.Fatalf("entries=%d cursor=%q", len(entries), cursor)
	}
	if e := entries[0]; e.Time != 1796548000123 || e.Priority != 6 || e.PID != 4242 || e.System || e.Message != "listening on 127.0.0.1:8081" {
		t.Errorf("first entry: %+v", e)
	}
	if e := entries[1]; e.Priority != 3 || !strings.HasPrefix(e.Message, "panic") {
		t.Errorf("binary message: %+v", e)
	}
	if e := entries[2]; !e.System || !strings.Contains(e.Message, "status=9/KILL") {
		t.Errorf("lifecycle entry: %+v", e)
	}
	if e, c := ParseJournal(""); len(e) != 0 || c != "" || e == nil {
		t.Errorf("empty output: %v %q", e, c)
	}
	for _, bad := range []string{"", "a b", "x;rm -rf /", "$(id)", strings.Repeat("a", 600)} {
		if ValidCursor(bad) {
			t.Errorf("cursor %q accepted", bad)
		}
	}
	if !ValidCursor("s=0f1e;i=2a;b=77;m=1c;t=63f;x=9d") {
		t.Error("real-looking cursor rejected")
	}
}

func TestParseShowUnits(t *testing.T) {
	u := ParseShowUnits("Id=vpanel-app-a.service\nActiveState=active\nMainPID=7\n\nId=vpanel-app-b.service\nActiveState=failed\nMainPID=0\n\n")
	if len(u) != 2 || u["vpanel-app-a.service"]["MainPID"] != "7" || u["vpanel-app-b.service"]["ActiveState"] != "failed" {
		t.Fatalf("%v", u)
	}
	if len(ParseShowUnits("")) != 0 {
		t.Fatal("units out of nothing")
	}
}

func TestStatusFromShow(t *testing.T) {
	running := ParseShow("ActiveState=active\nSubState=running\nMainPID=4242\nNRestarts=3\nActiveEnterTimestamp=@1796548000\nMemoryCurrent=52428800\nCPUUsageNSec=1500000000\nResult=success\nExecMainCode=0\nExecMainStatus=0\n")
	st := statusFromShow(running, true)
	if st.State != "running" || st.PID != 4242 || st.Restarts != 3 || st.Since != 1796548000 || st.MemoryMB != 50 || st.CPUSec != 1.5 || st.LastExit != "" {
		t.Errorf("running: %+v", st)
	}
	if st := statusFromShow(running, false); st.State != "no_binary" {
		t.Errorf("no binary: %+v", st)
	}
	killed := ParseShow("ActiveState=activating\nSubState=auto-restart\nMainPID=0\nNRestarts=1\nMemoryCurrent=[not set]\nResult=signal\nExecMainCode=2\nExecMainStatus=9\n")
	if st := statusFromShow(killed, true); st.State != "starting" || !strings.Contains(st.LastExit, "KILL") {
		t.Errorf("killed: %+v", st)
	}
	exited := ParseShow("ActiveState=failed\nSubState=failed\nResult=exit-code\nExecMainCode=1\nExecMainStatus=2\n")
	if st := statusFromShow(exited, true); st.State != "failed" || !strings.Contains(st.LastExit, "mã 2") {
		t.Errorf("exited: %+v", st)
	}
	oom := ParseShow("ActiveState=activating\nSubState=auto-restart\nResult=oom-kill\nExecMainCode=2\nExecMainStatus=9\n")
	if st := statusFromShow(oom, true); !strings.Contains(st.LastExit, "OOM") {
		t.Errorf("oom: %+v", st)
	}
}

// fakeELF builds the smallest file debug/elf accepts: a 64-bit little-endian
// header with no sections, for the given machine.
func fakeELF(machine elf.Machine, extra string) []byte {
	h := elf.Header64{
		Type: uint16(elf.ET_EXEC), Machine: uint16(machine), Version: 1,
		Ehsize: 64, Phentsize: 56, Shentsize: 64,
	}
	copy(h.Ident[:], []byte{0x7f, 'E', 'L', 'F', byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), 1})
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, h)
	b.WriteString(extra)
	return b.Bytes()
}

func newManager(t *testing.T) *Manager {
	t.Helper()
	dir := t.TempDir()
	fsm, err := files.New(filepath.Join(dir, "www"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fsm.Close() })
	return NewManager(execx.New(), fsm, filepath.Join(dir, "apps"), "amd64", true)
}

func TestManagerLifecycle(t *testing.T) {
	ctx := context.Background()
	m := newManager(t)
	s := settings()
	if err := Validate(&s, 2); err != nil {
		t.Fatal(err)
	}
	if err := m.Create(ctx, s); err != nil {
		t.Fatal(err)
	}
	if !m.Files.Exists("/www/wwwroot/shop") {
		t.Fatal("the project's folder was not created")
	}
	if env, err := os.ReadFile(filepath.Join(m.EnvDir, "shop-api.env")); err != nil || !strings.Contains(string(env), "PORT=8081") {
		t.Fatalf("env file: %q %v", env, err)
	}
	st := m.Status(ctx, s)
	if st.State != "no_binary" || !strings.Contains(st.ExecProblem, "Không thấy") {
		t.Fatalf("status without the program: %+v", st)
	}
	if err := m.Action(ctx, s, "start"); err == nil {
		t.Fatal("start without a program succeeded")
	}
	for name, data := range map[string][]byte{
		"a shell script":  []byte("#!/bin/sh\necho hi\n"),
		"an arm64 binary": fakeELF(elf.EM_AARCH64, ""),
		"an empty file":   {},
	} {
		if _, err := m.Files.Upload("/www/wwwroot/shop", "server", true, bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
		if st := m.Status(ctx, s); st.State != "no_binary" || st.ExecProblem == "" {
			t.Errorf("%s accepted as the program: %+v", name, st)
		}
	}
	if _, err := m.Files.Upload("/www/wwwroot/shop", "server", true, bytes.NewReader(fakeELF(elf.EM_X86_64, "v1"))); err != nil {
		t.Fatal(err)
	}
	if st := m.Status(ctx, s); st.State == "no_binary" || st.ExecProblem != "" {
		t.Fatalf("with the program in place: %+v", st)
	}
	if err := m.Action(ctx, s, "restart"); err != nil {
		t.Fatalf("restart: %v", err)
	}
	if err := m.Action(ctx, s, "explode"); err == nil {
		t.Fatal("unknown action accepted")
	}
	prev := s
	s.Port = 9000
	if err := m.Apply(ctx, prev, s); err != nil {
		t.Fatal(err)
	}
	if env, _ := os.ReadFile(filepath.Join(m.EnvDir, "shop-api.env")); !strings.Contains(string(env), "PORT=9000") {
		t.Fatal("env file not rewritten")
	}
	if err := m.Delete(ctx, s); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(m.EnvDir, "shop-api.env")); !os.IsNotExist(err) {
		t.Fatal("env file survived deletion")
	}
	if !m.Files.Exists("/www/wwwroot/shop/server") {
		t.Fatal("deleting the project removed its files")
	}
}

func TestMigrateFromReleases(t *testing.T) {
	ctx := context.Background()
	m := newManager(t)
	legacy := filepath.Join(t.TempDir(), "srv-apps")
	old := filepath.Join(legacy, "shop-api")
	rel := filepath.Join(old, "releases", "20261206-100000")
	os.MkdirAll(filepath.Join(rel, "web"), 0o755)
	os.MkdirAll(filepath.Join(old, "data", "upload"), 0o755)
	os.WriteFile(filepath.Join(rel, "server"), fakeELF(elf.EM_X86_64, "v1"), 0o755)
	os.WriteFile(filepath.Join(rel, "web", "index.html"), []byte("<h1>v1</h1>"), 0o644)
	os.WriteFile(filepath.Join(rel, ".vpanel-release"), []byte(`{"exec":"server"}`), 0o644)
	os.WriteFile(filepath.Join(old, "data", "upload", "photo.jpg"), []byte("user data"), 0o640)
	os.WriteFile(filepath.Join(old, "data", "app.db"), []byte("db"), 0o640)
	if err := os.Symlink(filepath.Join("releases", "20261206-100000"), filepath.Join(old, "current")); err != nil {
		t.Skip("symlinks are not available here: ", err)
	}
	// A link the 0.2 layout put in data, and one an app planted pointing out.
	os.Symlink(filepath.FromSlash("../current/web"), filepath.Join(old, "data", "web"))
	os.Symlink(t.TempDir(), filepath.Join(old, "data", "escape"))

	s := rpc.ProjectSettings{Name: "shop-api", Port: 8081, Exec: "server"} // as stored by 0.2
	if !IsLegacy(s) {
		t.Fatal("0.2 settings not recognised")
	}
	ns, err := m.Migrate(ctx, s, legacy)
	if err != nil {
		t.Fatal(err)
	}
	if ns.Dir != "/www/wwwroot/shop-api" || ns.Exec != "/www/wwwroot/shop-api/server" || IsLegacy(ns) {
		t.Fatalf("migrated settings: %+v", ns)
	}
	for p, want := range map[string]string{
		"/www/wwwroot/shop-api/web/index.html":   "<h1>v1</h1>",
		"/www/wwwroot/shop-api/upload/photo.jpg": "user data",
		"/www/wwwroot/shop-api/app.db":           "db",
	} {
		r, err := m.Files.Read(p)
		if err != nil || r.Content != want {
			t.Errorf("%s: %+v %v", p, r, err)
		}
	}
	for _, p := range []string{"/www/wwwroot/shop-api/.vpanel-release", "/www/wwwroot/shop-api/escape", "/www/wwwroot/shop-api/.vpanel-app"} {
		if m.Files.Exists(p) {
			t.Errorf("%s should not have been carried over", p)
		}
	}
	if st := m.Status(ctx, ns); st.ExecProblem != "" {
		t.Fatalf("migrated program does not run: %+v", st)
	}
	if err := m.FinishMigration(ns.Name, legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("the old layout was not removed")
	}
}

func pySettings() rpc.ProjectSettings {
	return rpc.ProjectSettings{Name: "blog", Runtime: "python", Python: "3.13", Dir: "/www/wwwroot/blog", Port: 8100, App: "app:app"}
}

func TestValidatePython(t *testing.T) {
	s := pySettings()
	if err := Validate(&s, 2); err != nil {
		t.Fatal(err)
	}
	if s.Start != StartGunicorn || len(s.Writable) != 1 || s.Writable[0] != "data" || s.Exec != "" || s.Sandbox != SandboxStrict {
		t.Fatalf("defaults: %+v", s)
	}
	ok := []func(*rpc.ProjectSettings){
		func(s *rpc.ProjectSettings) { s.Start, s.App = "uvicorn", "main:create_app()" },
		func(s *rpc.ProjectSettings) { s.App = "mysite.wsgi:application" },
		func(s *rpc.ProjectSettings) { s.Start, s.App, s.Args = "command", "", []string{"bot.py", "--live"} },
		func(s *rpc.ProjectSettings) { s.Writable = []string{"media/uploads/", "instance", "media/uploads"} },
		func(s *rpc.ProjectSettings) { s.Writable = []string{} },
	}
	for i, f := range ok {
		s := pySettings()
		f(&s)
		if err := Validate(&s, 2); err != nil {
			t.Errorf("ok %d: %v", i, err)
		}
	}
	bad := map[string]func(*rpc.ProjectSettings){
		"no version":       func(s *rpc.ProjectSettings) { s.Python = "" },
		"old version":      func(s *rpc.ProjectSettings) { s.Python = "3.9" },
		"no folder":        func(s *rpc.ProjectSettings) { s.Dir = "" },
		"folder outside":   func(s *rpc.ProjectSettings) { s.Dir = "/home/x" },
		"bad app":          func(s *rpc.ProjectSettings) { s.App = "app:app; rm -rf /" },
		"app with args":    func(s *rpc.ProjectSettings) { s.App = "app:create(1)" },
		"command, no args": func(s *rpc.ProjectSettings) { s.Start, s.App = "command", "" },
		"unknown start":    func(s *rpc.ProjectSettings) { s.Start = "waitress" },
		"writable escape":  func(s *rpc.ProjectSettings) { s.Writable = []string{"../x"} },
		"writable venv":    func(s *rpc.ProjectSettings) { s.Writable = []string{".venv/lib"} },
		"writable space":   func(s *rpc.ProjectSettings) { s.Writable = []string{"my data"} },
		"workers":          func(s *rpc.ProjectSettings) { s.Workers = 100 },
		"runtime":          func(s *rpc.ProjectSettings) { s.Runtime = "php" },
	}
	for name, f := range bad {
		s := pySettings()
		f(&s)
		if err := Validate(&s, 2); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A Go project keeps nothing of Python.
	g := rpc.ProjectSettings{Name: "api", Exec: "/www/wwwroot/api/server", Port: 8101, Python: "3.13", App: "x:y", Writable: []string{"data"}}
	if err := Validate(&g, 2); err != nil || g.Python != "" || g.App != "" || g.Writable != nil {
		t.Fatalf("go: %+v %v", g, err)
	}
}

func TestRenderPythonUnit(t *testing.T) {
	old := numCPU
	numCPU = func() int { return 2 }
	defer func() { numCPU = old }()
	same := func(p string) string { return p }
	s := pySettings()
	s.Writable = []string{"data", "media"}
	s.Args = []string{"--timeout", "120"}
	if err := Validate(&s, 2); err != nil {
		t.Fatal(err)
	}
	unit := RenderUnit(s, same, "/etc/vpanel/apps/blog.env")
	for _, want := range []string{
		"Description=VPanel Python project blog",
		"ConditionPathExists=/www/wwwroot/blog/.venv/bin/python",
		`ExecStart=/www/wwwroot/blog/.venv/bin/gunicorn --bind 127.0.0.1:8100 --workers 5 --max-requests 1000 --max-requests-jitter 100 --graceful-timeout 20 --forwarded-allow-ips 127.0.0.1 --access-logfile - "--timeout" "120" "app:app"`,
		"ExecReload=/bin/kill -HUP $MAINPID",
		"Environment=PYTHONUNBUFFERED=1",
		"Environment=VIRTUAL_ENV=/www/wwwroot/blog/.venv",
		"Environment=PATH=/www/wwwroot/blog/.venv/bin:/usr/local/bin:/usr/bin:/bin",
		"Environment=HOME=/www/wwwroot/blog/data",
		"ReadOnlyPaths=/www/wwwroot/blog\n",
		"ReadWritePaths=-/www/wwwroot/blog/data\n",
		"ReadWritePaths=-/www/wwwroot/blog/media\n",
		"ProtectSystem=strict",
		"MemoryDenyWriteExecute=yes",
		"User=app-blog",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit lacks %q:\n%s", want, unit)
		}
	}
	if strings.Contains(unit, "ReadWritePaths=/www/wwwroot/blog\n") {
		t.Error("the whole folder must not be writable")
	}
	// uvicorn with a factory, limited memory: fewer workers.
	s.Start, s.App, s.Args, s.MemoryMaxMB = StartUvicorn, "main:create_app()", nil, 200
	unit = RenderUnit(s, same, "/e")
	if !strings.Contains(unit, `ExecStart=/www/wwwroot/blog/.venv/bin/uvicorn --host 127.0.0.1 --port 8100 --workers 1 --proxy-headers --forwarded-allow-ips 127.0.0.1 --no-server-header --factory "main:create_app"`) ||
		strings.Contains(unit, "ExecReload") {
		t.Fatalf("uvicorn:\n%s", unit)
	}
	// A plain command runs on the environment's python; nothing writable gives HOME=/tmp.
	s.Start, s.App, s.Args, s.Writable = StartCommand, "", []string{"bot.py"}, []string{}
	unit = RenderUnit(s, same, "/e")
	if !strings.Contains(unit, `ExecStart=/www/wwwroot/blog/.venv/bin/python "bot.py"`) || !strings.Contains(unit, "Environment=HOME=/tmp") ||
		strings.Contains(unit, "ReadWritePaths=-") {
		t.Fatalf("command:\n%s", unit)
	}
	if Workers(rpc.ProjectSettings{Start: StartGunicorn, Workers: 3}) != 3 {
		t.Fatal("chosen workers")
	}
}

func nodeSettings() rpc.ProjectSettings {
	return rpc.ProjectSettings{Name: "shop", Runtime: "node", Node: "24", Dir: "/www/wwwroot/shop", Port: 8200}
}

func TestValidateNode(t *testing.T) {
	s := nodeSettings()
	s.Python, s.Workers, s.Exec = "3.13", 4, "/www/wwwroot/x"
	if err := Validate(&s, 2); err != nil {
		t.Fatal(err)
	}
	if s.Start != StartScript || s.App != "start" || !s.AllowJIT || s.Python != "" || s.Workers != 0 || s.Exec != "" ||
		len(s.Writable) != 1 || s.Writable[0] != "data" {
		t.Fatalf("defaults: %+v", s)
	}
	for i, f := range []func(*rpc.ProjectSettings){
		func(s *rpc.ProjectSettings) { s.App = "start:prod" },
		func(s *rpc.ProjectSettings) { s.Start, s.Args = "command", []string{"dist/main.js"} },
		func(s *rpc.ProjectSettings) { s.Writable = []string{".next/cache", "uploads"} },
	} {
		s := nodeSettings()
		f(&s)
		if err := Validate(&s, 2); err != nil {
			t.Errorf("ok %d: %v", i, err)
		}
	}
	for name, f := range map[string]func(*rpc.ProjectSettings){
		"no version":       func(s *rpc.ProjectSettings) { s.Node = "" },
		"old version":      func(s *rpc.ProjectSettings) { s.Node = "20" },
		"version path":     func(s *rpc.ProjectSettings) { s.Node = "24/../.." },
		"no folder":        func(s *rpc.ProjectSettings) { s.Dir = "" },
		"folder outside":   func(s *rpc.ProjectSettings) { s.Dir = "/opt/vpanel" },
		"script option":    func(s *rpc.ProjectSettings) { s.App = "--eval" },
		"script shell":     func(s *rpc.ProjectSettings) { s.App = "start; rm" },
		"command, no file": func(s *rpc.ProjectSettings) { s.Start = "command" },
		"unknown start":    func(s *rpc.ProjectSettings) { s.Start = "gunicorn" },
		"shell, nothing":   func(s *rpc.ProjectSettings) { s.Start = "shell" },
		"shell, two lines": func(s *rpc.ProjectSettings) { s.Start, s.Command = "shell", "a\nExecStartPre=/bin/x" },
		"build, two lines": func(s *rpc.ProjectSettings) { s.BuildCmd = "a\nb" },
		"no node, script":  func(s *rpc.ProjectSettings) { s.Node, s.Start = "", "script" },
		"writable modules": func(s *rpc.ProjectSettings) { s.Writable = []string{"node_modules/x"} },
	} {
		s := nodeSettings()
		f(&s)
		if err := Validate(&s, 2); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRenderNodeUnit(t *testing.T) {
	same := func(p string) string { return p }
	s := nodeSettings()
	s.MemoryMaxMB, s.Args = 512, []string{"--port", "8200"}
	s.Writable = []string{"data", ".next/cache"}
	if err := Validate(&s, 2); err != nil {
		t.Fatal(err)
	}
	unit := RenderUnit(s, same, "/etc/vpanel/apps/shop.env")
	for _, want := range []string{
		"Description=VPanel Node.js project shop\n",
		"ConditionPathExists=/opt/vpanel/node/24/bin/node\n",
		"ConditionPathExists=/www/wwwroot/shop/package.json\n",
		`ExecStart=/opt/vpanel/node/24/bin/node --run "start" -- "--port" "8200"` + "\n",
		"Environment=NODE_ENV=production\n",
		"Environment=NODE_OPTIONS=--max-old-space-size=326\n",
		"Environment=PATH=/opt/vpanel/node/24/bin:/usr/local/bin:/usr/bin:/bin\n",
		"Environment=HOME=/www/wwwroot/shop/data\n",
		"KillMode=control-group\n",
		"ReadOnlyPaths=/www/wwwroot/shop\n",
		"ReadWritePaths=-/www/wwwroot/shop/.next/cache\n",
		"ProtectSystem=strict\n",
		"User=app-shop\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit lacks %q:\n%s", want, unit)
		}
	}
	for _, not := range []string{"MemoryDenyWriteExecute", "ReadWritePaths=/www", "PYTHON", "KillMode=mixed"} {
		if strings.Contains(unit, not) {
			t.Errorf("unit has %s", not)
		}
	}
	// The project's own variables come after the panel's and win.
	if strings.Index(unit, "EnvironmentFile=") < strings.Index(unit, "Environment=NODE_OPTIONS") {
		t.Error("the panel's variables override the project's")
	}
	if strings.Contains(RenderEnv(s), "GOMEMLIMIT") {
		t.Error("GOMEMLIMIT for a Node.js project")
	}
	s.Start, s.App, s.Args, s.MemoryMaxMB = StartCommand, "", []string{"server.js"}, 0
	unit = RenderUnit(s, same, "/e")
	if !strings.Contains(unit, `ExecStart=/opt/vpanel/node/24/bin/node "server.js"`+"\n") ||
		strings.Contains(unit, "package.json") || strings.Contains(unit, "NODE_OPTIONS") {
		t.Fatalf("command:\n%s", unit)
	}
}

func TestRenderShellUnit(t *testing.T) {
	same := func(p string) string { return p }
	s := nodeSettings()
	s.Start, s.Command, s.BuildCmd, s.App, s.Args = "shell", ` npx next start -p $PORT --title "100%" `, "npm run build", "x", []string{"y"}
	if err := Validate(&s, 2); err != nil || s.App != "" || len(s.Args) != 0 || s.BuildCmd != "npm run build" {
		t.Fatalf("%+v %v", s, err)
	}
	unit := RenderUnit(s, same, "/e")
	for _, want := range []string{
		`ExecStart=/bin/bash -c "npx next start -p $$PORT --title \"100%%\""` + "\n",
		"Environment=PATH=/opt/vpanel/node/24/bin:/usr/local/bin:/usr/bin:/bin\n",
		"ConditionPathExists=/opt/vpanel/node/24/bin/node\n",
		"ReadOnlyPaths=/www/wwwroot/shop\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit lacks %q:\n%s", want, unit)
		}
	}
	// A program that needs no Node.js.
	s.Node, s.Command = "", "./target/release/shop"
	if err := Validate(&s, 2); err != nil {
		t.Fatal(err)
	}
	unit = RenderUnit(s, same, "/e")
	if strings.Contains(unit, "/opt/vpanel/node") || !strings.Contains(unit, "ConditionPathExists=/www/wwwroot/shop\n") ||
		!strings.Contains(unit, `ExecStart=/bin/bash -c "./target/release/shop"`) {
		t.Fatalf("no Node.js:\n%s", unit)
	}
}
