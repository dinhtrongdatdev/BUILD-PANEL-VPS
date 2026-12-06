package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"vpanel/internal/goapp"
	"vpanel/internal/rpc"
	"vpanel/internal/store"
	"vpanel/internal/validate"
)

// Go projects. Reading (list, status, logs) and start/stop/restart need a
// signed-in session. Anything that changes what code runs on the server or
// as whom (create, settings, upload, rollback, delete) needs the 2FA
// re-check as well.

var errNoProject = rpc.NewError(http.StatusNotFound, "not_found", "Không tìm thấy project")

// projectFail turns an error from the project manager into something the
// administrator can act on. These messages are for a root-level operator.
func projectFail(err error) error {
	var e *rpc.Error
	if errors.As(err, &e) {
		return e
	}
	msg := err.Error()
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	return rpc.NewError(http.StatusBadRequest, "project_error", validate.Clip(msg, 300))
}

func (c *Core) cores() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return max(c.hw.Cores, 1)
}

func (c *Core) loadProject(ctx context.Context, name string) (rpc.ProjectSettings, int64, error) {
	var s rpc.ProjectSettings
	if validate.Name(name) != nil {
		return s, 0, errNoProject
	}
	var raw string
	var created int64
	err := c.db.QueryRowContext(ctx, "SELECT settings, created_at FROM projects WHERE name = ?", name).Scan(&raw, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return s, 0, errNoProject
	}
	if err != nil {
		return s, 0, err
	}
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return s, 0, err
	}
	return s, created, nil
}

// view builds the API representation. full adds the environment (which may
// hold secrets) and the release list.
func (c *Core) view(ctx context.Context, s rpc.ProjectSettings, created int64, full bool) rpc.Project {
	p := rpc.Project{
		ProjectSettings: s,
		User:            goapp.UserName(s.Name),
		Dir:             c.apps.Dir(s.Name),
		CreatedAt:       created,
		Status:          c.apps.Status(ctx, s.Name, s.Port),
		Releases:        []rpc.Release{},
	}
	if p.Args == nil {
		p.Args = []string{}
	}
	if p.Writable == nil {
		p.Writable = []string{}
	}
	if full {
		p.Releases = c.apps.Releases(s.Name)
		if p.Env == nil {
			p.Env = []rpc.EnvVar{}
		}
	} else {
		p.Env = []rpc.EnvVar{}
	}
	return p
}

// portFree reports whether port can be given to project name.
func (c *Core) portFree(ctx context.Context, name string, port int) error {
	if v, ok, _ := c.db.Setting(ctx, store.KeyPanelPort); ok && v == strconv.Itoa(port) {
		return rpc.Invalid("Port này đang là port của panel")
	}
	rows, err := c.db.QueryContext(ctx, "SELECT name, settings FROM projects")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var other, raw string
		if err := rows.Scan(&other, &raw); err != nil {
			return err
		}
		var s rpc.ProjectSettings
		if json.Unmarshal([]byte(raw), &s) == nil && other != name && s.Port == port {
			return rpc.Invalid("Port " + strconv.Itoa(port) + " đã được project " + other + " dùng")
		}
	}
	return rows.Err()
}

