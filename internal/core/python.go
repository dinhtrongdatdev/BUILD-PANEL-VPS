package core

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"vpanel/internal/goapp"
	"vpanel/internal/jobs"
	"vpanel/internal/pyrt"
	"vpanel/internal/rpc"
)

// Python: the versions installed for Python projects (Ứng dụng → Python),
// and preparing a project's environment ("Cài thư viện").

const (
	pythonJobKey   = "python"
	pyInstallKey   = "pyinstall:"
	pythonJobLimit = 30 * time.Minute
)

// pythonFallback is offered before uv is installed (it lists the exact
// releases once it is).
var pythonFallback = []string{"3.14", "3.13", "3.12", "3.11"}

func (c *Core) pythonUsers(ctx context.Context) map[string][]string {
	users := map[string][]string{}
	all, _ := c.allProjects(ctx)
	for _, p := range all {
		if p.s.Runtime == goapp.RuntimePython {
			users[p.s.Python] = append(users[p.s.Python], p.s.Name)
		}
	}
	return users
}

func (c *Core) pythonInfo(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.PythonInfo, error) {
	out := &rpc.PythonInfo{UV: c.py.UV(), UVWanted: pyrt.UVVersion, Dir: pyrt.PythonDir,
		Installed: []rpc.PythonVersion{}, Available: []string{}, Job: c.jobs.Latest(pythonJobKey)}
	if out.UV != "" {
		if av, err := c.py.Available(ctx); err == nil {
			out.Available = av
		} else {
			c.log.Warn("python versions", "err", err)
		}
	}
	if len(out.Available) == 0 {
		out.Available = append(out.Available, pythonFallback...)
	}
	users := c.pythonUsers(ctx)
	for _, v := range c.py.Installed() {
		pv := rpc.PythonVersion{Version: v.Full, Minor: v.Minor, Projects: users[v.Minor]}
		if pv.Projects == nil {
			pv.Projects = []string{}
		}
		for _, a := range out.Available {
			if pyrt.MinorOf(a) == v.Minor && pyrt.Newer(a, v.Full) {
				pv.Upgrade = a
			}
		}
		out.Installed = append(out.Installed, pv)
	}
	return out, nil
}

// startPythonJob runs one Python install, upgrade or removal at a time.
func (c *Core) startPythonJob(call *rpc.Call, action, minor, title string, fn func(ctx context.Context, log jobs.Log) error) (*rpc.JobStartResp, error) {
	actor, ip := "", call.ClientIP
	if call.Session != nil {
		actor = call.Session.Username
	}
	j, err := c.jobs.Start("python", pythonJobKey, title, func(ctx context.Context, log jobs.Log) error {
		ctx, cancel := context.WithTimeout(ctx, pythonJobLimit)
		defer cancel()
		return fn(ctx, log)
	}, func(err error) {
		detail := "Python " + minor
		if err != nil {
			detail += ": " + firstLineOf(err)
		}
		c.record(context.Background(), &rpc.Call{Meta: rpc.Meta{ClientIP: ip}, Session: &rpc.Session{Username: actor}},
			"python."+action, minor, detail, err == nil)
	})
	if errors.Is(err, jobs.ErrBusy) {
		return nil, errJobBusy
	}
	if err != nil {
		return nil, err
	}
	return &rpc.JobStartResp{Job: j}, nil
}

func (c *Core) pythonInstall(ctx context.Context, call *rpc.Call, req *rpc.PythonVersionReq) (*rpc.JobStartResp, error) {
	minor := strings.TrimSpace(req.Version)
	if !pyrt.ValidMinor(minor) {
		return nil, rpc.Invalid("Hãy chọn một phiên bản Python từ 3.11 trở lên")
	}
	if c.py.IsInstalled(minor) {
		return nil, rpc.Invalid("Python " + minor + " đã được cài")
	}
	return c.startPythonJob(call, "install", minor, "Cài Python "+minor, func(ctx context.Context, log jobs.Log) error {
		return c.py.Install(ctx, log, minor)
	})
}

