package core

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"vpanel/internal/goapp"
	"vpanel/internal/jobs"
	"vpanel/internal/nodert"
	"vpanel/internal/rpc"
)

// Node.js: the versions installed for Node.js projects (Ứng dụng →
// Node.js), and installing a project's packages ("Cài thư viện").

const (
	nodeJobKey     = "node"
	nodeInstallKey = "nodeinstall:"
	nodeJobLimit   = 30 * time.Minute
)

// nodeFallback is offered while nodejs.org cannot be reached.
var nodeFallback = []string{"26", "24", "22"}

func nodeCode(c nodert.Code) rpc.NodeCode {
	return rpc.NodeCode{Files: c.Files, Manifest: c.Manifest, Scripts: c.Scripts, Deps: c.Deps, Lock: c.Lock,
		Modules: c.Modules, Engines: c.Engines, Entry: c.Entry, EntryFound: c.EntryFound}
}

func (c *Core) nodeUsers(ctx context.Context) map[string][]string {
	users := map[string][]string{}
	all, _ := c.allProjects(ctx)
	for _, p := range all {
		if p.s.Runtime == goapp.RuntimeNode {
			users[p.s.Node] = append(users[p.s.Node], p.s.Name)
		}
	}
	return users
}

func (c *Core) nodeInfo(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.NodeInfo, error) {
	out := &rpc.NodeInfo{Dir: nodert.Dir, Installed: []rpc.NodeVersion{}, Available: []string{}, Job: c.jobs.Latest(nodeJobKey)}
	out.Default, out.Foreign = c.node.Default()
	av, err := c.node.Available(ctx)
	if err != nil && !c.dev {
		c.log.Warn("node versions", "err", err)
	}
	out.Available = append(out.Available, av...)
	if len(out.Available) == 0 {
		out.Available = append(out.Available, nodeFallback...)
	}
	users := c.nodeUsers(ctx)
	for _, v := range c.node.Installed() {
		nv := rpc.NodeVersion{Version: v.Full, Major: v.Major, Projects: users[v.Major]}
		if nv.Projects == nil {
			nv.Projects = []string{}
		}
		for _, a := range av {
			if nodert.MajorOf(a) == v.Major && nodert.Newer(a, v.Full) {
				nv.Upgrade = a
			}
		}
		out.Installed = append(out.Installed, nv)
	}
	return out, nil
}

// startNodeJob runs one Node.js install, upgrade or removal at a time.
func (c *Core) startNodeJob(call *rpc.Call, action, major, title string, fn func(ctx context.Context, log jobs.Log) error) (*rpc.JobStartResp, error) {
	actor, ip := "", call.ClientIP
	if call.Session != nil {
		actor = call.Session.Username
	}
	j, err := c.jobs.Start("node", nodeJobKey, title, func(ctx context.Context, log jobs.Log) error {
		ctx, cancel := context.WithTimeout(ctx, nodeJobLimit)
		defer cancel()
		return fn(ctx, log)
	}, func(err error) {
		detail := "Node.js " + major
		if err != nil {
			detail += ": " + firstLineOf(err)
		}
		c.record(context.Background(), &rpc.Call{Meta: rpc.Meta{ClientIP: ip}, Session: &rpc.Session{Username: actor}},
			"node."+action, major, detail, err == nil)
	})
	if errors.Is(err, jobs.ErrBusy) {
		return nil, errJobBusy
	}
	if err != nil {
		return nil, err
	}
	return &rpc.JobStartResp{Job: j}, nil
}

func (c *Core) nodeInstall(ctx context.Context, call *rpc.Call, req *rpc.NodeVersionReq) (*rpc.JobStartResp, error) {
	major := strings.TrimSpace(req.Version)
	if !nodert.ValidMajor(major) {
		return nil, rpc.Invalid("Hãy chọn một phiên bản Node.js từ 22 trở lên")
	}
	if c.node.Full(major) != "" {
		return nil, rpc.Invalid("Node.js " + major + " đã được cài")
	}
	return c.startNodeJob(call, "install", major, "Cài Node.js "+major, func(ctx context.Context, log jobs.Log) error {
		if err := c.node.Install(ctx, log, major); err != nil {
			return err
		}
		// The first version installed is the shell's node, npm and npx.
		if def, foreign := c.node.Default(); def == "" && !foreign {
			if err := c.node.SetDefault(major); err != nil {
				log.Printf("Không đặt được Node.js %s cho Terminal: %v", major, err)
			} else {
				log.Printf("Terminal và SSH dùng Node.js %s: node, npm, npx trong %s", major, nodert.LinkDir)
			}
		}
		return nil
	})
}

// nodeUpgrade installs the newest release of a version; the projects on it
// are restarted to run it.
func (c *Core) nodeUpgrade(ctx context.Context, call *rpc.Call, req *rpc.NodeVersionReq) (*rpc.JobStartResp, error) {
	major := strings.TrimSpace(req.Version)
	if !nodert.ValidMajor(major) || c.node.Full(major) == "" {
		return nil, rpc.Invalid("Node.js " + major + " chưa được cài")
	}
	return c.startNodeJob(call, "upgrade", major, "Cập nhật Node.js "+major, func(ctx context.Context, log jobs.Log) error {
		if err := c.node.Install(ctx, log, major); err != nil {
			return err
		}
		for _, name := range c.nodeUsers(ctx)[major] {
			log.Printf("Khởi động lại %s (nếu đang chạy) để dùng bản mới", name)
			s, _, err := c.loadProject(ctx, name)
			if err != nil {
				continue
			}
			if err := c.apps.TryRestart(ctx, s); err != nil {
				log.Printf("%s: %v", name, err)
			}
		}
		return c.node.Prune(major)
	})
}

