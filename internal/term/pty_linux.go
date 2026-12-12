//go:build linux

package term

import (
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Options describe the program to start on a new terminal.
type Options struct {
	Path string   // absolute path of the program
	Args []string // argv, including argv[0]
	Env  []string
	Dir  string
	Cols int
	Rows int
}

// Proc is a program running on its own pseudo-terminal, as the leader of a
// new session (so it has a controlling terminal and job control works).
type Proc struct {
	ptm  *os.File
	cmd  *exec.Cmd
	done chan struct{}
	once sync.Once
}

// Start opens a pseudo-terminal pair and starts the program on its slave
// side. The master stays in the caller, served by Go's poller, so Close
// interrupts a Read that is waiting.
func Start(o Options) (*Proc, error) {
	ptm, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	var n uint32
	if err := control(ptm, func(fd int) error {
		if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
			return err
		}
		var err error
		n, err = unix.IoctlGetUint32(fd, unix.TIOCGPTN)
		return err
	}); err != nil {
		ptm.Close()
		return nil, err
	}
	tty, err := os.OpenFile("/dev/pts/"+strconv.FormatUint(uint64(n), 10), os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		ptm.Close()
		return nil, err
	}
	p := &Proc{ptm: ptm, done: make(chan struct{})}
	if err := p.Resize(o.Cols, o.Rows); err != nil {
		ptm.Close()
		tty.Close()
		return nil, err
	}
	cmd := &exec.Cmd{Path: o.Path, Args: o.Args, Env: o.Env, Dir: o.Dir, Stdin: tty, Stdout: tty, Stderr: tty}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		ptm.Close()
		tty.Close()
		return nil, err
	}
	// The child holds its own copy of the slave now.
	tty.Close()
	p.cmd = cmd
	// The core is shielded from the OOM killer; a shell started from it
	// inherits that, and whatever is run in it must not.
	_ = os.WriteFile("/proc/"+strconv.Itoa(cmd.Process.Pid)+"/oom_score_adj", []byte("0"), 0)
	go func() {
		_ = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

func control(f *os.File, fn func(fd int) error) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var ferr error
	if err := rc.Control(func(fd uintptr) { ferr = fn(int(fd)) }); err != nil {
		return err
	}
	return ferr
}

// Read returns what the program printed. Once the program and everything
// it left holding the terminal are gone it returns an error.
func (p *Proc) Read(b []byte) (int, error) { return p.ptm.Read(b) }

// Write types into the terminal.
func (p *Proc) Write(b []byte) (int, error) { return p.ptm.Write(b) }

// Resize changes the window size; the program gets SIGWINCH.
func (p *Proc) Resize(cols, rows int) error {
	return control(p.ptm, func(fd int) error {
		return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
	})
}

// Pid is the shell's process id (also its process group and session id).
func (p *Proc) Pid() int { return p.cmd.Process.Pid }

// Done is closed once the program has exited.
func (p *Proc) Done() <-chan struct{} { return p.done }

// Close hangs up the terminal, as closing an SSH connection would: the
// session gets SIGHUP, and whatever is still in its process group a few
// seconds later is killed. Programs the user deliberately detached (nohup,
// setsid, a systemd unit) keep running.
func (p *Proc) Close() error {
	p.once.Do(func() {
		pid := p.cmd.Process.Pid
		_ = syscall.Kill(-pid, syscall.SIGHUP)
		_ = syscall.Kill(-pid, syscall.SIGCONT)
		_ = p.ptm.Close()
		select {
		case <-p.done:
		case <-time.After(3 * time.Second):
		}
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		select {
		case <-p.done:
		case <-time.After(2 * time.Second):
		}
	})
	return nil
}

// Supported reports whether this platform can start terminals.
func Supported() error { return nil }
