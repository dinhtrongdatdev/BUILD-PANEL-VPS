package rpc

import (
	"strconv"

	"vpanel/internal/schedule"
)

// ---- scheduled tasks (cron) ----

const (
	MTasksList    = "Tasks.List"    // GET  /api/tasks
	MTasksGet     = "Tasks.Get"     // GET  /api/tasks/{id}
	MTasksCreate  = "Tasks.Create"  // POST /api/tasks
	MTasksUpdate  = "Tasks.Update"  // POST /api/tasks/{id}
	MTasksDelete  = "Tasks.Delete"  // POST /api/tasks/{id}/delete
	MTasksToggle  = "Tasks.Toggle"  // POST /api/tasks/{id}/toggle
	MTasksRun     = "Tasks.Run"     // POST /api/tasks/{id}/run
	MTasksRunLog  = "Tasks.RunLog"  // GET  /api/tasks/{id}/runs/{run}
	MTasksPreview = "Tasks.Preview" // POST /api/tasks/preview
)

// Kinds of task.
const (
	TaskShell   = "shell"   // a bash command, run as TaskSettings.RunAs
	TaskURL     = "url"     // an HTTP request
	TaskBuiltin = "builtin" // one of the panel's own actions

	TaskBackupFiles   = "backup_files"   // folders of /www/wwwroot into a .tar.gz
	TaskBackupMariaDB = "backup_mariadb" // one .sql.gz per database
)

// Builtin actions (TaskSettings.Action).
const (
	TaskProjectRestart = "project_restart" // Target: project name
	TaskServiceRestart = "service_restart" // Target: nginx, mariadb or redis
	TaskCleanFiles     = "clean_files"     // Target: folder in /www/wwwroot; Days, Pattern
)

// Run states.
const (
	RunRunning = "running"
	RunOK      = "ok"
	RunFailed  = "failed"
	RunSkipped = "skipped" // due while the previous run was still going
)

// TaskSettings is what the administrator sets. Which fields matter depends
// on Kind; the others are empty.
type TaskSettings struct {
	ID       int64         `json:"id"`
	Name     string        `json:"name"`
	Kind     string        `json:"kind"`
	Schedule schedule.Spec `json:"schedule"`
	Enabled  bool          `json:"enabled"`
	// shell: RunAs is the account the command runs as: one of the names
	// Files.Owners returns (root, www-data, a project's account). Empty in
	// a task saved before the field existed, which runs as root.
	Command string `json:"command"`
	RunAs   string `json:"run_as"`
	// url: Method is GET or POST.
	URL    string `json:"url"`
	Method string `json:"method"`
	// AllowLocal lets a url task reach this machine and private networks.
	// The core sets it, never the caller: only a save made with the 2FA
	// re-check grants it.
	AllowLocal bool `json:"allow_local"`
	// builtin
	Action  string `json:"action"`
	Target  string `json:"target"`
	Days    int    `json:"days"`
	Pattern string `json:"pattern"`
	// backup_files: folders or files in /www/wwwroot, and name patterns
	// left out ("node_modules", "*.log", "storage/logs").
	Sources []string `json:"sources"`
	Exclude []string `json:"exclude"`
	// backup_mariadb: empty = every application database.
	Databases []string `json:"databases"`
	// Backups: how many copies are kept (per database), the remote storages
	// each copy also goes to, and whether this VPS keeps one too.
	Keep      int     `json:"keep"`
	Targets   []int64 `json:"targets"`
	KeepLocal bool    `json:"keep_local"`
	// TimeoutSec bounds one run; 0 = the default for the kind.
	TimeoutSec int `json:"timeout_sec"`
}

func (r *TaskSettings) SetName(n string) { r.ID = parseID(n) }

// Task is a task with what is known about its runs.
type Task struct {
	TaskSettings
	// Describe is the schedule in words.
	Describe  string `json:"describe"`
	NextRun   int64  `json:"next_run"`
	LastRun   int64  `json:"last_run"`
	LastState string `json:"last_state"`
	LastError string `json:"last_error"`
	// LastOK is when a run last succeeded.
	LastOK    int64 `json:"last_ok"`
	Running   bool  `json:"running"`
	CreatedAt int64 `json:"created_at"`
}

type TasksResp struct {
	Tasks []Task `json:"tasks"`
	// Timezone is the server's, in which schedules are read.
	Timezone string `json:"timezone"`
}

// TaskRun is one run of a task. Trigger is schedule, manual or catchup.
type TaskRun struct {
	ID       int64  `json:"id"`
	TaskID   int64  `json:"task_id"`
	Started  int64  `json:"started"`
	Finished int64  `json:"finished"`
	State    string `json:"state"`
	Trigger  string `json:"trigger"`
	Error    string `json:"error"`
}

type TaskDetail struct {
	Task Task      `json:"task"`
	Runs []TaskRun `json:"runs"`
}

type TaskIDReq struct {
	ID int64 `json:"id"`
}

func (r *TaskIDReq) SetName(n string) { r.ID = parseID(n) }

type TaskToggleReq struct {
	ID      int64 `json:"id"`
	Enabled bool  `json:"enabled"`
}

func (r *TaskToggleReq) SetName(n string) { r.ID = parseID(n) }

type TaskRunReq struct {
	ID  int64 `json:"id"`
	Run int64 `json:"run"`
}

// TaskRunLog is a run with the tail of its output (live while it runs).
type TaskRunLog struct {
	Run TaskRun `json:"run"`
	Log string  `json:"log"`
}

type TaskRunResp struct {
	Run TaskRun `json:"run"`
}

type TaskPreviewReq struct {
	Schedule schedule.Spec `json:"schedule"`
}

// TaskPreviewResp: Next are the coming run times, formatted in the server's
// timezone ("2026-12-12 03:00").
type TaskPreviewResp struct {
	Describe string   `json:"describe"`
	Next     []string `json:"next"`
	Timezone string   `json:"timezone"`
}

// parseID reads an id from a URL path; anything invalid becomes 0, which
// names no task.
func parseID(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