func (c *Core) nodeUninstall(ctx context.Context, call *rpc.Call, req *rpc.NodeVersionReq) (*rpc.JobStartResp, error) {
	major := strings.TrimSpace(req.Version)
	if !nodert.ValidMajor(major) || c.node.Full(major) == "" {
		return nil, rpc.Invalid("Node.js " + major + " chưa được cài")
	}
	if users := c.nodeUsers(ctx)[major]; len(users) > 0 {
		sort.Strings(users)
		return nil, rpc.Invalid("Node.js " + major + " đang được project " + strings.Join(users, ", ") + " dùng: đổi phiên bản hoặc xóa các project đó trước")
	}
	return c.startNodeJob(call, "uninstall", major, "Gỡ Node.js "+major, func(_ context.Context, log jobs.Log) error {
		if err := c.node.Uninstall(log, major); err != nil {
			return err
		}
		// The shell's node was this one: the newest left takes its place.
		if def, _ := c.node.Default(); def == major {
			next := ""
			if left := c.node.Installed(); len(left) > 0 {
				next = left[0].Major
			}
			if err := c.node.SetDefault(next); err != nil {
				log.Printf("Không cập nhật được node của Terminal: %v", err)
			}
		}
		return nil
	})
}

// nodeDefault sets the version the server's shell runs as node, npm and npx
// ("" removes the panel's links).
func (c *Core) nodeDefault(ctx context.Context, call *rpc.Call, req *rpc.NodeVersionReq) (*rpc.NodeInfo, error) {
	major := strings.TrimSpace(req.Version)
	if major != "" && (!nodert.ValidMajor(major) || c.node.Full(major) == "") {
		return nil, rpc.Invalid("Node.js " + major + " chưa được cài")
	}
	if err := c.node.SetDefault(major); err != nil {
		c.record(ctx, call, "node.default", major, firstLineOf(err), false)
		return nil, rpc.Invalid(err.Error())
	}
	what := "Terminal dùng Node.js " + major
	if major == "" {
		what = "bỏ node khỏi Terminal"
	}
	c.record(ctx, call, "node.default", major, what, true)
	return c.nodeInfo(ctx, call, &rpc.Empty{})
}

// projectsNodeInstall installs a Node.js project's packages, then restarts
// it (unless it was stopped on purpose).
func (c *Core) projectsNodeInstall(ctx context.Context, call *rpc.Call, req *rpc.ProjectNameReq) (*rpc.JobStartResp, error) {
	s, _, err := c.loadProject(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if s.Runtime != goapp.RuntimeNode {
		return nil, rpc.Invalid("Project này không phải project Node.js")
	}
	if s.Node == "" {
		return nil, rpc.Invalid("Project này không dùng Node.js nên không có thư viện để cài")
	}
	if c.node.Full(s.Node) == "" && !c.dev {
		return nil, rpc.Invalid("Chưa cài Node.js " + s.Node + ": cài trong Ứng dụng → Node.js trước")
	}
	actor, ip := "", call.ClientIP
	if call.Session != nil {
		actor = call.Session.Username
	}
	by := &rpc.Call{Meta: rpc.Meta{ClientIP: ip}, Session: &rpc.Session{Username: actor}}
	j, err := c.jobs.Start("node-install", nodeInstallKey+s.Name, "Cài thư viện cho "+s.Name, func(ctx context.Context, log jobs.Log) error {
		ctx, cancel := context.WithTimeout(ctx, nodeJobLimit)
		defer cancel()
		// Files copied in by root belong to the project again.
		if err := c.apps.FixPermissions(s); err != nil {
			return err
		}
		p := nodert.Project{User: goapp.UserName(s.Name), Dir: c.apps.ExecPath(s.Dir), Node: s.Node, NoScripts: s.NoBuild}
		if err := c.node.Prepare(ctx, log, p); err != nil {
			return err
		}
		if c.dev || !c.unitEnabled(ctx, goapp.UnitName(s.Name)) {
			log.Printf("Project đang dừng: bấm Khởi động khi sẵn sàng")
			return nil
		}
		if err := c.preparePort(ctx, by, s, false); err != nil {
			return err
		}
		log.Printf("Khởi động lại %s", s.Name)
		return c.apps.Action(ctx, s, "restart")
	}, func(err error) {
		detail := ""
		if err != nil {
			detail = firstLineOf(err)
		}
		c.record(context.Background(), by, "project.node_install", s.Name, detail, err == nil)
	})
	if errors.Is(err, jobs.ErrBusy) {
		return nil, rpc.Invalid("Đang cài thư viện cho project này, hãy đợi xong")
	}
	if err != nil {
		return nil, err
	}
	return &rpc.JobStartResp{Job: j}, nil
}
