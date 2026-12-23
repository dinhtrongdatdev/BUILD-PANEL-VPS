package core

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"time"

	"vpanel/internal/goapp"
	"vpanel/internal/procwatch"
	"vpanel/internal/rpc"
)

// Before a project starts, its port must be free. A leftover of the project
// itself (the same program, or anything running as its user outside its
// service: typically started by hand over SSH) is stopped; anything else is
// reported with what it is, and stopped only when the administrator asks.

// protectedUnits are never stopped to free a port.
var protectedUnits = []string{"vpanel-", "ssh", "systemd-", "init.scope", "nginx", "mariadb", "mysql",
	"redis", "valkey", "docker", "containerd", "dbus", "cron", "chrony", "unattended-upgrades"}

func protectedUnit(u string) bool {
	for _, p := range protectedUnits {
		if strings.HasPrefix(u, p) {
			return true
		}
	}
	return false
}

func describeHolder(h procwatch.Holder) string {
	name := h.Comm
	if name == "" {
		name = h.Exe
	}
	who := strconv.Itoa(h.UID)
	if u, err := user.LookupId(who); err == nil {
		who = u.Username
	}
	where := "dịch vụ " + h.Unit
	switch {
	case strings.HasPrefix(h.Unit, "session-"):
		where = "chạy tay từ một phiên đăng nhập (SSH)"
	case h.Unit == "" || h.Unit == "/":
		where = "không thuộc dịch vụ nào"
	}
	return fmt.Sprintf("%s (PID %d, user %s, %s)", name, h.PID, who, where)
}

// copyHolders are the processes listening on the ports of the project's
// copies (the project itself is the first) that are not their services.
func (c *Core) copyHolders(s rpc.ProjectSettings) []procwatch.Holder {
	var out []procwatch.Holder
	for _, cp := range goapp.Copies(s) {
		out = append(out, c.holdersOf(cp.Unit, cp.Settings.Port)...)
	}
	return out
}

// holdersOf are the processes listening on a port that are not own's.
func (c *Core) holdersOf(own string, port int) []procwatch.Holder {
	if c.dev || port <= 0 || port > 65535 {
		return nil
	}
	var out []procwatch.Holder
	for _, h := range procwatch.Holders(uint16(port), procwatch.Sockets()) {
		if h.Unit != own {
			out = append(out, h)
		}
	}
	return out
}

// leftover: the project's program, or running as the project's user. A
// Python or Node.js project's program is shared: the process must
// also work in the project's folder and not be another project's service.
func (c *Core) leftover(h procwatch.Holder, s rpc.ProjectSettings) bool {
	exe := strings.TrimSuffix(h.Exe, " (deleted)")
	if s.Runtime != goapp.RuntimeGo {
		if c.ownProgram(s)(exe) && !strings.HasPrefix(h.Unit, "vpanel-app-") &&
			h.Cwd != "" && goapp.Contains(c.apps.ExecPath(s.Dir), h.Cwd) {
			return true
		}
	} else if exe == c.apps.ExecPath(s.Exec) {
		return true
	}
	if u, err := user.Lookup(goapp.UserName(s.Name)); err == nil {
		if uid, err := strconv.Atoi(u.Uid); err == nil && uid == h.UID {
			return true
		}
	}
	return false
}

// stopPID asks a process to stop, then kills it after five seconds.
func stopPID(pid int) {
	p, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	_ = p.Signal(syscall.SIGTERM)
	for i := 0; i < 50; i++ {
		if _, err := os.Stat("/proc/" + strconv.Itoa(pid)); err != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = p.Signal(syscall.SIGKILL)
	time.Sleep(200 * time.Millisecond)
}

func errPortBusy(port int, holders []procwatch.Holder) error {
	var d []string
	for _, h := range holders {
		d = append(d, describeHolder(h))
	}
	return rpc.NewError(http.StatusConflict, "port_busy", fmt.Sprintf(
		"Port %d đang bị chiếm bởi %s. Bấm “Giải phóng port” để dừng nó, hoặc đổi port của project.", port, strings.Join(d, "; ")))
}

// preparePort frees the project's port of its own leftovers. Anything else
// on it is an error, unless force, which stops it too (never a system
// service).
func (c *Core) preparePort(ctx context.Context, call *rpc.Call, s rpc.ProjectSettings, force bool) error {
	for _, cp := range goapp.Copies(s) {
		if err := c.prepareCopyPort(ctx, call, cp, force); err != nil {
			return err
		}
	}
	return nil
}

func (c *Core) prepareCopyPort(ctx context.Context, call *rpc.Call, cp goapp.Copy, force bool) error {
	s := cp.Settings
	var others []procwatch.Holder
	for _, h := range c.holdersOf(cp.Unit, s.Port) {
		if c.leftover(h, s) && !protectedUnit(h.Unit) {
			stopPID(h.PID)
			c.record(ctx, call, "project.free_port", s.Name, "dừng tiến trình sót lại đang giữ port: "+describeHolder(h), true)
			continue
		}
		others = append(others, h)
	}
	if len(others) == 0 {
		return nil
	}
	if !force {
		return errPortBusy(s.Port, others)
	}
	for _, h := range others {
		if protectedUnit(h.Unit) || h.PID <= 1 {
			return rpc.Invalid(fmt.Sprintf("Port %d đang được %s dùng: đây là dịch vụ hệ thống, panel không dừng nó. Hãy đổi port của project.", s.Port, describeHolder(h)))
		}
	}
	for _, h := range others {
		stopPID(h.PID)
		c.record(ctx, call, "project.free_port", s.Name, "dừng tiến trình đang chiếm port: "+describeHolder(h), true)
	}
	if rest := c.holdersOf(cp.Unit, s.Port); len(rest) > 0 {
		return errPortBusy(s.Port, rest)
	}
	return nil
}

// projectsFreePort stops whatever holds the project's port and starts the
// project.
func (c *Core) projectsFreePort(ctx context.Context, call *rpc.Call, req *rpc.ProjectNameReq) (*rpc.ProjectStatus, error) {
	c.projMu.Lock()
	defer c.projMu.Unlock()
	s, _, err := c.loadProject(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if err := c.preparePort(ctx, call, s, true); err != nil {
		return nil, err
	}
	if err := c.apps.Action(ctx, s, "restart"); err != nil {
		return nil, projectFail(err)
	}
	c.recordBinary(ctx, s)
	st := c.apps.Status(ctx, s)
	return &st, nil
}

// listenPorts are the ports the project's processes listen on.
func listenPorts(unit string) []int {
	out := []int{}
	seen := map[int]bool{}
	for _, cn := range procwatch.Unit(unit, procwatch.Sockets()).Conns {
		if p := int(cn.Local.Port()); cn.Listen && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}