// pythonUpgrade installs the newest release of a version; the projects on
// it are restarted to run it.
func (c *Core) pythonUpgrade(ctx context.Context, call *rpc.Call, req *rpc.PythonVersionReq) (*rpc.JobStartResp, error) {
	minor := strings.TrimSpace(req.Version)
	if !pyrt.ValidMinor(minor) || !c.py.IsInstalled(minor) {
		return nil, rpc.Invalid("Python " + minor + " chưa được cài")
	}
	return c.startPythonJob(call, "upgrade", minor, "Cập nhật Python "+minor, func(ctx context.Context, log jobs.Log) error {
		if err := c.py.Upgrade(ctx, log, minor); err != nil {
			return err
		}
		for _, name := range c.pythonUsers(ctx)[minor] {
			log.Printf("Khởi động lại %s (nếu đang chạy) để dùng bản mới", name)
			s, _, err := c.loadProject(ctx, name)
			if err != nil {
				continue
			}
			if err := c.apps.TryRestart(ctx, s); err != nil {
				log.Printf("%s: %v", name, err)
			}
		}
		return nil
	})
}

func (c *Core) pythonUninstall(ctx context.Context, call *rpc.Call, req *rpc.PythonVersionReq) (*rpc.JobStartResp, error) {
	minor := strings.TrimSpace(req.Version)
	if !pyrt.ValidMinor(minor) || !c.py.IsInstalled(minor) {
		return nil, rpc.Invalid("Python " + minor + " chưa được cài")
	}
	if users := c.pythonUsers(ctx)[minor]; len(users) > 0 {
		sort.Strings(users)
		return nil, rpc.Invalid("Python " + minor + " đang được project " + strings.Join(users, ", ") + " dùng: đổi phiên bản hoặc xóa các project đó trước")
	}
	return c.startPythonJob(call, "uninstall", minor, "Gỡ Python "+minor, func(ctx context.Context, log jobs.Log) error {
		return c.py.Uninstall(ctx, log, minor)
	})
}

// projectsPyInstall prepares a Python project's environment and installs
// its packages, then restarts it (unless it was stopped on purpose).
func (c *Core) projectsPyInstall(ctx context.Context, call *rpc.Call, req *rpc.ProjectNameReq) (*rpc.JobStartResp, error) {
	s, _, err := c.loadProject(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if s.Runtime != goapp.RuntimePython {
		return nil, rpc.Invalid("Chỉ project Python mới cài thư viện")
	}
	if !c.py.IsInstalled(s.Python) && !c.dev {
		return nil, rpc.Invalid("Chưa cài Python " + s.Python + ": cài trong Ứng dụng → Python trước")
	}
	actor, ip := "", call.ClientIP
	if call.Session != nil {
		actor = call.Session.Username
	}
	server := ""
	if s.Start == goapp.StartGunicorn || s.Start == goapp.StartUvicorn {
		server = s.Start
	}
	j, err := c.jobs.Start("python-install", pyInstallKey+s.Name, "Cài thư viện cho "+s.Name, func(ctx context.Context, log jobs.Log) error {
		ctx, cancel := context.WithTimeout(ctx, pythonJobLimit)
		defer cancel()
		// Files copied in by root belong to the project again.
		if err := c.apps.FixPermissions(s); err != nil {
			return err
		}
		p := pyrt.Project{User: goapp.UserName(s.Name), Dir: c.apps.ExecPath(s.Dir), Python: s.Python, Server: server, NoBuild: s.NoBuild}
		if err := c.py.Prepare(ctx, log, p); err != nil {
			return err
		}
		if c.dev || !c.unitEnabled(ctx, goapp.UnitName(s.Name)) {
			log.Printf("Project đang dừng: bấm Khởi động khi sẵn sàng")
			return nil
		}
		if err := c.preparePort(ctx, &rpc.Call{Meta: rpc.Meta{ClientIP: ip}, Session: &rpc.Session{Username: actor}}, s, false); err != nil {
			return err
		}
		log.Printf("Khởi động lại %s", s.Name)
		return c.apps.Action(ctx, s, "restart")
	}, func(err error) {
		detail := ""
		if err != nil {
			detail = firstLineOf(err)
		}
		c.record(context.Background(), &rpc.Call{Meta: rpc.Meta{ClientIP: ip}, Session: &rpc.Session{Username: actor}},
			"project.python_install", s.Name, detail, err == nil)
	})
	if errors.Is(err, jobs.ErrBusy) {
		return nil, rpc.Invalid("Đang cài thư viện cho project này, hãy đợi xong")
	}
	if err != nil {
		return nil, err
	}
	return &rpc.JobStartResp{Job: j}, nil
}
