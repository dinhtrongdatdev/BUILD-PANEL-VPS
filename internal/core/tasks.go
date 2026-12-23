package core

// Scheduled tasks (cron). One loop in the core decides what is due; each run
// is recorded in task_runs with the tail of its output. Shell commands run
// as root in a transient systemd unit of their own, so a panel restart or
// update does not cut them short: the core follows the unit, and after a
// restart picks up the runs it was following.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"vpanel/internal/files"
	"vpanel/internal/health"
	"vpanel/internal/rpc"
	"vpanel/internal/schedule"
	"vpanel/internal/validate"
	"vpanel/internal/version"
)

const (
	maxTasks    = 200
	maxTaskRuns = 50       // runs kept per task
	maxTaskLog  = 64 << 10 // output kept per run
	maxCommand  = 16 << 10
	taskTick    = 30 * time.Second

	shellTimeoutDef = 3600
	shellTimeoutMax = 86400
	urlTimeoutDef   = 60
	urlTimeoutMax   = 600
	builtinTimeout  = 10 * time.Minute
	// A run that is more than this late counts as a catch-up (the panel was
	// down when it was due).
	catchupAfter = 2 * time.Minute
)

var (
	errNoTask    = rpc.NewError(http.StatusNotFound, "not_found", "Không tìm thấy tác vụ")
	errTaskBusy  = rpc.NewError(http.StatusConflict, "busy", "Tác vụ đang chạy, hãy đợi lần này xong")
	errShutdown  = errors.New("core is stopping")
	errInterrupt = errors.New("Panel khởi động lại khi tác vụ đang chạy, không biết kết quả")
)

type taskRunner struct {
	ctx     context.Context
	mu      sync.Mutex
	running map[int64]int64   // task id -> run id
	live    map[int64]*runLog // run id -> output of a running backup
	wake    chan struct{}
}

func newTaskRunner(ctx context.Context) *taskRunner {
	return &taskRunner{
		ctx:     ctx,
		running: map[int64]int64{},
		wake:    make(chan struct{}, 1),
	}
}

// poke makes the loop look at the schedule now.
func (r *taskRunner) poke() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *taskRunner) isRunning(id int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.running[id]
	return ok
}

func (c *Core) tasksDir() string { return filepath.Join(c.paths.DataDir, "tasks") }

func (c *Core) taskLogPath(run int64) string {
	return filepath.Join(c.tasksDir(), "run-"+strconv.FormatInt(run, 10)+".log")
}

func taskUnit(run int64) string { return "vpanel-task-" + strconv.FormatInt(run, 10) + ".service" }

// serverTimezone names the zone schedules are read in: "Asia/Ho_Chi_Minh
// (UTC+07:00)".
func serverTimezone(now time.Time) string {
	_, off := now.Zone()
	sign := '+'
	if off < 0 {
		sign, off = '-', -off
	}
	z := fmt.Sprintf("UTC%c%02d:%02d", sign, off/3600, off%3600/60)
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(target, "zoneinfo/"); ok && name != "" {
			return name + " (" + z + ")"
		}
	}
	return z
}

// runAs is the account a shell task runs as (root for one saved before
// tasks had the choice).
func runAs(s *rpc.TaskSettings) string {
	if s.RunAs == "" {
		return "root"
	}
	return s.RunAs
}

// rootShell reports whether s is a shell task that runs as root. Starting
// one, by hand or by turning its schedule back on, needs the 2FA re-check:
// the files its command runs may have been changed since it was saved, by
// a project's account or through the file manager.
func rootShell(s *rpc.TaskSettings) bool {
	return s.Kind == rpc.TaskShell && runAs(s) == "root"
}

