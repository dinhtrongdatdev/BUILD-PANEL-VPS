package core

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"vpanel/internal/goapp"
	"vpanel/internal/nginx"
	"vpanel/internal/procwatch"
	"vpanel/internal/rpc"
	"vpanel/internal/store"
)

// Several copies of one project ("Chạy nhiều bản"): the panel gives each a
// port, starts them, and has the project's websites share their visitors.

// Copies get ports from this range: above what people choose, below what
// the kernel hands to outgoing connections.
const (
	copyPortFirst = 20001
	copyPortLast  = 29999
)

// freeCopyPorts finds n ports no project uses and nothing listens on.
func (c *Core) freeCopyPorts(ctx context.Context, n int) ([]int, error) {
	all, err := c.allProjects(ctx)
	if err != nil {
		return nil, err
	}
	used := map[int]bool{}
	for _, p := range all {
		for _, port := range goapp.Ports(p.s) {
			used[port] = true
		}
	}
	if v, ok, _ := c.db.Setting(ctx, store.KeyPanelPort); ok {
		if p, err := strconv.Atoi(v); err == nil {
			used[p] = true
		}
	}
	if !c.dev {
		for _, s := range procwatch.Sockets() {
			if s.Listen {
				used[int(s.Local.Port())] = true
			}
		}
	}
	var out []int
	for p := copyPortFirst; p <= copyPortLast && len(out) < n; p++ {
		if !used[p] {
			out = append(out, p)
		}
	}
	if len(out) < n {
		return nil, rpc.Invalid("Không còn port trống cho các bản chạy thêm")
	}
	return out, nil
}

func (c *Core) projectsCopies(ctx context.Context, call *rpc.Call, req *rpc.ProjectCopiesReq) (*rpc.Project, error) {
	if req.Copies < 1 || req.Copies > goapp.MaxCopies {
		return nil, rpc.Invalid(fmt.Sprintf("Số bản phải từ 1 đến %d", goapp.MaxCopies))
	}
	c.projMu.Lock()
	defer c.projMu.Unlock()
	prev, created, err := c.loadProject(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	next := prev
	next.CopyPorts = slices.Clone(prev.CopyPorts)
	next.Sticky = req.Sticky && req.Copies > 1
	more := req.Copies - 1 - len(prev.CopyPorts)
	switch {
	case more > 0:
		if why := goapp.CanCopy(prev); why != "" {
			return nil, rpc.Invalid(why)
		}
		if err := c.copiesFit(ctx, prev.Name); err != nil {
			return nil, err
		}
		// Whether the app takes its port from the panel is only known from
		// a running one.
		if st := c.apps.Status(ctx, prev); !c.dev && !st.Listening {
			return nil, rpc.Invalid("Project phải đang chạy và nhận kết nối ở port " + strconv.Itoa(prev.Port) + " thì mới thêm bản được: hãy khởi động nó trước")
		}
		ports, err := c.freeCopyPorts(ctx, more)
		if err != nil {
			return nil, err
		}
		next.CopyPorts = append(next.CopyPorts, ports...)
		if err := c.apps.AddCopies(ctx, prev, next); err != nil {
			c.record(ctx, call, "project.copies", req.Name, firstLineOf(err), false)
			return nil, projectFail(err)
		}
	case more < 0:
		next.CopyPorts = next.CopyPorts[:req.Copies-1]
	case next.Sticky == prev.Sticky:
		p := c.view(ctx, prev, created, true)
		return &p, nil
	}
	if len(next.CopyPorts) == 0 {
		next.CopyPorts = nil
	}
	if err := c.saveProject(ctx, next); err != nil {
		if more > 0 {
			c.apps.RemoveCopies(ctx, next, prev)
		}
		return nil, err
	}
	// The websites first when copies go: nobody is sent to one that stops.
	if err := c.reapplyProjectSites(ctx, req.Name); err != nil {
		_ = c.saveProject(ctx, prev)
		_ = c.reapplyProjectSites(ctx, req.Name)
		if more > 0 {
			c.apps.RemoveCopies(ctx, next, prev)
		}
		c.record(ctx, call, "project.copies", req.Name, firstLineOf(err), false)
		return nil, rpc.Invalid(err.Error())
	}
	if more < 0 {
		c.apps.RemoveCopies(ctx, prev, next)
	}
	what := strconv.Itoa(req.Copies) + " bản"
	if next.Sticky {
		what += ", mỗi khách ở một bản"
	}
	c.record(ctx, call, "project.copies", req.Name, what, true)
	p := c.view(ctx, next, created, true)
	return &p, nil
}

// copiesFit refuses copies nginx could not share the visitors among.
func (c *Core) copiesFit(ctx context.Context, project string) error {
	all, _ := c.allSites(ctx)
	for _, r := range all {
		if r.s.Kind == nginx.KindProject && r.s.Project == project && r.ng.Mode == nginx.ModeFull && r.ng.Full != "" {
			return rpc.Invalid("Website " + r.s.Name + " đang dùng file nginx tự viết nên panel không chia khách cho nhiều bản được")
		}
	}
	return nil
}
