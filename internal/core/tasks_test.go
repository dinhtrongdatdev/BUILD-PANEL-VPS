package core

import (
	"context"
	"net/http"
	"net/http/httptest"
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
	for i := 0; i < 300; i++ {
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
	} {
		_, err := call[rpc.TaskSettings, rpc.Task](h, rpc.MTasksCreate, m, &s)
		wantCode(t, err, 400, "invalid")
	}
	// Fields of other kinds are dropped.
	task, err := call[rpc.TaskSettings, rpc.Task](h, rpc.MTasksCreate, m, &rpc.TaskSettings{Name: "Dọn log", Kind: rpc.TaskBuiltin,
		Action: rpc.TaskCleanFiles, Target: "/www/wwwroot/site/logs/", Days: 7, Pattern: "*.log", Command: "id", URL: "http://x", Schedule: daily})
	if err != nil || task.Command != "" || task.URL != "" || task.Target != "/www/wwwroot/site/logs" {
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
	m, _, _ := h.signIn()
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
	if _, err := h.core.tasksUpdate(ctx, nil, &task.TaskSettings); err != nil {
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
