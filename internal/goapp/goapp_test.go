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
	"time"

	"vpanel/internal/execx"
	"vpanel/internal/rpc"
)

func settings() rpc.ProjectSettings {
	return rpc.ProjectSettings{Name: "shop-api", Port: 8081}
}

func TestValidate(t *testing.T) {
	s := settings()
	if err := Validate(&s, 2); err != nil {
		t.Fatal(err)
	}
	if s.Sandbox != SandboxStrict || s.Args == nil || s.Env == nil {
		t.Fatalf("defaults not applied: %+v", s)
	}
	bad := map[string]func(*rpc.ProjectSettings){
		"upper-case name":       func(s *rpc.ProjectSettings) { s.Name = "Shop" },
		"name with slash":       func(s *rpc.ProjectSettings) { s.Name = "a/../b" },
		"name too long":         func(s *rpc.ProjectSettings) { s.Name = "a" + strings.Repeat("b", 28) },
		"unit-breaking name":    func(s *rpc.ProjectSettings) { s.Name = "x.service" },
		"privileged port":       func(s *rpc.ProjectSettings) { s.Port = 80 },
		"port out of range":     func(s *rpc.ProjectSettings) { s.Port = 70000 },
		"empty argument":        func(s *rpc.ProjectSettings) { s.Args = []string{""} },
		"newline in argument":   func(s *rpc.ProjectSettings) { s.Args = []string{"a\nExecStartPre=/bin/sh"} },
		"lower-case env key":    func(s *rpc.ProjectSettings) { s.Env = []rpc.EnvVar{{Key: "path", Value: "x"}} },
		"env key with equals":   func(s *rpc.ProjectSettings) { s.Env = []rpc.EnvVar{{Key: "A=B", Value: "x"}} },
		"reserved PORT":         func(s *rpc.ProjectSettings) { s.Env = []rpc.EnvVar{{Key: "PORT", Value: "1"}} },
		"reserved GOMEMLIMIT":   func(s *rpc.ProjectSettings) { s.Env = []rpc.EnvVar{{Key: "GOMEMLIMIT", Value: "1"}} },
		"duplicate env key":     func(s *rpc.ProjectSettings) { s.Env = []rpc.EnvVar{{Key: "A", Value: "1"}, {Key: "A", Value: "2"}} },
		"newline in env value":  func(s *rpc.ProjectSettings) { s.Env = []rpc.EnvVar{{Key: "A", Value: "1\nB=2"}} },
		"unknown sandbox":       func(s *rpc.ProjectSettings) { s.Sandbox = "none" },
		"absolute exec path":    func(s *rpc.ProjectSettings) { s.Exec = "/bin/sh" },
		"exec path with ..":     func(s *rpc.ProjectSettings) { s.Exec = "../../bin/sh" },
		"exec with a space":     func(s *rpc.ProjectSettings) { s.Exec = "my app" },
		"reserved exec name":    func(s *rpc.ProjectSettings) { s.Exec = ".vpanel-app" },
		"nested writable dir":   func(s *rpc.ProjectSettings) { s.Writable = []string{"storage/logs"} },
		"writable ..":           func(s *rpc.ProjectSettings) { s.Writable = []string{".."} },
		"writable reserved":     func(s *rpc.ProjectSettings) { s.Writable = []string{".vpanel-x"} },
		"duplicate writable":    func(s *rpc.ProjectSettings) { s.Writable = []string{"upload", "upload"} },
		"tiny memory limit":     func(s *rpc.ProjectSettings) { s.MemoryMaxMB = 4 },
		"cpu above the machine": func(s *rpc.ProjectSettings) { s.CPUQuotaPct = 300 },
	}
	for name, mutate := range bad {
		s := settings()
		mutate(&s)
		if err := Validate(&s, 2); err == nil {
			t.Errorf("%s: accepted", name)
		}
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
		Name: "shop-api", Port: 8081, Sandbox: SandboxStrict, MemoryMaxMB: 200, CPUQuotaPct: 150,
		Args: []string{"--config", "/etc/x y.toml", "100%"},
		Env:  []rpc.EnvVar{{Key: "DB_DSN", Value: `user:p"w@/db`}},
	}
	if err := Validate(&s, 4); err != nil {
		t.Fatal(err)
	}
	unit := RenderUnit(s, "/srv/apps/shop-api")
	for _, want := range []string{
		"User=app-shop-api\n",
		"Group=app-shop-api\n",
		"WorkingDirectory=/srv/apps/shop-api/data\n",
		`ExecStart=/srv/apps/shop-api/current/.vpanel-app "--config" "/etc/x y.toml" "100%%"` + "\n",
		"EnvironmentFile=/srv/apps/shop-api/env\n",
		"ConditionPathExists=/srv/apps/shop-api/current/.vpanel-app\n",
		"Restart=always\n",
		"StartLimitIntervalSec=0\n",
		"WantedBy=multi-user.target\n",
		"MemoryHigh=170M\n",
		"MemoryMax=200M\n",
		"CPUQuota=150%\n",
		"NoNewPrivileges=yes\n",
		"CapabilityBoundingSet=\n",
		"ProtectSystem=strict\n",
		"ReadWritePaths=/srv/apps/shop-api/data\n",
		"MemoryDenyWriteExecute=yes\n",
		"SystemCallFilter=@system-service\n",
		"SystemCallErrorNumber=EPERM\n",
		"AF_NETLINK",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit is missing %q", strings.TrimSpace(want))
		}
	}
	// Go raises its own file limit at start; filtering @resources breaks that.
	if strings.Contains(unit, "~@resources") || strings.Contains(unit, "User=root") {
		t.Error("unit contains a directive it must not")
	}
	// Every ExecStart argument stays on the ExecStart line.
	if n := strings.Count(unit, "ExecStart"); n != 1 {
		t.Errorf("%d ExecStart lines", n)
	}

	env := RenderEnv(s)
	for _, want := range []string{"PORT=8081\n", "GOMEMLIMIT=153MiB\n", `DB_DSN="user:p\"w@/db"` + "\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("env file is missing %q in:\n%s", strings.TrimSpace(want), env)
		}
	}

	// Looser profiles drop restrictions, never the basics.
	s.Sandbox, s.AllowJIT = SandboxCompat, true
	compat := RenderUnit(s, "/srv/apps/shop-api")
	if !strings.Contains(compat, "NoNewPrivileges=yes") || strings.Contains(compat, "ProtectSystem") || strings.Contains(compat, "SystemCallFilter") {
		t.Errorf("compat profile:\n%s", compat)
	}
	s.Sandbox = SandboxStrict
	if strings.Contains(RenderUnit(s, "/x"), "MemoryDenyWriteExecute") {
		t.Error("AllowJIT did not lift MemoryDenyWriteExecute")
	}
	s.Sandbox, s.MemoryMaxMB, s.CPUQuotaPct = SandboxStandard, 0, 0
	std := RenderUnit(s, "/x")
	if !strings.Contains(std, "ProtectSystem=full") || strings.Contains(std, "MemoryMax") || strings.Contains(std, "CPUQuota") {
		t.Errorf("standard profile without limits:\n%s", std)
	}
	if strings.Contains(RenderEnv(s), "GOMEMLIMIT") {
		t.Error("GOMEMLIMIT set although there is no memory limit")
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

func TestUploadReleasesAndRollback(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink("x", filepath.Join(root, "probe")); err != nil {
		t.Skip("symlinks are not available here: ", err)
	}
	ctx := context.Background()
	m := NewManager(execx.New(), filepath.Join(root, "apps"), "amd64", true)
	clock := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return clock }

	s := settings()
	if err := Validate(&s, 2); err != nil {
		t.Fatal(err)
	}
	if err := m.Create(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err := m.Create(ctx, s); err == nil {
		t.Fatal("creating the same project twice succeeded")
	}
	if st := m.Status(ctx, s.Name, s.Port); st.State != "no_binary" {
		t.Fatalf("fresh project state: %+v", st)
	}
	if err := m.Action(ctx, s.Name, "start"); err == nil {
		t.Fatal("start without a binary succeeded")
	}
	if b, _ := os.ReadFile(filepath.Join(m.Dir(s.Name), "env")); !strings.Contains(string(b), "PORT=8081") {
		t.Fatalf("env file: %q", b)
	}

	// Things that are not a Linux binary for this machine are refused.
	for name, data := range map[string][]byte{
		"a shell script":   []byte("#!/bin/sh\necho hi\n"),
		"an empty file":    nil,
		"an arm64 binary":  fakeELF(elf.EM_AARCH64, ""),
		"a Windows binary": append([]byte("MZ"), make([]byte, 100)...),
	} {
		if _, _, err := m.Upload(ctx, s, bytes.NewReader(data)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if rels := m.Releases(s.Name); len(rels) != 0 {
		t.Fatalf("rejected uploads left releases behind: %+v", rels)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(m.Dir(s.Name), "releases", ".upload-*")); len(leftovers) != 0 {
		t.Fatalf("temporary upload files left behind: %v", leftovers)
	}

	first, _, err := m.Upload(ctx, s, bytes.NewReader(fakeELF(elf.EM_X86_64, "v1")))
	if err != nil || first.ID != "20261206-100000" || !first.Current || first.Size != 66 || len(first.SHA256) != 64 {
		t.Fatalf("first upload: %+v %v", first, err)
	}
	// A second upload in the same second still gets its own release.
	second, _, err := m.Upload(ctx, s, bytes.NewReader(fakeELF(elf.EM_X86_64, "v2!")))
	if err != nil || second.ID != "20261206-100000-1" {
		t.Fatalf("second upload: %+v %v", second, err)
	}
	rels := m.Releases(s.Name)
	if len(rels) != 2 || rels[0].ID != second.ID || !rels[0].Current || rels[1].Current || rels[1].SHA256 != first.SHA256 {
		t.Fatalf("releases: %+v", rels)
	}
	if got, _ := os.ReadFile(filepath.Join(m.Dir(s.Name), "current", "app")); !bytes.HasSuffix(got, []byte("v2!")) {
		t.Fatal("current does not point at the newest binary")
	}

	// Roll back.
	if _, err := m.Activate(ctx, s, first.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(m.Dir(s.Name), "current", "app")); !bytes.HasSuffix(got, []byte("v1")) {
		t.Fatal("rollback did not switch the binary")
	}
	for _, bad := range []string{"../../etc", "20261206-999999", "", "current"} {
		if _, err := m.Activate(ctx, s, bad); err == nil {
			t.Errorf("Activate(%q) succeeded", bad)
		}
	}

	// Old releases are pruned, but never the one in use.
	for i := 1; i <= keepReleases+3; i++ {
		clock = clock.Add(time.Minute)
		if _, _, err := m.Upload(ctx, s, bytes.NewReader(fakeELF(elf.EM_X86_64, "more"))); err != nil {
			t.Fatal(err)
		}
	}
	rels = m.Releases(s.Name)
	if len(rels) != keepReleases+1 || !rels[0].Current {
		t.Fatalf("after pruning: %d releases, newest current=%v", len(rels), rels[0].Current)
	}
	if _, err := m.Activate(ctx, s, rels[len(rels)-1].ID); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Minute)
	m.Upload(ctx, s, bytes.NewReader(fakeELF(elf.EM_X86_64, "x")))

	// Delete removes everything, and only this project.
	other := settings()
	other.Name, other.Port = "blog", 8082
	Validate(&other, 2)
	if err := m.Create(ctx, other); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(ctx, s.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.Dir(s.Name)); !os.IsNotExist(err) {
		t.Fatal("project directory survived Delete")
	}
	if _, err := os.Stat(m.Dir(other.Name)); err != nil {
		t.Fatal("Delete removed another project")
	}
	for _, bad := range []string{"", "..", "../blog", "/", "blog/.."} {
		if err := m.Delete(ctx, bad); err == nil {
			t.Errorf("Delete(%q) succeeded", bad)
		}
	}
	if _, err := os.Stat(m.Dir(other.Name)); err != nil {
		t.Fatal("a malformed Delete removed a project")
	}
}