func elevated(call *rpc.Call) bool {
	return call != nil && call.Session != nil && call.Session.Elevated
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func sizeText(n int64) string {
	const unit = 1024
	if n < unit {
		return strconv.FormatInt(n, 10) + " B"
	}
	f, i := float64(n)/unit, 0
	for f >= unit && i < 3 {
		f /= unit
		i++
	}
	return strconv.FormatFloat(f, 'f', 1, 64) + " " + [...]string{"KB", "MB", "GB", "TB"}[i]
}

// ---- reading ----

const taskCols = "id, settings, enabled, next_run, last_run, last_state, last_error, last_ok, created_at"

type scanner interface{ Scan(dest ...any) error }

func (c *Core) scanTask(sc scanner) (rpc.Task, error) {
	var t rpc.Task
	var id int64
	var raw string
	var en int
	if err := sc.Scan(&id, &raw, &en, &t.NextRun, &t.LastRun, &t.LastState, &t.LastError, &t.LastOK, &t.CreatedAt); err != nil {
		return t, err
	}
	if err := json.Unmarshal([]byte(raw), &t.TaskSettings); err != nil {
		return t, err
	}
	t.ID, t.Enabled = id, en == 1
	t.Describe = schedule.Describe(t.Schedule)
	t.Running = c.tasks.isRunning(id)
	return t, nil
}

func (c *Core) loadTask(ctx context.Context, id int64) (rpc.Task, error) {
	if id <= 0 {
		return rpc.Task{}, errNoTask
	}
	t, err := c.scanTask(c.db.QueryRowContext(ctx, "SELECT "+taskCols+" FROM tasks WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return t, errNoTask
	}
	return t, err
}

func (c *Core) queryTasks(ctx context.Context, where string, args ...any) ([]rpc.Task, error) {
	rows, err := c.db.QueryContext(ctx, "SELECT "+taskCols+" FROM tasks "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []rpc.Task{}
	for rows.Next() {
		t, err := c.scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ---- checking what the administrator sent ----

var builtinServices = map[string]bool{"nginx": true, "mariadb": true, "redis": true}

// checkTask validates s, fills in defaults and clears the fields that do
// not belong to its kind.
func (c *Core) checkTask(ctx context.Context, s *rpc.TaskSettings) (*schedule.Sched, error) {
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" {
		return nil, rpc.Invalid("Hãy đặt tên cho tác vụ")
	}
	if utf8.RuneCountInString(s.Name) > 64 || !validate.Printable(s.Name, 256) {
		return nil, rpc.Invalid("Tên tác vụ tối đa 64 ký tự, không có ký tự điều khiển")
	}
	sched, err := schedule.Compile(s.Schedule)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	if s.Schedule.Type == schedule.Cron {
		s.Schedule = schedule.Spec{Type: schedule.Cron, Expr: strings.Join(strings.Fields(s.Schedule.Expr), " ")}
	}
	timeout := func(def, lo, hi int) error {
		if s.TimeoutSec == 0 {
			s.TimeoutSec = def
		}
		if s.TimeoutSec < lo || s.TimeoutSec > hi {
			return rpc.Invalid(fmt.Sprintf("Thời gian chạy tối đa phải từ %d đến %d giây", lo, hi))
		}
		return nil
	}
	if !isBackupKind(s.Kind) {
		clearBackupFields(s)
	}
	if s.Kind != rpc.TaskShell {
		s.RunAs = ""
	}
	switch s.Kind {
	case rpc.TaskBackupFiles, rpc.TaskBackupMariaDB:
		if err := c.checkBackupTask(ctx, s); err != nil {
			return nil, err
		}
	case rpc.TaskShell:
		s.Command = strings.TrimSpace(strings.ReplaceAll(s.Command, "\r\n", "\n"))
		if s.Command == "" {
			return nil, rpc.Invalid("Hãy nhập lệnh cần chạy")
		}
		if len(s.Command) > maxCommand || strings.ContainsRune(s.Command, 0) || !utf8.ValidString(s.Command) {
			return nil, rpc.Invalid("Lệnh quá dài (tối đa 16 KB) hoặc có ký tự không hợp lệ")
		}
		if err := timeout(shellTimeoutDef, 10, shellTimeoutMax); err != nil {
			return nil, err
		}
		if s.RunAs == "" {
			s.RunAs = "root"
		}
		if !slices.Contains(c.owners(ctx), s.RunAs) {
			return nil, rpc.Invalid("Hãy chọn user chạy lệnh: root, www-data hoặc user của một project")
		}
		s.URL, s.Method, s.Action, s.Target, s.Days, s.Pattern = "", "", "", "", 0, ""
	case rpc.TaskURL:
		s.URL = strings.TrimSpace(s.URL)
		u, err := url.Parse(s.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(s.URL) > 2000 {
			return nil, rpc.Invalid("Địa chỉ phải bắt đầu bằng http:// hoặc https://")
		}
		s.Method = strings.ToUpper(s.Method)
		if s.Method == "" {
			s.Method = http.MethodGet
		}
		if s.Method != http.MethodGet && s.Method != http.MethodPost {
			return nil, rpc.Invalid("Phương thức phải là GET hoặc POST")
		}
		if err := timeout(urlTimeoutDef, 5, urlTimeoutMax); err != nil {
			return nil, err
		}
		s.Command, s.Action, s.Target, s.Days, s.Pattern = "", "", "", 0, ""
	case rpc.TaskBuiltin:
		switch s.Action {
		case rpc.TaskProjectRestart:
			if _, _, err := c.loadProject(ctx, s.Target); err != nil {
				return nil, rpc.Invalid("Không tìm thấy project " + s.Target)
			}
			s.Days, s.Pattern = 0, ""
		case rpc.TaskServiceRestart:
			if !builtinServices[s.Target] {
				return nil, rpc.Invalid("Dịch vụ phải là nginx, mariadb hoặc redis")
			}
			s.Days, s.Pattern = 0, ""
		case rpc.TaskCleanFiles:
			rel, err := files.Rel(s.Target)
			if err != nil || !strings.Contains(rel, "/") {
				return nil, rpc.Invalid("Hãy chọn một thư mục bên trong " + files.Display)
			}
			s.Target = files.Display + strings.TrimPrefix(rel, "wwwroot")
			if s.Days < 1 || s.Days > 3650 {
				return nil, rpc.Invalid("Số ngày phải từ 1 đến 3650")
			}
			// Several patterns, comma-separated: "*.log, *.tmp, *.gz".
			pats := files.SplitPatterns(s.Pattern)
			if len(pats) > 20 || len(s.Pattern) > 300 {
				return nil, rpc.Invalid("Tối đa 20 mẫu tên file")
			}
			for _, p := range pats {
				if _, err := path.Match(p, ""); err != nil || strings.Contains(p, "/") {
					return nil, rpc.Invalid("Mẫu tên file không hợp lệ: " + validate.Clip(p, 50) + " (ví dụ: *.log, *.tmp)")
				}
			}
			s.Pattern = strings.Join(pats, ", ")
		default:
			return nil, rpc.Invalid("Tác vụ có sẵn không hợp lệ")
		}
		s.TimeoutSec = 0
		s.Command, s.URL, s.Method = "", "", ""
	default:
		return nil, rpc.Invalid("Loại tác vụ không hợp lệ")
	}
	return sched, nil
}

// taskDetail is what the audit log says about a task.
func taskDetail(s *rpc.TaskSettings) string {
	d := schedule.Describe(s.Schedule) + "; "
	switch s.Kind {
	case rpc.TaskShell:
		d += "chạy bằng " + runAs(s) + "; lệnh: " + s.Command
	case rpc.TaskURL:
		d += s.Method + " " + s.URL
		if s.AllowLocal {
			d += " (được gọi địa chỉ nội bộ)"
		}
	case rpc.TaskBuiltin:
		d += s.Action + " " + s.Target
	case rpc.TaskBackupFiles:
		d += "sao lưu " + strings.Join(s.Sources, ", ")
		if len(s.Exclude) > 0 {
			d += " trừ " + strings.Join(s.Exclude, ", ")
		}
	case rpc.TaskBackupMariaDB:
		if len(s.Databases) == 0 {
			d += "sao lưu mọi database"
		} else {
			d += "sao lưu database " + strings.Join(s.Databases, ", ")
		}
	}
	if isBackupKind(s.Kind) {
		d += fmt.Sprintf("; giữ %d bản; nơi lưu ngoài %v", s.Keep, s.Targets)
	}
	return validate.Clip(d, 500)
}

// settingsJSON is how a task's settings are stored: the id is the row's.
func settingsJSON(s rpc.TaskSettings) (string, error) {
	s.ID = 0
	b, err := json.Marshal(s)
	return string(b), err
}

func (c *Core) nextRun(sched *schedule.Sched, enabled bool) int64 {
	if !enabled {
		return 0
	}
	if t := sched.Next(c.now()); !t.IsZero() {
		return t.Unix()
	}
	return 0
}

// ---- RPC ----

func (c *Core) tasksList(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.TasksResp, error) {
	ts, err := c.queryTasks(ctx, "ORDER BY id")
	if err != nil {
		return nil, err
	}
	return &rpc.TasksResp{Tasks: ts, Timezone: serverTimezone(c.now())}, nil
}

func (c *Core) tasksGet(ctx context.Context, _ *rpc.Call, req *rpc.TaskIDReq) (*rpc.TaskDetail, error) {
	t, err := c.loadTask(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	rows, err := c.db.QueryContext(ctx,
		"SELECT id, task_id, started, finished, state, trigger, error FROM task_runs WHERE task_id = ? ORDER BY id DESC LIMIT ?",
		t.ID, maxTaskRuns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &rpc.TaskDetail{Task: t, Runs: []rpc.TaskRun{}}
	for rows.Next() {
		var r rpc.TaskRun
		if err := rows.Scan(&r.ID, &r.TaskID, &r.Started, &r.Finished, &r.State, &r.Trigger, &r.Error); err != nil {
			return nil, err
		}
		out.Runs = append(out.Runs, r)
	}
	return out, rows.Err()
}

func (c *Core) tasksCreate(ctx context.Context, call *rpc.Call, req *rpc.TaskSettings) (*rpc.Task, error) {
	// A shell task is a root command that will run unattended: it needs the
	// 2FA re-check, like anything else that hands out root.
	if req.Kind == rpc.TaskShell && !elevated(call) {
		return nil, rpc.ErrElevation
	}
	sched, err := c.checkTask(ctx, req)
	if err != nil {
		return nil, err
	}
	if err := urlAccess(req, nil, call); err != nil {
		return nil, err
	}
	var n int
	if err := c.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM tasks").Scan(&n); err != nil {
		return nil, err
	}
	if n >= maxTasks {
		return nil, rpc.Invalid(fmt.Sprintf("Đã có %d tác vụ, không tạo thêm được", maxTasks))
	}
	raw, err := settingsJSON(*req)
	if err != nil {
		return nil, err
	}
	res, err := c.db.ExecContext(ctx, "INSERT INTO tasks(settings, enabled, next_run, created_at) VALUES(?, ?, ?, ?)",
		raw, boolInt(req.Enabled), c.nextRun(sched, req.Enabled), c.now().Unix())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	c.record(ctx, call, "task.create", req.Name, taskDetail(req), true)
	c.tasks.poke()
	t, err := c.loadTask(ctx, id)
	return &t, err
}

func (c *Core) tasksUpdate(ctx context.Context, call *rpc.Call, req *rpc.TaskSettings) (*rpc.Task, error) {
	old, err := c.loadTask(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	if (req.Kind == rpc.TaskShell || old.Kind == rpc.TaskShell) && !elevated(call) {
		return nil, rpc.ErrElevation
	}
	sched, err := c.checkTask(ctx, req)
	if err != nil {
		return nil, err
	}
	if err := urlAccess(req, &old.TaskSettings, call); err != nil {
		return nil, err
	}
	id := req.ID
	raw, err := settingsJSON(*req)
	if err != nil {
		return nil, err
	}
	if _, err := c.db.ExecContext(ctx, "UPDATE tasks SET settings = ?, enabled = ?, next_run = ? WHERE id = ?",
		raw, boolInt(req.Enabled), c.nextRun(sched, req.Enabled), id); err != nil {
		return nil, err
	}
	c.record(ctx, call, "task.update", req.Name, taskDetail(req), true)
	c.tasks.poke()
	t, err := c.loadTask(ctx, id)
	return &t, err
}

func (c *Core) tasksDelete(ctx context.Context, call *rpc.Call, req *rpc.TaskIDReq) (*rpc.Empty, error) {
	t, err := c.loadTask(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	c.tasks.mu.Lock()
	run, busy := c.tasks.running[t.ID]
	c.tasks.mu.Unlock()
	if busy && t.Kind == rpc.TaskShell && !c.dev {
		_, _ = c.run.Run(ctx, "systemctl", "stop", taskUnit(run))
	}
	if _, err := c.db.ExecContext(ctx, "DELETE FROM tasks WHERE id = ?", t.ID); err != nil {
		return nil, err
	}
	c.record(ctx, call, "task.delete", t.Name, "", true)
	return &rpc.Empty{}, nil
}

func (c *Core) tasksToggle(ctx context.Context, call *rpc.Call, req *rpc.TaskToggleReq) (*rpc.Task, error) {
	t, err := c.loadTask(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	if req.Enabled && rootShell(&t.TaskSettings) && !elevated(call) {
		return nil, rpc.ErrElevation
	}
	sched, err := schedule.Compile(t.Schedule)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	t.Enabled = req.Enabled
	raw, err := settingsJSON(t.TaskSettings)
	if err != nil {
		return nil, err
	}
	if _, err := c.db.ExecContext(ctx, "UPDATE tasks SET settings = ?, enabled = ?, next_run = ? WHERE id = ?",
		raw, boolInt(req.Enabled), c.nextRun(sched, req.Enabled), t.ID); err != nil {
		return nil, err
	}
	action := "task.disable"
	if req.Enabled {
		action = "task.enable"
	}
	c.record(ctx, call, action, t.Name, "", true)
	t, err = c.loadTask(ctx, t.ID)
	return &t, err
}

func (c *Core) tasksRun(ctx context.Context, call *rpc.Call, req *rpc.TaskIDReq) (*rpc.TaskRunResp, error) {
	t, err := c.loadTask(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	if rootShell(&t.TaskSettings) && !elevated(call) {
		return nil, rpc.ErrElevation
	}
	run, err := c.startRun(ctx, t, "manual")
	if err != nil {
		return nil, err
	}
	c.record(ctx, call, "task.run", t.Name, "", true)
	return &rpc.TaskRunResp{Run: run}, nil
}

func (c *Core) tasksRunLog(ctx context.Context, _ *rpc.Call, req *rpc.TaskRunReq) (*rpc.TaskRunLog, error) {
	var out rpc.TaskRunLog
	r := &out.Run
	err := c.db.QueryRowContext(ctx,
		"SELECT id, task_id, started, finished, state, trigger, error, log FROM task_runs WHERE id = ? AND task_id = ?",
		req.Run, req.ID).Scan(&r.ID, &r.TaskID, &r.Started, &r.Finished, &r.State, &r.Trigger, &r.Error, &out.Log)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, rpc.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if r.State == rpc.RunRunning {
		if live, ok := c.tasks.liveText(r.ID); ok {
			out.Log = live
		} else {
			out.Log = readTail(c.taskLogPath(r.ID), maxTaskLog)
		}
	}
	return &out, nil
}

func (c *Core) tasksPreview(_ context.Context, _ *rpc.Call, req *rpc.TaskPreviewReq) (*rpc.TaskPreviewResp, error) {
	sched, err := schedule.Compile(req.Schedule)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	now := c.now()
	out := &rpc.TaskPreviewResp{Describe: schedule.Describe(req.Schedule), Next: []string{}, Timezone: serverTimezone(now)}
	for _, t := range sched.Upcoming(now, 5) {
		out.Next = append(out.Next, schedule.WeekdayVN(t.Weekday())+", "+t.Format("02/01/2006 15:04"))
	}
	return out, nil
}

// ---- running ----

// runTasks is the scheduler loop.
func (c *Core) runTasks(ctx context.Context) {
	c.reconcileRuns(ctx)
	c.sweepStrays()
	t := time.NewTicker(taskTick)
	defer t.Stop()
	for {
		c.dueTasks(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-c.tasks.wake:
		}
	}
}

// dueTasks starts every enabled task whose time has come. A task missed
// while the panel was down runs once, not once per missed slot.
func (c *Core) dueTasks(ctx context.Context) {
	now := c.now()
	due, err := c.queryTasks(ctx, "WHERE enabled = 1 AND next_run > 0 AND next_run <= ? ORDER BY next_run", now.Unix())
	if err != nil {
		if ctx.Err() == nil {
			c.log.Warn("tasks: list due", "err", err)
		}
		return
	}
	for _, t := range due {
		next := int64(0)
		if sched, err := schedule.Compile(t.Schedule); err == nil {
			next = c.nextRun(sched, true)
		}
		// Only the loop moves next_run forward; the condition keeps a
		// concurrent edit of the task from being overwritten.
		res, err := c.db.ExecContext(ctx, "UPDATE tasks SET next_run = ? WHERE id = ? AND next_run = ?", next, t.ID, t.NextRun)
		if err != nil {
			continue
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		trigger := "schedule"
		if now.Sub(time.Unix(t.NextRun, 0)) > catchupAfter {
			trigger = "catchup"
		}
		if _, err := c.startRun(ctx, t, trigger); errors.Is(err, errTaskBusy) {
			_, _ = c.db.ExecContext(ctx,
				"INSERT INTO task_runs(task_id, started, finished, state, trigger, error) VALUES(?, ?, ?, ?, ?, ?)",
				t.ID, now.Unix(), now.Unix(), rpc.RunSkipped, trigger, "Bỏ qua: lần chạy trước chưa xong")
		} else if err != nil {
			c.log.Warn("tasks: start", "task", t.ID, "err", err)
		}
	}
}

// startRun records a new run of t and starts it in the background.
func (c *Core) startRun(ctx context.Context, t rpc.Task, trigger string) (rpc.TaskRun, error) {
	c.tasks.mu.Lock()
	if _, busy := c.tasks.running[t.ID]; busy {
		c.tasks.mu.Unlock()
		return rpc.TaskRun{}, errTaskBusy
	}
	now := c.now().Unix()
	res, err := c.db.ExecContext(ctx, "INSERT INTO task_runs(task_id, started, state, trigger) VALUES(?, ?, ?, ?)",
		t.ID, now, rpc.RunRunning, trigger)
	if err != nil {
		c.tasks.mu.Unlock()
		return rpc.TaskRun{}, err
	}
	id, _ := res.LastInsertId()
	c.tasks.running[t.ID] = id
	c.tasks.mu.Unlock()
	_, _ = c.db.ExecContext(ctx, "UPDATE tasks SET last_run = ?, last_state = ?, last_error = '' WHERE id = ?", now, rpc.RunRunning, t.ID)
	run := rpc.TaskRun{ID: id, TaskID: t.ID, Started: now, State: rpc.RunRunning, Trigger: trigger}
	go c.execRun(t, id)
	return run, nil
}

func (c *Core) execRun(t rpc.Task, run int64) {
	ctx := c.tasks.ctx
	var out string
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("lỗi nội bộ: %v", r)
			}
		}()
		switch t.Kind {
		case rpc.TaskShell:
			out, err = c.execShell(ctx, t, run)
		case rpc.TaskURL:
			out, err = c.execURL(ctx, t)
		case rpc.TaskBuiltin:
			cctx, cancel := context.WithTimeout(ctx, builtinTimeout)
			defer cancel()
			out, err = c.execBuiltin(cctx, t)
		case rpc.TaskBackupFiles, rpc.TaskBackupMariaDB:
			cctx, cancel := context.WithTimeout(ctx, time.Duration(t.TimeoutSec)*time.Second)
			defer cancel()
			out, err = c.execBackup(cctx, t, run)
		default:
			err = errors.New("loại tác vụ không hợp lệ")
		}
	}()
	if errors.Is(err, errShutdown) {
		// The unit keeps running; the next start of the core follows it.
		c.tasks.mu.Lock()
		delete(c.tasks.running, t.ID)
		c.tasks.mu.Unlock()
		return
	}
	if err != nil && ctx.Err() != nil {
		err = errInterrupt
	}
	c.finishRun(t.ID, run, out, err)
}

// finishRun records how a run ended.
func (c *Core) finishRun(task, run int64, out string, err error) {
	ctx := context.Background()
	state, msg := rpc.RunOK, ""
	if err != nil {
		state, msg = rpc.RunFailed, validate.Clip(errText(err), 500)
	}
	if len(out) > maxTaskLog {
		out = "… (bớt phần đầu)\n" + out[len(out)-maxTaskLog:]
	}
	out = strings.ToValidUTF8(out, "?")
	now := c.now().Unix()
	if _, err := c.db.ExecContext(ctx, "UPDATE task_runs SET finished = ?, state = ?, error = ?, log = ? WHERE id = ?",
		now, state, msg, out, run); err != nil {
		c.log.Warn("tasks: record run", "run", run, "err", err)
	}
	okAt := int64(0)
	if state == rpc.RunOK {
		okAt = now
	}
	_, _ = c.db.ExecContext(ctx, "UPDATE tasks SET last_state = ?, last_error = ?, last_ok = MAX(last_ok, ?) WHERE id = ?",
		state, msg, okAt, task)
	c.tasks.mu.Lock()
	if c.tasks.running[task] == run {
		delete(c.tasks.running, task)
	}
	c.tasks.mu.Unlock()
	c.mon.invalidate()
}

// reconcileRuns settles the runs a previous core left as running: shell
// runs whose unit still exists are followed again, the rest are failed.
func (c *Core) reconcileRuns(ctx context.Context) {
	type left struct {
		run, task int64
		kind      string
	}
	rows, err := c.db.QueryContext(ctx,
		"SELECT r.id, r.task_id, t.settings FROM task_runs r JOIN tasks t ON t.id = r.task_id WHERE r.state = ?", rpc.RunRunning)
	if err != nil {
		return
	}
	var all []left
	for rows.Next() {
		var l left
		var raw string
		if rows.Scan(&l.run, &l.task, &raw) == nil {
			var s rpc.TaskSettings
			_ = json.Unmarshal([]byte(raw), &s)
			l.kind = s.Kind
			all = append(all, l)
		}
	}
	rows.Close()
	for _, l := range all {
		if l.kind != rpc.TaskShell || c.dev {
			c.finishRun(l.task, l.run, "", errInterrupt)
			continue
		}
		if _, err := os.Stat(c.taskLogPath(l.run)); err != nil {
			c.finishRun(l.task, l.run, "", errInterrupt)
			continue
		}
		c.tasks.mu.Lock()
		c.tasks.running[l.task] = l.run
		c.tasks.mu.Unlock()
		go func(l left) {
			out, err := c.waitShell(ctx, l.run, time.Now().Add(shellTimeoutMax*time.Second))
			if errors.Is(err, errShutdown) {
				return
			}
			c.finishRun(l.task, l.run, out, err)
		}(l)
	}
}

// execShell starts the command in a transient unit and follows it.
func (c *Core) execShell(ctx context.Context, t rpc.Task, run int64) (string, error) {
	if c.dev {
		return "(chế độ phát triển: lệnh không được chạy)\n" + runAs(&t.TaskSettings) + "$ " + t.Command + "\n", nil
	}
	as, err := shellUserArgs(runAs(&t.TaskSettings))
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(c.tasksDir(), 0o700); err != nil {
		return "", err
	}
	logPath := c.taskLogPath(run)
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	f.Close()
	args := []string{"--unit", taskUnit(run), "--quiet", "--description", "VPanel task: " + validate.Clip(t.Name, 64),
		"--property=StandardOutput=append:" + logPath,
		"--property=StandardError=append:" + logPath,
		"--property=StandardInput=null",
		"--property=Nice=10",
		"--property=IOSchedulingClass=idle",
		"--property=CPUWeight=20",
		// When memory runs out the kernel kills a task before the projects
		// (+300), and a runaway task cannot take more than this share.
		"--property=OOMScoreAdjust=500",
		"--property=TasksMax=1024",
		"--property=MemoryMax=" + c.taskMemoryMax(),
		"--property=RuntimeMaxSec=" + strconv.Itoa(t.TimeoutSec),
		"--property=WorkingDirectory=/www/wwwroot",
		"--setenv=VPANEL_TASK=" + strconv.FormatInt(t.ID, 10)}
	args = append(args, as...)
	args = append(args, "/bin/bash", "-c", t.Command)
	if _, err := c.run.Run(ctx, "systemd-run", args...); err != nil {
		os.Remove(logPath)
		return "", fmt.Errorf("Không khởi chạy được lệnh: %s", firstLineOf(err))
	}
	// Past its own limit systemd stops it; the extra minutes cover a slow stop.
	return c.waitShell(ctx, run, c.now().Add(time.Duration(t.TimeoutSec)*time.Second+5*time.Minute))
}

// shellUserArgs are the systemd-run options that make a command run as name.
// The log file is opened by systemd before the account changes, so it stays
// in the root-only folder. An account other than root gets no new
// privileges (no sudo, no setuid programs).
func shellUserArgs(name string) ([]string, error) {
	if name == "root" {
		return []string{"--setenv=HOME=/root"}, nil
	}
	u, err := user.Lookup(name)
	if err != nil {
		return nil, fmt.Errorf("Không tìm thấy user %s để chạy lệnh (project đã bị xóa?)", name)
	}
	home := u.HomeDir
	if home == "" || home == "/nonexistent" {
		home = "/tmp"
	}
	return []string{"--uid=" + u.Uid, "--gid=" + u.Gid,
		"--property=NoNewPrivileges=yes",
		"--setenv=HOME=" + home,
		"--setenv=USER=" + name,
		"--setenv=LOGNAME=" + name}, nil
}

// taskMemoryMax is the most memory one shell task may use: three quarters
// of the RAM, so the panel and the database keep room to breathe.
func (c *Core) taskMemoryMax() string {
	c.mu.RLock()
	mem := c.hw.MemTotalMB
	c.mu.RUnlock()
	if mem <= 0 {
		return "infinity"
	}
	return strconv.Itoa(max(256, mem*3/4)) + "M"
}

// maxLiveLog bounds a running task's log file. Past it, the file is cut
// back to its tail: a command that prints without end must not fill the
// disk under everything else.
const maxLiveLog = 8 << 20

// capLog cuts name back to its last maxTaskLog bytes once it is larger than
// limit. The unit writes with O_APPEND, so it carries on at the new end.
func capLog(name string, limit int64) {
	fi, err := os.Stat(name)
	if err != nil || fi.Size() <= limit {
		return
	}
	tail := readTail(name, maxTaskLog)
	f, err := os.OpenFile(name, os.O_WRONLY, 0)
	if err != nil {
		return
	}
	defer f.Close()
	if f.Truncate(0) == nil {
		_, _ = f.WriteString(tail)
	}
}

// waitShell follows the unit of a run until it ends and returns its output.
func (c *Core) waitShell(ctx context.Context, run int64, deadline time.Time) (string, error) {
	unit, logPath := taskUnit(run), c.taskLogPath(run)
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", errShutdown
		case <-tick.C:
		}
		capLog(logPath, maxLiveLog)
		done, err := c.unitEnded(ctx, unit)
		if !done && time.Now().After(deadline) {
			_, _ = c.run.Run(ctx, "systemctl", "stop", unit)
			done, err = true, errors.New("Không theo dõi được lệnh, đã dừng nó")
		}
		if !done {
			continue
		}
		out := readTail(logPath, maxTaskLog)
		os.Remove(logPath)
		return out, err
	}
}

// unitEnded reports whether a task unit has finished, and how. A unit that
// succeeded is unloaded at once, so "gone" means it ended well; a failed
// one stays until reset-failed.
func (c *Core) unitEnded(ctx context.Context, unit string) (bool, error) {
	res, err := c.run.Run(ctx, "systemctl", "show", unit, "-p", "ActiveState,Result,ExecMainStatus")
	if err != nil {
		return false, nil
	}
	p := map[string]string{}
	for _, l := range strings.Split(res.Stdout, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			p[k] = v
		}
	}
	switch p["ActiveState"] {
	case "active", "activating", "deactivating", "reloading", "refreshing":
		return false, nil
	case "failed":
		_, _ = c.run.Run(ctx, "systemctl", "reset-failed", unit)
		switch p["Result"] {
		case "timeout":
			return true, errors.New("Quá thời gian chạy cho phép, lệnh đã bị dừng")
		case "exit-code":
			return true, fmt.Errorf("Lệnh kết thúc với mã lỗi %s", p["ExecMainStatus"])
		case "oom-kill":
			return true, errors.New("Lệnh bị dừng vì hết RAM")
		case "signal", "core-dump":
			return true, errors.New("Lệnh bị dừng bởi tín hiệu từ bên ngoài")
		default:
			return true, fmt.Errorf("Lệnh thất bại (%s)", p["Result"])
		}
	}
	return true, nil
}

// readTail returns at most max bytes from the end of a file.
func readTail(name string, max int64) string {
	f, err := os.Open(name)
	if err != nil {
		return ""
	}
	defer f.Close()
	head := ""
	if fi, err := f.Stat(); err == nil && fi.Size() > max {
		if _, err := f.Seek(-max, io.SeekEnd); err != nil {
			return ""
		}
		head = "… (bớt phần đầu)\n"
	}
	b, _ := io.ReadAll(io.LimitReader(f, max))
	return head + string(b)
}

// ---- where a url task may go ----
//
// The request comes from the core, which runs as root and sits inside the
// provider's network, and its answer is shown in the run's log. Without a
// check a signed-in session without the 2FA re-check could read the cloud
// metadata service (instance credentials, user-data) or anything listening
// only on this machine or the private network.

type addrClass int

const (
	addrPublic  addrClass = iota
	addrLocal             // this machine or a private network: needs the 2FA re-check
	addrBlocked           // metadata, link-local, multicast, unspecified: never
)

var (
	// Metadata services that do not sit in link-local space.
	metadataAddrs = []netip.Addr{
		netip.MustParseAddr("100.100.100.200"), // Alibaba Cloud
		netip.MustParseAddr("fd00:ec2::254"),   // AWS over IPv6
	}
	thisNetwork = netip.MustParsePrefix("0.0.0.0/8")
	cgnat       = netip.MustParsePrefix("100.64.0.0/10")
	nat64       = netip.MustParsePrefix("64:ff9b::/96")
	broadcast   = netip.MustParseAddr("255.255.255.255")

	errAddrLocal = errors.New("đây là địa chỉ của chính máy này hoặc mạng nội bộ: " +
		"hãy mở tác vụ, bấm Lưu và xác nhận 2FA để cho phép")
	errAddrBlocked = errors.New("không được gọi địa chỉ metadata của nhà cung cấp cloud, link-local hay multicast")
)

func classifyAddr(a netip.Addr) addrClass {
	a = a.Unmap()
	if nat64.Contains(a) {
		// 64:ff9b::a.b.c.d reaches a.b.c.d through the NAT64 gateway.
		b := a.As16()
		a = netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]})
	}
	for _, m := range metadataAddrs {
		if a == m {
			return addrBlocked
		}
	}
	switch {
	case !a.IsValid(), a.IsUnspecified(), thisNetwork.Contains(a), a == broadcast,
		a.IsLinkLocalUnicast(), a.IsMulticast(), a.IsLinkLocalMulticast(), a.IsInterfaceLocalMulticast():
		return addrBlocked
	case a.IsLoopback(), a.IsPrivate(), cgnat.Contains(a):
		return addrLocal
	}
	return addrPublic
}

// urlHostClass classifies what can be told from the URL alone: an address
// or a localhost name. A domain is checked when the request connects.
func urlHostClass(raw string) addrClass {
	u, err := url.Parse(raw)
	if err != nil {
		return addrPublic
	}
	h := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return addrLocal
	}
	if a, err := netip.ParseAddr(h); err == nil {
		return classifyAddr(a)
	}
	return addrPublic
}

// urlAccess decides AllowLocal for a task being saved. prev is the task as
// it was (nil when creating): an unchanged URL keeps what it was granted.
func urlAccess(s *rpc.TaskSettings, prev *rpc.TaskSettings, call *rpc.Call) error {
	if s.Kind != rpc.TaskURL {
		s.AllowLocal = false
		return nil
	}
	kept := prev != nil && prev.Kind == rpc.TaskURL && prev.URL == s.URL && prev.AllowLocal
	switch urlHostClass(s.URL) {
	case addrBlocked:
		return rpc.Invalid("Không được gọi địa chỉ metadata của nhà cung cấp cloud, link-local hay multicast")
	case addrLocal:
		if !elevated(call) && !kept {
			return rpc.ErrElevation
		}
	}
	s.AllowLocal = elevated(call) || kept
	return nil
}

// urlClient is the client for one run. Every connection, the ones made for
// redirects included, is checked against the address actually dialled, so
// neither a redirect nor a DNS answer can lead it somewhere it may not go.
func urlClient(allowLocal bool) *http.Client {
	d := guardedDialer(allowLocal)
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                  nil,
			DialContext:            d.DialContext,
			ForceAttemptHTTP2:      true,
			TLSHandshakeTimeout:    15 * time.Second,
			MaxResponseHeaderBytes: 64 << 10,
			DisableKeepAlives:      true,
		},
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("chuyển hướng quá nhiều lần")
			}
			return nil
		},
	}
}

