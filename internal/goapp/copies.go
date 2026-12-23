package goapp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"slices"
	"strconv"
	"time"

	"vpanel/internal/rpc"
)

// More copies of one app. Each is a service of its own with the same
// program, account, sandbox and limits, on its own port; nginx shares the
// visitors among them. Copies are restarted one after the other, so the
// website goes on answering while the app is updated.

// MaxCopies of one project.
const MaxCopies = 16

// CanCopy explains why a project cannot run in several copies, or returns
// "".
func CanCopy(s rpc.ProjectSettings) string {
	if s.Runtime == RuntimePython && s.Start != StartCommand {
		return "Project Python chạy bằng " + s.Start + " đã tự chia ra nhiều worker: tăng số worker ở Cài đặt"
	}
	return ""
}

// CopyUnitName is the unit of copy n (2 is the first one beside the
// project's own). "." is not allowed in a project's name, so it cannot be
// the unit of another project.
func CopyUnitName(name string, n int) string {
	return "vpanel-app-" + name + "." + strconv.Itoa(n) + ".service"
}

// Copy is one of a project's services.
type Copy struct {
	N        int // 1 is the project itself
	Unit     string
	Settings rpc.ProjectSettings // with this copy's port
}

// Copies are the services of a project, the project's own first.
func Copies(s rpc.ProjectSettings) []Copy {
	out := []Copy{{1, UnitName(s.Name), s}}
	for i, p := range s.CopyPorts {
		out = append(out, Copy{i + 2, CopyUnitName(s.Name, i+2), withPort(s, p)})
	}
	return out
}

// Units are the names of a project's services.
func Units(s rpc.ProjectSettings) []string {
	var out []string
	for _, c := range Copies(s) {
		out = append(out, c.Unit)
	}
	return out
}

// Ports are the ports of a project's services.
func Ports(s rpc.ProjectSettings) []int { return append([]int{s.Port}, s.CopyPorts...) }

// withPort is s on another port, also where the administrator wrote the
// number itself ("-p 3000", "LISTEN=127.0.0.1:3000"), but not in the name
// of a file or folder.
func withPort(s rpc.ProjectSettings, port int) rpc.ProjectSettings {
	re := regexp.MustCompile(`(^|[\s:=,"'])` + strconv.Itoa(s.Port) + `($|[\s/,"'?])`)
	swap := func(t string) string { return re.ReplaceAllString(t, "${1}"+strconv.Itoa(port)+"${2}") }
	s.Args = slices.Clone(s.Args)
	for i := range s.Args {
		s.Args[i] = swap(s.Args[i])
	}
	s.Env = slices.Clone(s.Env)
	for i := range s.Env {
		s.Env[i].Value = swap(s.Env[i].Value)
	}
	s.Command = swap(s.Command)
	s.Port = port
	return s
}

func (m *Manager) copyEnvPath(name string, n int) string {
	if n == 1 {
		return m.envPath(name)
	}
	return m.envPath(name + "." + strconv.Itoa(n))
}

