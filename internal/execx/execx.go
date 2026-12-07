// Package execx is the only place the panel starts external programs.
// There is no shell: a command is an allowlisted binary plus an argument
// vector, run with a fixed environment, a timeout and bounded output.
package execx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var searchDirs = []string{"/usr/sbin", "/usr/bin", "/sbin", "/bin"}

const (
	defaultTimeout = 30 * time.Second
	maxOutput      = 1 << 20
)

type Result struct {
	Stdout string
	Stderr string
}

// ExitError is returned when the program ran but exited non-zero.
type ExitError struct {
	Name   string
	Code   int
	Stderr string
}

func (e *ExitError) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return fmt.Sprintf("%s: exit %d: %s", e.Name, e.Code, msg)
}

// ErrNotInstalled is returned when an allowlisted binary is not on the host.
var ErrNotInstalled = errors.New("program not installed")

type Runner struct {
	allowed map[string]bool
	mu      sync.Mutex
	paths   map[string]string
}

// New returns a Runner limited to the named programs.
func New(names ...string) *Runner {
	r := &Runner{allowed: map[string]bool{}, paths: map[string]string{}}
	for _, n := range names {
		r.allowed[n] = true
	}
	return r
}

func (r *Runner) resolve(name string) (string, error) {
	if !r.allowed[name] || strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("execx: %q is not an allowed program", name)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.paths[name]; ok {
		return p, nil
	}
	for _, d := range searchDirs {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
			r.paths[name] = p
			return p, nil
		}
	}
	return "", fmt.Errorf("%s: %w", name, ErrNotInstalled)
}

// Has reports whether the program is allowed and installed.
func (r *Runner) Has(name string) bool {
	_, err := r.resolve(name)
	return err == nil
}

// Run executes name with args and no stdin.
func (r *Runner) Run(ctx context.Context, name string, args ...string) (Result, error) {
	return r.RunInput(ctx, "", name, args...)
}

// RunInput executes name with args, feeding stdin.
func (r *Runner) RunInput(ctx context.Context, stdin, name string, args ...string) (Result, error) {
	p, err := r.resolve(name)
	if err != nil {
		return Result{}, err
	}
	for _, a := range args {
		if strings.ContainsRune(a, 0) {
			return Result{}, errors.New("execx: NUL byte in argument")
		}
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultTimeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, p, args...)
	cmd.Env = []string{
		"PATH=/usr/sbin:/usr/bin:/sbin:/bin",
		"LC_ALL=C",
		"LANG=C",
		"DEBIAN_FRONTEND=noninteractive",
	}
	cmd.Dir = "/"
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb capWriter
	cmd.Stdout, cmd.Stderr = &out, &errb
	cmd.WaitDelay = 2 * time.Second
	runErr := cmd.Run()
	res := Result{Stdout: out.String(), Stderr: errb.String()}
	if runErr == nil {
		return res, nil
	}
	if ctx.Err() != nil {
		return res, fmt.Errorf("%s: %w", name, ctx.Err())
	}
	var ee *exec.ExitError
	if errors.As(runErr, &ee) {
		return res, &ExitError{Name: name, Code: ee.ExitCode(), Stderr: res.Stderr}
	}
	return res, fmt.Errorf("%s: %w", name, runErr)
}

// capWriter keeps at most maxOutput bytes and silently drops the rest.
type capWriter struct{ buf bytes.Buffer }

func (w *capWriter) Write(p []byte) (int, error) {
	if room := maxOutput - w.buf.Len(); room > 0 {
		if len(p) > room {
			w.buf.Write(p[:room])
		} else {
			w.buf.Write(p)
		}
	}
	return len(p), nil
}

func (w *capWriter) String() string { return w.buf.String() }

// Stream describes where a streamed command reads and writes. Any field may
// be nil. Stderr defaults to a capture returned in the error.
type Stream struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// Env adds variables (KEY=value) to the fixed environment.
	Env []string
}

// RunStream executes name with args, wiring stdin and stdout to the given
// streams instead of buffering them. Use it for large data (database dumps
// and imports) and for live progress (package installs).
func (r *Runner) RunStream(ctx context.Context, s Stream, name string, args ...string) error {
	p, err := r.resolve(name)
	if err != nil {
		return err
	}
	for _, a := range args {
		if strings.ContainsRune(a, 0) {
			return errors.New("execx: NUL byte in argument")
		}
	}
	for _, e := range s.Env {
		k, _, ok := strings.Cut(e, "=")
		if !ok || k == "" || k == "PATH" || strings.ContainsRune(e, 0) {
			return errors.New("execx: invalid environment entry")
		}
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultTimeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, p, args...)
	cmd.Env = append([]string{
		"PATH=/usr/sbin:/usr/bin:/sbin:/bin",
		"LC_ALL=C",
		"LANG=C",
		"DEBIAN_FRONTEND=noninteractive",
	}, s.Env...)
	cmd.Dir = "/"
	cmd.Stdin = s.Stdin
	cmd.Stdout = s.Stdout
	var errb capWriter
	if s.Stderr != nil {
		cmd.Stderr = io.MultiWriter(s.Stderr, &errb)
	} else {
		cmd.Stderr = &errb
	}
	cmd.WaitDelay = 5 * time.Second
	runErr := cmd.Run()
	if runErr == nil {
		return nil
	}
	if ctx.Err() != nil {
		return fmt.Errorf("%s: %w", name, ctx.Err())
	}
	var ee *exec.ExitError
	if errors.As(runErr, &ee) {
		return &ExitError{Name: name, Code: ee.ExitCode(), Stderr: errb.String()}
	}
	return fmt.Errorf("%s: %w", name, runErr)
}
