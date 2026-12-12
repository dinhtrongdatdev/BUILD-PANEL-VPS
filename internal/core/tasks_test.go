package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vpanel/internal/rpc"
	"vpanel/internal/schedule"
)

// waitRun waits for a run to leave the running state.
// Both call the core directly: the clock jumps further than a session's
// idle limit in these tests.
func (h *harness) waitRun(_ rpc.Meta, task, run int64) *rpc.TaskRunLog {
	h.t.Helper()
	for i := 0; i < 3000; i++ {
		l, err := h.core.tasksRunLog(context.Background(), nil, &rpc.TaskRunReq{ID: task, Run: run})
		if err != nil {
			h.t.Fatal(err)
		}
		if l.Run.State != rpc.RunRunning {
			return l
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.t.Fatal("run did not finish")
	return nil
}

func (h *harness) task(_ rpc.Meta, id int64) *rpc.TaskDetail {
	h.t.Helper()
	d, err := h.core.tasksGet(context.Background(), nil, &rpc.TaskIDReq{ID: id})
	if err != nil {
		h.t.Fatal(err)
	}
	return d
}

func TestTaskMethodsNeedASession(t *testing.T) {
	h := newHarness(t)
	for _, name := range []string{rpc.MTasksList, rpc.MTasksGet, rpc.MTasksCreate, rpc.MTasksUpdate, rpc.MTasksDelete,
		rpc.MTasksToggle, rpc.MTasksRun, rpc.MTasksRunLog, rpc.MTasksPreview} {
		_, err := call[rpc.Empty, rpc.Empty](h, name, rpc.Meta{ClientIP: adminIP}, &rpc.Empty{})
		wantCode(t, err, 401, "unauthorized")
	}
}

func TestShellTaskNeedsElevationAndRuns(t *testing.T) {
	h := newHarness(t)
	m, secret, _ := h.signIn()
	shell := &rpc.TaskSettings{Name: "Dọn cache", Kind: rpc.TaskShell, Enabled: true,
		Command: "rm -rf /tmp/cache\r\n", Schedule: schedule.Spec{Type: schedule.Daily, Hour: 3}}
	_, err := call[rpc.TaskSettings, rpc.Task](h, rpc.MTasksCreate, m, shell)
	wantCode(t, err, 403, "elevation_required")

	if _, err := call[rpc.CodeReq, rpc.ElevateResp](h, rpc.MAuthElevate, m, &rpc.CodeReq{Code: h.code(secret)}); err != nil {
		t.Fatal(err)
	}
	task, err := call[rpc.TaskSettings, rpc.Task](h, rpc.MTasksCreate, m, shell)
	if err != nil {
		t.Fatal(err)
	}
	sched, _ := schedule.Compile(shell.Schedule)
	want := sched.Next(h.now).Unix()
	if task.Command != "rm -rf /tmp/cache" || task.NextRun != want || task.TimeoutSec != shellTimeoutDef || task.Describe != "Lúc 03:00 mỗi ngày" {
		t.Fatalf("created: %+v", task)
	}
	var detail string
	h.db.QueryRow("SELECT detail FROM audit WHERE action = 'task.create'").Scan(&detail)
	if !strings.Contains(detail, "rm -rf /tmp/cache") {
		t.Fatalf("audit does not name the command: %q", detail)
	}

	r, err := call[rpc.TaskIDReq, rpc.TaskRunResp](h, rpc.MTasksRun, m, &rpc.TaskIDReq{ID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	l := h.waitRun(m, task.ID, r.Run.ID)
	if l.Run.State != rpc.RunOK || l.Run.Trigger != "manual" || !strings.Contains(l.Log, "rm -rf /tmp/cache") {
		t.Fatalf("run: %+v", l)
	}
	if d := h.task(m, task.ID); d.Task.LastState != rpc.RunOK || d.Task.LastOK == 0 || len(d.Runs) != 1 {
		t.Fatalf("after run: %+v", d)
	}

	// Disabled: no next run. Enabled again: the next one from now.
	tg, err := call[rpc.TaskToggleReq, rpc.Task](h, rpc.MTasksToggle, m, &rpc.TaskToggleReq{ID: task.ID})
	if err != nil || tg.Enabled || tg.NextRun != 0 {
		t.Fatalf("toggle off: %+v %v", tg, err)
	}
	tg, err = call[rpc.TaskToggleReq, rpc.Task](h, rpc.MTasksToggle, m, &rpc.TaskToggleReq{ID: task.ID, Enabled: true})
	if err != nil || !tg.Enabled || tg.NextRun != want {
		t.Fatalf("toggle on: %+v %v", tg, err)
	}

	if _, err := call[rpc.TaskIDReq, rpc.Empty](h, rpc.MTasksDelete, m, &rpc.TaskIDReq{ID: task.ID}); err != nil {
		t.Fatal(err)
	}
	var runs int
	h.db.QueryRow("SELECT COUNT(*) FROM task_runs").Scan(&runs)
	if runs != 0 {
		t.Fatal("runs outlived their task")
	}
	_, err = call[rpc.TaskIDReq, rpc.TaskDetail](h, rpc.MTasksGet, m, &rpc.TaskIDReq{ID: task.ID})
	wantCode(t, err, 404, "not_found")
}

func TestTaskValidation(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()
	daily := schedule.Spec{Type: schedule.Daily, Hour: 1}
	for _, s := range []rpc.TaskSettings{
		{Name: "", Kind: rpc.TaskURL, URL: "https://example.com", Schedule: daily},
		{Name: "x", Kind: "python", Schedule: daily},
		{Name: "x", Kind: rpc.TaskURL, URL: "ftp://example.com", Schedule: daily},
		{Name: "x", Kind: rpc.TaskURL, URL: "https://example.com", Method: "DELETE", Schedule: daily},
		{Name: "x", Kind: rpc.TaskURL, URL: "https://example.com", TimeoutSec: 9999, Schedule: daily},
		{Name: "x", Kind: rpc.TaskURL, URL: "https://example.com", Schedule: schedule.Spec{Type: schedule.Minutes, Every: 7}},
		{Name: "x", Kind: rpc.TaskBuiltin, Action: rpc.TaskServiceRestart, Target: "sshd", Schedule: daily},
		{Name: "x", Kind: rpc.TaskBuiltin, Action: rpc.TaskProjectRestart, Target: "nope", Schedule: daily},
		{Name: "x", Kind: rpc.TaskBuiltin, Action: rpc.TaskCleanFiles, Target: "/etc", Days: 7, Schedule: daily},
		{Name: "x", Kind: rpc.TaskBuiltin, Action: rpc.TaskCleanFiles, Target: "/www/wwwroot", Days: 7, Schedule: daily},
		{Name: "x", Kind: rpc.TaskBuiltin, Action: rpc.TaskCleanFiles, Target: "/www/wwwroot/a", Days: 0, Schedule: daily},
		{Name: "x", Kind: rpc.TaskBuiltin, Action: rpc.TaskCleanFiles, Target: "/www/wwwroot/a", Days: 7, Pattern: "a/*.log", Schedule: daily},
		{Name: "x", Kind: rpc.TaskBuiltin, Action: rpc.TaskCleanFiles, Target: "/www/wwwroot/a", Days: 7, Pattern: "*.log, [bad", Schedule: daily},
	} {
		_, err := call[rpc.TaskSettings, rpc.Task](h, rpc.MTasksCreate, m, &s)
		wantCode(t, err, 400, "invalid")
	}
	// Fields of other kinds are dropped.
	task, err := call[rpc.TaskSettings, rpc.Task](h, rpc.MTasksCreate, m, &rpc.TaskSettings{Name: "Dọn log", Kind: rpc.TaskBuiltin,
		Action: rpc.TaskCleanFiles, Target: "/www/wwwroot/site/logs/", Days: 7, Pattern: " *.log ,*.tmp,, *.gz", Command: "id", URL: "http://x", Schedule: daily})
	if err != nil || task.Command != "" || task.URL != "" || task.Target != "/www/wwwroot/site/logs" || task.Pattern != "*.log, *.tmp, *.gz" {
		t.Fatalf("%+v %v", task, err)
	}

	p, err := call[rpc.TaskPreviewReq, rpc.TaskPreviewResp](h, rpc.MTasksPreview, m, &rpc.TaskPreviewReq{Schedule: schedule.Spec{Type: schedule.Cron, Expr: "0 3 * * 1"}})
	if err != nil || len(p.Next) != 5 || !strings.HasPrefix(p.Next[0], "Thứ 2, ") || p.Timezone == "" {
		t.Fatalf("preview: %+v %v", p, err)
	}
}

func TestURLTaskScheduleCatchupAndOverlap(t *testing.T) {
	h := newHarness(t)
	release := make(chan struct{})
	var block atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusBadRequest)
		}
		if block.Load() {
			<-release
		}
		if r.URL.Path == "/fail" {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		w.Write([]byte("cron ok"))
	}))
	defer srv.Close()

	y, mo, dd := h.now.Date()
	day := func(d, hour, min, sec int) time.Time { return time.Date(y, mo, dd+d, hour, min, sec, 0, time.Local) }
	h.now = day(1, 10, 7, 0)
	m, secret, _ := h.signIn()
	// The test server is on 127.0.0.1: reaching it needs the 2FA re-check.
	if _, err := call[rpc.CodeReq, rpc.ElevateResp](h, rpc.MAuthElevate, m, &rpc.CodeReq{Code: h.code(secret)}); err != nil {
		t.Fatal(err)
	}
	task, err := call[rpc.TaskSettings, rpc.Task](h, rpc.MTasksCreate, m, &rpc.TaskSettings{Name: "Ping", Kind: rpc.TaskURL,
		Enabled: true, URL: srv.URL + "/cron", Method: "post", Schedule: schedule.Spec{Type: schedule.Minutes, Every: 15}})
	if err != nil {
		t.Fatal(err)
	}
	if task.NextRun != day(1, 10, 15, 0).Unix() || task.Method != "POST" {
		t.Fatalf("%+v", task)
	}
	ctx := context.Background()

	// Not due yet.
	h.core.dueTasks(ctx)
	if d := h.task(m, task.ID); len(d.Runs) != 0 {
		t.Fatal("ran early")
	}
	// Due: runs once, next run moves on.
	h.now = day(1, 10, 15, 20)
	h.core.dueTasks(ctx)
	d := h.task(m, task.ID)
	if len(d.Runs) != 1 || d.Runs[0].Trigger != "schedule" || d.Task.NextRun != day(1, 10, 30, 0).Unix() {
		t.Fatalf("%+v", d)
	}
	l := h.waitRun(m, task.ID, d.Runs[0].ID)
	if l.Run.State != rpc.RunOK || !strings.Contains(l.Log, "cron ok") || !strings.Contains(l.Log, "HTTP 200") {
		t.Fatalf("%+v", l)
	}

	// The panel was down for a day: one catch-up run, not ninety-six.
	h.now = day(2, 10, 31, 0)
	block.Store(true)
	h.core.dueTasks(ctx)
	h.core.dueTasks(ctx)
	d = h.task(m, task.ID)
	if len(d.Runs) != 1+1 || d.Runs[0].Trigger != "catchup" || d.Task.NextRun != day(2, 10, 45, 0).Unix() {
		t.Fatalf("%+v", d)
	}
	// Due again while that run hangs: skipped, not stacked.
	h.now = day(2, 10, 45, 5)
	h.core.dueTasks(ctx)
	_, err = h.core.tasksRun(ctx, nil, &rpc.TaskIDReq{ID: task.ID})
	wantCode(t, err, 409, "busy")
	d = h.task(m, task.ID)
	if len(d.Runs) != 3 || d.Runs[0].State != rpc.RunSkipped || !d.Task.Running {
		t.Fatalf("%+v", d)
	}
	close(release)
	block.Store(false)
	h.waitRun(m, task.ID, d.Runs[1].ID)

	// A failing endpoint fails the run and says why.
	task.URL = srv.URL + "/fail"
	if _, err := h.core.tasksUpdate(ctx, elevatedCall, &task.TaskSettings); err != nil {
		t.Fatal(err)
	}
	r, err := h.core.tasksRun(ctx, nil, &rpc.TaskIDReq{ID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	l = h.waitRun(m, task.ID, r.Run.ID)
	if l.Run.State != rpc.RunFailed || !strings.Contains(l.Run.Error, "500") || !strings.Contains(l.Log, "boom") {
		t.Fatalf("%+v", l)
	}
	if d := h.task(m, task.ID); d.Task.LastState != rpc.RunFailed || d.Task.LastError == "" {
		t.Fatalf("%+v", d.Task)
	}
}

func TestRunsLeftRunningAreSettledAtStart(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()
	task, err := call[rpc.TaskSettings, rpc.Task](h, rpc.MTasksCreate, m, &rpc.TaskSettings{Name: "Ping", Kind: rpc.TaskURL,
		URL: "https://example.com", Schedule: schedule.Spec{Type: schedule.Daily}})
	if err != nil {
		t.Fatal(err)
	}
	res, _ := h.db.Exec("INSERT INTO task_runs(task_id, started, state, trigger) VALUES(?, ?, 'running', 'schedule')", task.ID, h.now.Unix())
	run, _ := res.LastInsertId()
	h.core.reconcileRuns(context.Background())
	l := h.waitRun(m, task.ID, run)
	if l.Run.State != rpc.RunFailed || !strings.Contains(l.Run.Error, "khởi động lại") {
		t.Fatalf("%+v", l)
	}
}

// elevatedCall stands for a session that has just passed the 2FA re-check,
// for tests that call the core directly.
var elevatedCall = &rpc.Call{Session: &rpc.Session{Username: "admin", Stage: rpc.StageFull, Elevated: true}}

func TestClassifyAddr(t *testing.T) {
	for in, want := range map[string]addrClass{
		"8.8.8.8":                addrPublic,
		"2606:4700:4700::1111":   addrPublic,
		"127.0.0.1":              addrLocal,
		"::1":                    addrLocal,
		"10.1.2.3":               addrLocal,
		"172.16.0.1":             addrLocal,
		"192.168.1.1":            addrLocal,
		"100.64.0.1":             addrLocal,
		"fd12::1":                addrLocal,
		"::ffff:127.0.0.1":       addrLocal,
		"169.254.169.254":        addrBlocked,
		"::ffff:169.254.169.254": addrBlocked,
		"64:ff9b::a9fe:a9fe":     addrBlocked, // 169.254.169.254 through NAT64
		"fe80::1":                addrBlocked,
		"fd00:ec2::254":          addrBlocked,
		"100.100.100.200":        addrBlocked,
		"0.0.0.0":                addrBlocked,
		"0.1.2.3":                addrBlocked,
		"::":                     addrBlocked,
		"224.0.0.1":              addrBlocked,
		"255.255.255.255":        addrBlocked,
	} {
		if got := classifyAddr(netip.MustParseAddr(in)); got != want {
			t.Errorf("%s: %d, want %d", in, got, want)
		}
	}
}

func TestURLTaskAddresses(t *testing.T) {
	h := newHarness(t)
	m, secret, _ := h.signIn()
	daily := schedule.Spec{Type: schedule.Daily, Hour: 1}
	mk := func(u string, allow bool) *rpc.TaskSettings {
		return &rpc.TaskSettings{Name: "x", Kind: rpc.TaskURL, URL: u, AllowLocal: allow, Schedule: daily}
	}

	// Never, 2FA or not.
	for _, u := range []string{"http://169.254.169.254/latest/meta-data/", "http://[::ffff:169.254.169.254]/",
		"http://[fd00:ec2::254]/", "http://0.0.0.0:8080/"} {
		_, err := call[rpc.TaskSettings, rpc.Task](h, rpc.MTasksCreate, m, mk(u, true))
		wantCode(t, err, 400, "invalid")
	}
	// This machine and private networks: only with the 2FA re-check.
	for _, u := range []string{"http://127.0.0.1:8080/", "http://localhost/cron", "http://app.localhost/", "http://10.0.0.5/", "http://[::1]/"} {
		_, err := call[rpc.TaskSettings, rpc.Task](h, rpc.MTasksCreate, m, mk(u, true))
		wantCode(t, err, 403, "elevation_required")
	}
	// The caller cannot grant itself access.
	pub, err := call[rpc.TaskSettings, rpc.Task](h, rpc.MTasksCreate, m, mk("https://example.com/cron", true))
	if err != nil || pub.AllowLocal {
		t.Fatalf("%+v %v", pub, err)
	}

	if _, err := call[rpc.CodeReq, rpc.ElevateResp](h, rpc.MAuthElevate, m, &rpc.CodeReq{Code: h.code(secret)}); err != nil {
		t.Fatal(err)
	}
	loc, err := call[rpc.TaskSettings, rpc.Task](h, rpc.MTasksCreate, m, mk("http://127.0.0.1:8080/", false))
	if err != nil || !loc.AllowLocal {
		t.Fatalf("%+v %v", loc, err)
	}
	var detail string
	h.db.QueryRow("SELECT detail FROM audit WHERE action = 'task.create' ORDER BY id DESC LIMIT 1").Scan(&detail)
	if !strings.Contains(detail, "nội bộ") {
		t.Fatalf("audit: %q", detail)
	}

	ctx := context.Background()
	plain := &rpc.Call{Session: &rpc.Session{Username: "admin", Stage: rpc.StageFull}}
	// Renaming without 2FA keeps what the unchanged URL was granted...
	s := loc.TaskSettings
	s.Name = "đổi tên"
	got, err := h.core.tasksUpdate(ctx, plain, &s)
	if err != nil || !got.AllowLocal {
		t.Fatalf("%+v %v", got, err)
	}
	// ...a new local URL needs it again, and a public one loses the grant.
	s.URL = "http://127.0.0.1:9090/"
	_, err = h.core.tasksUpdate(ctx, plain, &s)
	wantCode(t, err, 403, "elevation_required")
	s.URL = "https://example.org/"
	if got, err = h.core.tasksUpdate(ctx, plain, &s); err != nil || got.AllowLocal {
		t.Fatalf("%+v %v", got, err)
	}
	// Toggling keeps the grant.
	if tg, err := h.core.tasksToggle(ctx, plain, &rpc.TaskToggleReq{ID: pub.ID}); err != nil || tg.AllowLocal {
		t.Fatalf("%+v %v", tg, err)
	}
}

// The check that counts is made when connecting: a name, a DNS answer or a
// redirect that leads to a local address is refused without the grant.
func TestURLTaskDialGuard(t *testing.T) {
	h := newHarness(t)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	_, port, _ := strings.Cut(strings.TrimPrefix(srv.URL, "http://"), ":")
	ctx := context.Background()

	run := func(u string, allow bool) error {
		t.Helper()
		_, err := h.core.execURL(ctx, rpc.Task{TaskSettings: rpc.TaskSettings{Kind: rpc.TaskURL, URL: u, Method: http.MethodGet,
			TimeoutSec: 5, AllowLocal: allow}})
		return err
	}
	if err := run("http://localhost:"+port+"/", false); err == nil || !strings.Contains(err.Error(), "2FA") {
		t.Fatalf("local name without the grant: %v", err)
	}
	if err := run(srv.URL+"/", false); err == nil || !strings.Contains(err.Error(), "2FA") {
		t.Fatalf("local address without the grant: %v", err)
	}
	if hits != 0 {
		t.Fatal("the request was sent")
	}
	if err := run(srv.URL+"/", true); err != nil || hits != 1 {
		t.Fatalf("with the grant: %v (hits %d)", err, hits)
	}
	if err := run("http://169.254.169.254/", true); err == nil || !strings.Contains(err.Error(), "metadata") {
		t.Fatalf("metadata: %v", err)
	}
}

func TestCapLog(t *testing.T) {
	name := filepath.Join(t.TempDir(), "run.log")
	big := strings.Repeat("x", 3000) + "END"
	if err := os.WriteFile(name, []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	capLog(name, 4000) // under the limit: untouched
	if b, _ := os.ReadFile(name); string(b) != big {
		t.Fatal("cut below the limit")
	}
	big = strings.Repeat("y", maxTaskLog*2) + "END"
	os.WriteFile(name, []byte(big), 0o600)
	capLog(name, maxTaskLog)
	b, _ := os.ReadFile(name)
	if len(b) > maxTaskLog+100 || !strings.HasSuffix(string(b), "END") || !strings.HasPrefix(string(b), "… (bớt phần đầu)") {
		t.Fatalf("cut to %d bytes: %q…", len(b), b[:40])
	}
	// The writer keeps appending at the new end.
	f, _ := os.OpenFile(name, os.O_WRONLY|os.O_APPEND, 0)
	f.WriteString("+more")
	f.Close()
	if b, _ := os.ReadFile(name); !strings.HasSuffix(string(b), "END+more") {
		t.Fatal("append after cut")
	}
}

// A shell task runs as root, www-data or a project's account. Starting a
// root one (by hand, or by turning its schedule back on) needs the 2FA
// re-check: what its command runs may have changed since it was saved.
func TestShellTaskRunAs(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if _, err := h.db.Exec(`INSERT INTO projects(name, settings, created_at) VALUES('shop', '{"name":"shop"}', 1)`); err != nil {
		t.Fatal(err)
	}
	plain := &rpc.Call{Session: &rpc.Session{Username: "admin", Stage: rpc.StageFull}}
	daily := schedule.Spec{Type: schedule.Daily, Hour: 3}

	bad := &rpc.TaskSettings{Name: "x", Kind: rpc.TaskShell, Command: "true", RunAs: "nobody", Schedule: daily}
	if _, err := h.core.tasksCreate(ctx, elevatedCall, bad); err == nil {
		t.Fatal("a shell task ran as an account outside the list")
	}

	app, err := h.core.tasksCreate(ctx, elevatedCall, &rpc.TaskSettings{Name: "app", Kind: rpc.TaskShell,
		Command: "php artisan schedule:run", RunAs: "app-shop", Schedule: daily})
	if err != nil {
		t.Fatal(err)
	}
	if app.RunAs != "app-shop" {
		t.Fatalf("run_as: %q", app.RunAs)
	}
	if _, err := h.core.tasksRun(ctx, plain, &rpc.TaskIDReq{ID: app.ID}); err != nil {
		t.Fatalf("a task run as a project's account needs no 2FA: %v", err)
	}

	// Saved before the field existed: empty, which is root.
	root, err := h.core.tasksCreate(ctx, elevatedCall, &rpc.TaskSettings{Name: "root", Kind: rpc.TaskShell,
		Command: "bash /www/wwwroot/shop/backup.sh", Schedule: daily})
	if err != nil {
		t.Fatal(err)
	}
	if root.RunAs != "root" {
		t.Fatalf("an empty run_as is not root: %q", root.RunAs)
	}
	var detail string
	h.db.QueryRow("SELECT detail FROM audit WHERE action = 'task.create' AND target = 'root'").Scan(&detail)
	if !strings.Contains(detail, "chạy bằng root") {
		t.Fatalf("audit does not say who runs it: %q", detail)
	}
	_, err = h.core.tasksRun(ctx, plain, &rpc.TaskIDReq{ID: root.ID})
	wantCode(t, err, 403, "elevation_required")
	if _, err := h.core.tasksToggle(ctx, plain, &rpc.TaskToggleReq{ID: root.ID}); err != nil {
		t.Fatalf("turning a root task off needs no 2FA: %v", err)
	}
	_, err = h.core.tasksToggle(ctx, plain, &rpc.TaskToggleReq{ID: root.ID, Enabled: true})
	wantCode(t, err, 403, "elevation_required")
	if _, err := h.core.tasksToggle(ctx, elevatedCall, &rpc.TaskToggleReq{ID: root.ID, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.core.tasksRun(ctx, elevatedCall, &rpc.TaskIDReq{ID: root.ID}); err != nil {
		t.Fatal(err)
	}

	// Other kinds carry no account.
	u, err := h.core.tasksCreate(ctx, elevatedCall, &rpc.TaskSettings{Name: "url", Kind: rpc.TaskURL,
		URL: "https://example.com/", RunAs: "root", Schedule: daily})
	if err != nil || u.RunAs != "" {
		t.Fatalf("url task: %+v %v", u, err)
	}
}