func (c *Core) projectsList(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.ProjectListResp, error) {
	rows, err := c.db.QueryContext(ctx, "SELECT settings, created_at FROM projects ORDER BY name")
	if err != nil {
		return nil, err
	}
	type row struct {
		s       rpc.ProjectSettings
		created int64
	}
	var all []row
	for rows.Next() {
		var raw string
		var r row
		if err := rows.Scan(&raw, &r.created); err != nil {
			rows.Close()
			return nil, err
		}
		if json.Unmarshal([]byte(raw), &r.s) == nil {
			all = append(all, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := &rpc.ProjectListResp{Projects: make([]rpc.Project, 0, len(all))}
	used := map[int]bool{}
	for _, r := range all {
		used[r.s.Port] = true
		out.Projects = append(out.Projects, c.view(ctx, r.s, r.created, false))
	}
	if v, ok, _ := c.db.Setting(ctx, store.KeyPanelPort); ok {
		if p, err := strconv.Atoi(v); err == nil {
			used[p] = true
		}
	}
	next := 8081
	for used[next] {
		next++
	}
	c.mu.RLock()
	out.Defaults = rpc.ProjectDefaults{MemoryMaxMB: c.plan.GoApp.MemoryMaxMB, CPUCores: max(c.hw.Cores, 1), NextPort: next}
	c.mu.RUnlock()
	return out, nil
}

func (c *Core) projectsGet(ctx context.Context, _ *rpc.Call, req *rpc.ProjectNameReq) (*rpc.Project, error) {
	s, created, err := c.loadProject(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	p := c.view(ctx, s, created, true)
	return &p, nil
}

func (c *Core) projectsCreate(ctx context.Context, call *rpc.Call, req *rpc.ProjectSettings) (*rpc.Project, error) {
	c.projMu.Lock()
	defer c.projMu.Unlock()
	if err := goapp.Validate(req, c.cores()); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	if _, _, err := c.loadProject(ctx, req.Name); err == nil {
		return nil, rpc.NewError(http.StatusConflict, "exists", "Đã có project tên "+req.Name)
	}
	if err := c.portFree(ctx, req.Name, req.Port); err != nil {
		return nil, err
	}
	if err := c.apps.Create(ctx, *req); err != nil {
		// Leave nothing half-made behind.
		_ = c.apps.Delete(ctx, req.Name)
		c.record(ctx, call, "project.create", req.Name, firstLineOf(err), false)
		return nil, projectFail(err)
	}
	raw, _ := json.Marshal(req)
	created := c.now().Unix()
	if _, err := c.db.ExecContext(ctx, "INSERT INTO projects(name, settings, created_at) VALUES(?, ?, ?)",
		req.Name, string(raw), created); err != nil {
		_ = c.apps.Delete(ctx, req.Name)
		return nil, err
	}
	c.record(ctx, call, "project.create", req.Name,
		"port "+strconv.Itoa(req.Port)+", user "+goapp.UserName(req.Name)+", sandbox "+req.Sandbox, true)
	p := c.view(ctx, *req, created, true)
	return &p, nil
}

func firstLineOf(err error) string {
	s := err.Error()
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

func (c *Core) projectsUpdate(ctx context.Context, call *rpc.Call, req *rpc.ProjectSettings) (*rpc.Project, error) {
	c.projMu.Lock()
	defer c.projMu.Unlock()
	_, created, err := c.loadProject(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if err := goapp.Validate(req, c.cores()); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	if err := c.portFree(ctx, req.Name, req.Port); err != nil {
		return nil, err
	}
	if _, err := c.apps.Apply(ctx, *req); err != nil {
		c.record(ctx, call, "project.update", req.Name, firstLineOf(err), false)
		return nil, projectFail(err)
	}
	raw, _ := json.Marshal(req)
	if _, err := c.db.ExecContext(ctx, "UPDATE projects SET settings = ? WHERE name = ?", string(raw), req.Name); err != nil {
		return nil, err
	}
	c.record(ctx, call, "project.update", req.Name, "port "+strconv.Itoa(req.Port)+", sandbox "+req.Sandbox, true)
	p := c.view(ctx, *req, created, true)
	return &p, nil
}

func (c *Core) projectsDelete(ctx context.Context, call *rpc.Call, req *rpc.ProjectNameReq) (*rpc.Empty, error) {
	c.projMu.Lock()
	defer c.projMu.Unlock()
	if _, _, err := c.loadProject(ctx, req.Name); err != nil {
		return nil, err
	}
	if err := c.apps.Delete(ctx, req.Name); err != nil {
		c.record(ctx, call, "project.delete", req.Name, firstLineOf(err), false)
		return nil, projectFail(err)
	}
	if _, err := c.db.ExecContext(ctx, "DELETE FROM projects WHERE name = ?", req.Name); err != nil {
		return nil, err
	}
	c.record(ctx, call, "project.delete", req.Name, "", true)
	return &rpc.Empty{}, nil
}

func (c *Core) projectsAction(ctx context.Context, call *rpc.Call, req *rpc.ProjectActionReq) (*rpc.ProjectStatus, error) {
	s, _, err := c.loadProject(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if err := c.apps.Action(ctx, req.Name, req.Action); err != nil {
		c.record(ctx, call, "project."+validate.Clip(req.Action, 16), req.Name, firstLineOf(err), false)
		return nil, projectFail(err)
	}
	c.record(ctx, call, "project."+req.Action, req.Name, "", true)
	st := c.apps.Status(ctx, s.Name, s.Port)
	return &st, nil
}

func (c *Core) projectsRollback(ctx context.Context, call *rpc.Call, req *rpc.ProjectRollbackReq) (*rpc.Project, error) {
	c.projMu.Lock()
	defer c.projMu.Unlock()
	s, created, err := c.loadProject(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if _, err := c.apps.Activate(ctx, s, req.Release); err != nil {
		c.record(ctx, call, "project.rollback", req.Name, firstLineOf(err), false)
		return nil, projectFail(err)
	}
	c.record(ctx, call, "project.rollback", req.Name, "bản "+req.Release, true)
	p := c.view(ctx, s, created, true)
	return &p, nil
}

func (c *Core) projectsLogs(ctx context.Context, _ *rpc.Call, req *rpc.ProjectLogsReq) (*rpc.ProjectLogsResp, error) {
	if _, _, err := c.loadProject(ctx, req.Name); err != nil {
		return nil, err
	}
	entries, cursor, err := c.apps.Logs(ctx, req.Name, req.Lines, req.After)
	if err != nil {
		return nil, projectFail(err)
	}
	return &rpc.ProjectLogsResp{Entries: entries, Cursor: cursor}, nil
}

// projectsUpload receives a binary as the raw request body.
func (c *Core) projectsUpload(ctx context.Context, call *rpc.Call, params url.Values, body io.Reader) (any, error) {
	c.projMu.Lock()
	defer c.projMu.Unlock()
	s, _, err := c.loadProject(ctx, params.Get("name"))
	if err != nil {
		return nil, err
	}
	rel, notes, err := c.apps.Upload(ctx, s, body)
	if err != nil && rel.ID == "" {
		c.record(ctx, call, "project.upload", s.Name, firstLineOf(err), false)
		return nil, projectFail(err)
	}
	detail := "bản " + rel.ID + ", " + strconv.FormatInt(rel.Size, 10) + " byte, " + strconv.Itoa(rel.Files) +
		" tệp, chạy " + rel.Exec + ", sha256 " + rel.SHA256
	if err != nil {
		// The binary is in place but the service did not (re)start.
		c.record(ctx, call, "project.upload", s.Name, detail+"; khởi động lỗi: "+firstLineOf(err), false)
		return nil, projectFail(err)
	}
	c.record(ctx, call, "project.upload", s.Name, detail, true)
	if notes == nil {
		notes = []string{}
	}
	return &rpc.ProjectUploadResp{Release: rel, Status: c.apps.Status(ctx, s.Name, s.Port), Notes: notes}, nil
}