// guardedDialer checks the address of every connection it makes.
func guardedDialer(allowLocal bool) *net.Dialer {
	return &net.Dialer{
		Timeout: 15 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return err
			}
			switch classifyAddr(ap.Addr()) {
			case addrBlocked:
				return errAddrBlocked
			case addrLocal:
				if !allowLocal {
					return errAddrLocal
				}
			}
			return nil
		},
	}
}

// guardedClient is urlClient for a fixed service on the internet: it does
// not follow redirects.
func guardedClient() *http.Client {
	h := urlClient(false)
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return h
}

func (c *Core) execURL(ctx context.Context, t rpc.Task) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, time.Duration(t.TimeoutSec)*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, t.Method, t.URL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "VPanel-Cron/"+version.Version)
	resp, err := urlClient(t.AllowLocal).Do(req)
	if err != nil {
		switch {
		case errors.Is(err, errAddrBlocked):
			return "", fmt.Errorf("Không gọi: %w", errAddrBlocked)
		case errors.Is(err, errAddrLocal):
			return "", fmt.Errorf("Không gọi: %w", errAddrLocal)
		case cctx.Err() != nil && ctx.Err() == nil:
			return "", fmt.Errorf("Quá %d giây không có phản hồi", t.TimeoutSec)
		}
		return "", fmt.Errorf("Không gọi được địa chỉ: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	out := t.Method + " " + t.URL + "\nHTTP " + resp.Status + "\n\n" + strings.ToValidUTF8(string(body), "?")
	if resp.StatusCode >= 400 {
		return out, fmt.Errorf("Máy chủ trả về %s", resp.Status)
	}
	return out, nil
}

func (c *Core) execBuiltin(ctx context.Context, t rpc.Task) (string, error) {
	switch t.Action {
	case rpc.TaskProjectRestart:
		if _, err := c.projectsAction(ctx, nil, &rpc.ProjectActionReq{Name: t.Target, Action: "restart"}); err != nil {
			return "", err
		}
		return "Đã khởi động lại project " + t.Target, nil
	case rpc.TaskServiceRestart:
		if _, err := c.serviceAction(ctx, nil, &rpc.ServiceActionReq{Name: t.Target, Action: "restart"}); err != nil {
			return "", err
		}
		return "Đã khởi động lại " + t.Target, nil
	case rpc.TaskCleanFiles:
		n, size, err := c.fs.PruneOld(t.Target, c.now().AddDate(0, 0, -t.Days), files.SplitPatterns(t.Pattern))
		out := fmt.Sprintf("Đã xóa %d file cũ hơn %d ngày (%s) trong %s", n, t.Days, sizeText(size), t.Target)
		if t.Pattern != "" {
			out += ", tên khớp " + t.Pattern
		}
		return out, err
	}
	return "", errors.New("tác vụ có sẵn không hợp lệ")
}

// taskWatch is what the health checks need to know about the enabled tasks.
func (c *Core) taskWatch(ctx context.Context, now time.Time) []health.TaskWatch {
	ts, err := c.queryTasks(ctx, "WHERE enabled = 1 ORDER BY id")
	if err != nil {
		return nil
	}
	out := make([]health.TaskWatch, 0, len(ts))
	for _, t := range ts {
		w := health.TaskWatch{ID: t.ID, Name: t.Name, LastState: t.LastState, LastError: t.LastError}
		if t.Running {
			w.LastState = rpc.RunRunning
		}
		// The loop looks every 30 seconds; well past that, it is stuck.
		if t.NextRun > 0 {
			if late := now.Sub(time.Unix(t.NextRun, 0)); late > 10*time.Minute {
				w.LateMin = late.Minutes()
			}
		}
		out = append(out, w)
	}
	return out
}