// writeCopies writes the unit and environment file of every copy.
func (m *Manager) writeCopies(s rpc.ProjectSettings) error {
	for _, c := range Copies(s) {
		env := m.copyEnvPath(s.Name, c.N)
		if err := writeAtomic(env, RenderEnv(c.Settings), 0o600); err != nil {
			return err
		}
		if m.Dry {
			continue
		}
		if err := writeAtomic(m.unitFile(c.Unit), RenderUnit(c.Settings, m.physical, env), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// dropCopy stops copy n and removes its files.
func (m *Manager) dropCopy(ctx context.Context, name string, n int) {
	unit := CopyUnitName(name, n)
	_ = m.systemctl(ctx, "disable", "--now", unit)
	if !m.Dry {
		_ = os.Remove(m.unitFile(unit))
	}
	_ = os.Remove(m.copyEnvPath(name, n))
	_ = m.systemctl(ctx, "daemon-reload")
	_ = m.systemctl(ctx, "reset-failed", unit)
}

// How long a copy has to start answering, one alone and all together: the
// administrator's browser waits for it.
const (
	copyWait  = 20 * time.Second
	copiesMax = 40 * time.Second
)

var errNoListen = errors.New("không nhận kết nối")

// waitListening waits until something answers on the port.
func waitListening(ctx context.Context, port int, limit time.Duration) error {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	for end := time.Now().Add(limit); ; {
		if c, err := net.DialTimeout("tcp", addr, 300*time.Millisecond); err == nil {
			return c.Close()
		}
		if time.Now().After(end) {
			return errNoListen
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// AddCopies starts the copies of s that prev does not have. When one does
// not come up on its port, those just added are removed again.
func (m *Manager) AddCopies(ctx context.Context, prev, s rpc.ProjectSettings) error {
	ctx, cancel := context.WithTimeout(ctx, copiesMax)
	defer cancel()
	undo := func() {
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		for n := len(s.CopyPorts) + 1; n > len(prev.CopyPorts)+1; n-- {
			m.dropCopy(bg, s.Name, n)
		}
	}
	if err := m.writeCopies(s); err != nil {
		undo()
		return err
	}
	if err := m.systemctl(ctx, "daemon-reload"); err != nil {
		undo()
		return err
	}
	fresh := Copies(s)[len(prev.CopyPorts)+1:]
	for _, c := range fresh {
		if err := m.systemctl(ctx, "enable", "--now", c.Unit); err != nil {
			undo()
			return err
		}
	}
	if m.Dry {
		return nil
	}
	for _, c := range fresh {
		if err := waitListening(ctx, c.Settings.Port, copyWait); err != nil {
			undo()
			return fmt.Errorf("bản thứ %d không nhận kết nối ở port %d nên panel đã gỡ các bản vừa thêm. App phải nghe ở port trong biến PORT, không ghi cứng port trong code. Vì sao app dừng: xem tab Nhật ký", c.N, c.Settings.Port)
		}
	}
	return nil
}

// RemoveCopies stops the copies prev has and s does not, after the websites
// have stopped sending them visitors.
func (m *Manager) RemoveCopies(ctx context.Context, prev, s rpc.ProjectSettings) {
	for n := len(prev.CopyPorts) + 1; n > len(s.CopyPorts)+1; n-- {
		m.dropCopy(ctx, s.Name, n)
	}
}

// roll restarts the copies one after the other; the next one waits until
// the one before answers. try leaves stopped ones stopped.
func (m *Manager) roll(ctx context.Context, s rpc.ProjectSettings, try bool) error {
	verb := "restart"
	if try {
		verb = "try-restart"
	}
	all := Copies(s)
	if len(all) == 1 {
		return m.systemctl(ctx, verb, all[0].Unit)
	}
	ctx, cancel := context.WithTimeout(ctx, copiesMax)
	defer cancel()
	for _, c := range all {
		if err := m.systemctl(ctx, verb, c.Unit); err != nil {
			return err
		}
		if m.Dry || try && !m.running(ctx, c.Unit) {
			continue
		}
		if err := waitListening(ctx, c.Settings.Port, copyWait); err != nil {
			return fmt.Errorf("bản thứ %d không chạy lên sau khi khởi động lại, nên panel dừng ở đây: các bản sau vẫn chạy như cũ và website vẫn phục vụ. Xem tab Nhật ký để sửa rồi khởi động lại", c.N)
		}
	}
	return nil
}

func (m *Manager) running(ctx context.Context, unit string) bool {
	_, err := m.run.Run(ctx, "systemctl", "is-active", "--quiet", unit)
	return err == nil
}

// TryRestart restarts a project if it runs.
func (m *Manager) TryRestart(ctx context.Context, s rpc.ProjectSettings) error {
	return m.roll(ctx, s, true)
}
