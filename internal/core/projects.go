package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"vpanel/internal/goapp"
	"vpanel/internal/nodert"
	"vpanel/internal/pyrt"
	"vpanel/internal/rpc"
	"vpanel/internal/store"
	"vpanel/internal/validate"
)

// Go projects, aaPanel style. Reading (list, status, logs) and
// start/stop/restart need a signed-in session. Anything that changes what
// runs on the server or as whom (create, settings, permissions, delete)
// needs the 2FA re-check as well.

var errNoProject = rpc.NewError(http.StatusNotFound, "not_found", "Không tìm thấy project")

// projectFail turns an error from the project manager into something the
// administrator can act on.
func projectFail(err error) error {
	var e *rpc.Error
	if errors.As(err, &e) {
		return e
	}
	return rpc.NewError(http.StatusBadRequest, "project_error", validate.Clip(firstLineOf(err), 300))
}

func firstLineOf(err error) string {
	s := err.Error()
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

func (c *Core) cores() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return max(c.hw.Cores, 1)
}

type projectRow struct {
	s       rpc.ProjectSettings
	created int64
}

func (c *Core) allProjects(ctx context.Context) ([]projectRow, error) {
	rows, err := c.db.QueryContext(ctx, "SELECT settings, created_at FROM projects ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []projectRow
	for rows.Next() {
		var raw string
		var r projectRow
		if err := rows.Scan(&raw, &r.created); err != nil {
			return nil, err
		}
		if json.Unmarshal([]byte(raw), &r.s) == nil {
			out = append(out, r)
		}
	}
	return out, rows.Err()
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

func (c *Core) saveProject(ctx context.Context, s rpc.ProjectSettings) error {
	raw, _ := json.Marshal(s)
	_, err := c.db.ExecContext(ctx, "UPDATE projects SET settings = ? WHERE name = ?", string(raw), s.Name)
	return err
}

// view builds the API representation. full adds the environment (which may
// hold secrets).
func (c *Core) view(ctx context.Context, s rpc.ProjectSettings, created int64, full bool) rpc.Project {
	return c.viewWith(s, created, full, c.apps.Status(ctx, s))
}

// viewWith is view with the project's live state already read.
func (c *Core) viewWith(s rpc.ProjectSettings, created int64, full bool, st rpc.ProjectStatus) rpc.Project {
	p := rpc.Project{
		ProjectSettings: s,
		User:            goapp.UserName(s.Name),
		CreatedAt:       created,
		Status:          st,
	}
	p.Status.ListenPorts = []int{}
	if full && !c.dev {
		// What actually listens: the project's own ports, and whatever else
		// holds the port it should have.
		p.Status.ListenPorts = listenPorts(goapp.UnitName(s.Name))
		var others []string
		for _, h := range c.copyHolders(s) {
			others = append(others, describeHolder(h))
		}
		p.Status.PortBusy = strings.Join(others, "; ")
	}
	if p.Args == nil {
		p.Args = []string{}
	}
	if s.Runtime == goapp.RuntimePython {
		dir := c.apps.ExecPath(s.Dir)
		p.VenvPython = pyrt.VenvVersion(dir)
		app := s.App
		if s.Start == goapp.StartCommand {
			app = ""
		}
		code := rpc.PythonCode(pyrt.Inspect(dir, app, s.Args))
		p.Code = &code
		p.Job = c.jobs.Latest(pyInstallKey + s.Name)
		if p.Writable == nil {
			p.Writable = []string{}
		}
	}
	if s.Runtime == goapp.RuntimeNode {
		var args []string
		if s.Start == goapp.StartCommand {
			args = s.Args
		}
		code := nodeCode(nodert.Inspect(c.apps.ExecPath(s.Dir), args))
		p.NodeCode = &code
		p.NodeVersion = c.node.Full(s.Node)
		p.Job = c.jobs.Latest(nodeInstallKey + s.Name)
		if p.Writable == nil {
			p.Writable = []string{}
		}
	}
	if !full || p.Env == nil {
		p.Env = []rpc.EnvVar{}
	}
	return p
}

// checkConflicts refuses a port or folder another project already uses.
func (c *Core) checkConflicts(ctx context.Context, s rpc.ProjectSettings) error {
	if v, ok, _ := c.db.Setting(ctx, store.KeyPanelPort); ok && v == strconv.Itoa(s.Port) {
		return rpc.Invalid("Port này đang là port của panel")
	}
	if slices.Contains(s.CopyPorts, s.Port) {
		return rpc.Invalid("Port " + strconv.Itoa(s.Port) + " đang do một bản khác của project này dùng")
	}
	all, err := c.allProjects(ctx)
	if err != nil {
		return err
	}
	for _, o := range all {
		if o.s.Name == s.Name {
			continue
		}
		if slices.Contains(goapp.Ports(o.s), s.Port) {
			return rpc.Invalid("Port " + strconv.Itoa(s.Port) + " đã được project " + o.s.Name + " dùng")
		}
		if o.s.Dir != "" && (goapp.Contains(o.s.Dir, s.Dir) || goapp.Contains(s.Dir, o.s.Dir)) {
			return rpc.Invalid("Thư mục chạy trùng hoặc lồng với thư mục của project " + o.s.Name + " (" + o.s.Dir + ")")
		}
	}
	return nil
}

// projectsList lists the Go projects, the Python ones (Runtime "python"),
// the Node.js ones ("node") or all of them ("all").
func (c *Core) projectsList(ctx context.Context, _ *rpc.Call, req *rpc.ProjectListReq) (*rpc.ProjectListResp, error) {
	switch req.Runtime {
	case "", goapp.RuntimePython, goapp.RuntimeNode, "all":
	default:
		return nil, rpc.Invalid("Loại project không hợp lệ")
	}
	all, err := c.allProjects(ctx)
	if err != nil {
		return nil, err
	}
	out := &rpc.ProjectListResp{Projects: make([]rpc.Project, 0, len(all))}
	used := map[int]bool{}
	var shown []projectRow
	var settings []rpc.ProjectSettings
	for _, r := range all {
		for _, p := range goapp.Ports(r.s) {
			used[p] = true
		}
		if req.Runtime == "all" || r.s.Runtime == req.Runtime {
			shown, settings = append(shown, r), append(settings, r.s)
		}
	}
	for i, st := range c.apps.Statuses(ctx, settings) {
		out.Projects = append(out.Projects, c.viewWith(shown[i].s, shown[i].created, false, st))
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
	out.Defaults = rpc.ProjectDefaults{MemoryMaxMB: c.plan.GoApp.MemoryMaxMB, CPUCores: max(c.hw.Cores, 1), NextPort: next, Root: goapp.Root}
	c.mu.RUnlock()
	out.Defaults.Pythons = []string{}
	for _, v := range c.py.Installed() {
		out.Defaults.Pythons = append(out.Defaults.Pythons, v.Minor)
	}
	out.Defaults.Nodes = []string{}
	for _, v := range c.node.Installed() {
		out.Defaults.Nodes = append(out.Defaults.Nodes, v.Major)
	}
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

func describe(s rpc.ProjectSettings) string {
	if s.Runtime == goapp.RuntimePython {
		what := s.Start + " " + s.App
		if s.Start == goapp.StartCommand {
			what = "python " + strings.Join(s.Args, " ")
		}
		return "Python " + s.Python + ", " + what + " trong " + s.Dir + ", port " + strconv.Itoa(s.Port) + ", sandbox " + s.Sandbox
	}
	if s.Runtime == goapp.RuntimeNode {
		what := "script " + s.App
		if s.Start == goapp.StartCommand {
			what = "node " + strings.Join(s.Args, " ")
		}
		if s.Start == goapp.StartShell {
			what = "lệnh “" + validate.Clip(s.Command, 200) + "”"
		}
		with := "Node.js " + s.Node
		if s.Node == "" {
			with = "không dùng Node.js"
		}
		return with + ", " + what + " trong " + s.Dir + ", port " + strconv.Itoa(s.Port) + ", sandbox " + s.Sandbox
	}
	return "chạy " + s.Exec + " trong " + s.Dir + ", port " + strconv.Itoa(s.Port) + ", sandbox " + s.Sandbox
}

// changedIn names the limits an update changed: what most often explains
// trouble right after it.
func changedIn(a, b rpc.ProjectSettings) string {
	out := ""
	limit := func(name string, x, y int, unit string) {
		text := func(n int) string {
			if n == 0 {
				return "không giới hạn"
			}
			return strconv.Itoa(n) + unit
		}
		if x != y {
			out += name + " " + text(x) + " → " + text(y) + "; "
		}
	}
	limit("RAM", a.MemoryMaxMB, b.MemoryMaxMB, " MB")
	limit("CPU", a.CPUQuotaPct, b.CPUQuotaPct, "%")
	limit("port", a.Port, b.Port, "")
	limit("số worker", a.Workers, b.Workers, "")
	if !slices.Equal(a.Env, b.Env) {
		out += "đổi biến môi trường; "
	}
	return out
}

func (c *Core) projectsCreate(ctx context.Context, call *rpc.Call, req *rpc.ProjectSettings) (*rpc.Project, error) {
	c.projMu.Lock()
	defer c.projMu.Unlock()
	req.CopyPorts, req.Sticky = nil, false // projectsCopies sets them
	if err := goapp.Validate(req, c.cores()); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	if _, _, err := c.loadProject(ctx, req.Name); err == nil {
		return nil, rpc.NewError(http.StatusConflict, "exists", "Đã có project tên "+req.Name)
	}
	if err := c.checkConflicts(ctx, *req); err != nil {
		return nil, err
	}
	if err := c.preparePort(ctx, call, *req, false); err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(req)
	created := c.now().Unix()
	if _, err := c.db.ExecContext(ctx, "INSERT INTO projects(name, settings, created_at) VALUES(?, ?, ?)",
		req.Name, string(raw), created); err != nil {
		return nil, err
	}
	c.openFolderOf(ctx, req.Exec, req.Name)
	if err := c.apps.Create(ctx, *req); err != nil {
		// Leave nothing half-made behind (the folder and its files stay).
		_ = c.apps.Delete(ctx, *req)
		_, _ = c.db.ExecContext(ctx, "DELETE FROM projects WHERE name = ?", req.Name)
		c.record(ctx, call, "project.create", req.Name, firstLineOf(err), false)
		return nil, projectFail(err)
	}
	c.closeFolder(ctx, *req)
	c.record(ctx, call, "project.create", req.Name, describe(*req)+", user "+goapp.UserName(req.Name), true)
	c.recordBinary(ctx, *req)
	p := c.view(ctx, *req, created, true)
	return &p, nil
}

func (c *Core) projectsUpdate(ctx context.Context, call *rpc.Call, req *rpc.ProjectSettings) (*rpc.Project, error) {
	c.projMu.Lock()
	defer c.projMu.Unlock()
	prev, created, err := c.loadProject(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	req.CopyPorts, req.Sticky = prev.CopyPorts, prev.Sticky
	if err := goapp.Validate(req, c.cores()); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	if why := goapp.CanCopy(*req); why != "" && len(req.CopyPorts) > 0 {
		return nil, rpc.Invalid("Project đang chạy nhiều bản: đưa về 1 bản trước. " + why)
	}
	if err := c.checkConflicts(ctx, *req); err != nil {
		return nil, err
	}
	if err := c.preparePort(ctx, call, *req, false); err != nil {
		return nil, err
	}
	c.openFolderOf(ctx, req.Exec, req.Name)
	if err := c.apps.Apply(ctx, prev, *req); err != nil {
		c.record(ctx, call, "project.update", req.Name, firstLineOf(err), false)
		return nil, projectFail(err)
	}
	if err := c.saveProject(ctx, *req); err != nil {
		return nil, err
	}
	if prev.Dir != req.Dir {
		c.closeFolder(ctx, *req)
	}
	c.record(ctx, call, "project.update", req.Name, changedIn(prev, *req)+describe(*req), true)
	c.recordBinary(ctx, *req)
	if prev.Port != req.Port {
		_ = c.reapplyProjectSites(ctx, req.Name)
	}
	p := c.view(ctx, *req, created, true)
	return &p, nil
}

func (c *Core) projectsFixPerms(ctx context.Context, call *rpc.Call, req *rpc.ProjectNameReq) (*rpc.Project, error) {
	s, created, err := c.loadProject(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if err := c.apps.FixPermissions(s); err != nil {
		c.record(ctx, call, "project.fix_permissions", s.Name, firstLineOf(err), false)
		return nil, projectFail(err)
	}
	c.closeFolder(ctx, s)
	c.record(ctx, call, "project.fix_permissions", s.Name, s.Dir+" → "+goapp.UserName(s.Name), true)
	p := c.view(ctx, s, created, true)
	return &p, nil
}

func (c *Core) projectsDelete(ctx context.Context, call *rpc.Call, req *rpc.ProjectNameReq) (*rpc.Empty, error) {
	c.projMu.Lock()
	defer c.projMu.Unlock()
	s, _, err := c.loadProject(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if used := c.sitesForProject(ctx, req.Name); len(used) > 0 {
		return nil, rpc.Invalid("Project đang được website " + strings.Join(used, ", ") + " dùng: xóa hoặc đổi website đó trước")
	}
	if err := c.apps.Delete(ctx, s); err != nil {
		c.record(ctx, call, "project.delete", req.Name, firstLineOf(err), false)
		return nil, projectFail(err)
	}
	if _, err := c.db.ExecContext(ctx, "DELETE FROM projects WHERE name = ?", req.Name); err != nil {
		return nil, err
	}
	_ = c.removeRedisUser(ctx, req.Name) // its Redis user goes with it
	_, _ = c.db.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", binKey(req.Name))
	c.dropWatch(ctx, watchProject, req.Name)
	c.record(ctx, call, "project.delete", req.Name, "thư mục "+s.Dir+" được giữ lại", true)
	return &rpc.Empty{}, nil
}

func (c *Core) projectsAction(ctx context.Context, call *rpc.Call, req *rpc.ProjectActionReq) (*rpc.ProjectStatus, error) {
	s, _, err := c.loadProject(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if req.Action == "start" || req.Action == "restart" {
		if err := c.preparePort(ctx, call, s, false); err != nil {
			return nil, err
		}
	}
	if err := c.apps.Action(ctx, s, req.Action); err != nil {
		c.record(ctx, call, "project."+validate.Clip(req.Action, 16), req.Name, firstLineOf(err), false)
		return nil, projectFail(err)
	}
	c.record(ctx, call, "project."+req.Action, req.Name, "", true)
	if req.Action != "stop" {
		c.recordBinary(ctx, s)
	}
	st := c.apps.Status(ctx, s)
	return &st, nil
}

func (c *Core) projectsLogs(ctx context.Context, _ *rpc.Call, req *rpc.ProjectLogsReq) (*rpc.ProjectLogsResp, error) {
	s, _, err := c.loadProject(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	entries, cursor, err := c.apps.Logs(ctx, s, req.Lines, req.After)
	if err != nil {
		return nil, projectFail(err)
	}
	return &rpc.ProjectLogsResp{Entries: entries, Cursor: cursor}, nil
}

// migrateProjects moves projects made by 0.2 to the aaPanel-style layout.
func (c *Core) migrateProjects(ctx context.Context) {
	all, err := c.allProjects(ctx)
	if err != nil {
		c.log.Error("migrate projects: list", "err", err)
		return
	}
	for _, r := range all {
		if !goapp.IsLegacy(r.s) {
			continue
		}
		s, err := c.apps.Migrate(ctx, r.s, goapp.LegacyRoot)
		if err != nil {
			c.log.Error("migrate project", "name", r.s.Name, "err", err)
			c.record(ctx, nil, "project.migrate", r.s.Name, firstLineOf(err), false)
			continue
		}
		if err := c.saveProject(ctx, s); err != nil {
			c.log.Error("migrate project: save", "name", s.Name, "err", err)
			continue
		}
		if err := c.apps.FinishMigration(s.Name, goapp.LegacyRoot); err != nil {
			c.log.Warn("migrate project: remove old layout", "name", s.Name, "err", err)
		}
		c.record(ctx, nil, "project.migrate", s.Name, "chuyển sang "+s.Dir+", chạy "+s.Exec, true)
		c.log.Info("project migrated", "name", s.Name, "dir", s.Dir, "exec", s.Exec)
	}
}
