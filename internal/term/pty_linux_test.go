//go:build linux

package term

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// readFor collects what the program prints until want shows up.
func readFor(t *testing.T, p *Proc, want string) string {
	t.Helper()
	var out bytes.Buffer
	got := make(chan struct{})
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := p.Read(buf)
			out.Write(buf[:n])
			if strings.Contains(out.String(), want) || err != nil {
				close(got)
				return
			}
		}
	}()
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatalf("waiting for %q, got %q", want, out.String())
	}
	if !strings.Contains(out.String(), want) {
		t.Fatalf("waiting for %q, got %q", want, out.String())
	}
	return out.String()
}

func TestRealTerminal(t *testing.T) {
	p, err := Start(Options{
		Path: "/bin/sh", Args: []string{"sh"}, Env: []string{"PATH=/usr/bin:/bin", "PS1=$ "},
		Dir: os.TempDir(), Cols: 91, Rows: 27,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	// It is a real terminal of the requested size, and the shell leads its
	// own session.
	if _, err := p.Write([]byte("stty size; tty; echo pgid=$(ps -o pgid= -p $$ | tr -d ' ') sid=$(ps -o sid= -p $$ | tr -d ' ') EN\"\"D\n")); err != nil {
		t.Fatal(err)
	}
	// The typed line is echoed too; only the output spells END.
	out := readFor(t, p, "END\r\n")
	if !strings.Contains(out, "27 91") || !strings.Contains(out, "/dev/pts/") {
		t.Fatalf("output: %q", out)
	}
	if pid := p.Pid(); !strings.Contains(out, "sid="+strconv.Itoa(pid)) {
		t.Fatalf("shell %d is not a session leader: %q", pid, out)
	}

	if err := p.Resize(120, 40); err != nil {
		t.Fatal(err)
	}
	_, _ = p.Write([]byte("stty size\n"))
	readFor(t, p, "40 120")

	// Hanging up ends the shell, also with a job running in the background.
	_, _ = p.Write([]byte("sleep 300 &\n"))
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	p.Close()
	select {
	case <-p.Done():
	default:
		t.Fatal("shell still running after Close")
	}
	if time.Since(start) > 6*time.Second {
		t.Fatalf("Close took %v", time.Since(start))
	}
	// A read on the closed terminal returns at once.
	if _, err := p.Read(make([]byte, 8)); err == nil {
		t.Fatal("read after close succeeded")
	}
}
