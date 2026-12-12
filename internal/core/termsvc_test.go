package core

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"vpanel/internal/rpc"
	"vpanel/internal/term"
)

// fakeShell echoes what is typed, like a terminal in cooked mode, and
// exits on "exit\n".
type fakeShell struct {
	pr *io.PipeReader
	pw *io.PipeWriter

	mu      sync.Mutex
	sizes   [][2]int
	closed  bool
	started time.Time
}

func newFakeShell(cols, rows int) *fakeShell {
	pr, pw := io.Pipe()
	return &fakeShell{pr: pr, pw: pw, sizes: [][2]int{{cols, rows}}}
}

func (f *fakeShell) Read(p []byte) (int, error) { return f.pr.Read(p) }

func (f *fakeShell) Write(p []byte) (int, error) {
	if string(p) == "exit\n" {
		f.pw.Close()
		return len(p), nil
	}
	return f.pw.Write(p)
}

func (f *fakeShell) Resize(cols, rows int) error {
	f.mu.Lock()
	f.sizes = append(f.sizes, [2]int{cols, rows})
	f.mu.Unlock()
	return nil
}

func (f *fakeShell) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	f.pw.Close()
	f.pr.Close()
	return nil
}

func (f *fakeShell) isClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

// shells records every fake shell the core starts.
type shells struct {
	mu  sync.Mutex
	all []*fakeShell
}

func (s *shells) last() *fakeShell {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.all[len(s.all)-1]
}

func (h *harness) fakeTerminals() *shells {
	sh := &shells{}
	h.core.SetShellStarter(func(cols, rows int, _ string) (TermProc, error) {
		f := newFakeShell(cols, rows)
		sh.mu.Lock()
		sh.all = append(sh.all, f)
		sh.mu.Unlock()
		return f, nil
	})
	return sh
}

func (h *harness) openTerm(m rpc.Meta, cols, rows string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return h.client.Dial(ctx, rpc.MTermOpen, m, url.Values{"cols": {cols}, "rows": {rows}})
}

// readUntil reads frames until one of type typ arrives and returns it.
// Output frames on the way are collected.
func readUntil(t *testing.T, c net.Conn, typ byte) (string, string) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	var out bytes.Buffer
	for {
		ft, p, err := term.ReadFrame(c, nil)
		if err != nil {
			t.Fatalf("waiting for frame %q: %v (output so far %q)", typ, err, out.String())
		}
		if ft == typ {
			return string(p), out.String()
		}
		if ft == term.Output {
			out.Write(p)
		}
	}
}

func auditActions(t *testing.T, h *harness, m rpc.Meta, prefix string) []rpc.AuditEntry {
	t.Helper()
	al, err := call[rpc.ListReq, rpc.AuditListResp](h, rpc.MAuditList, m, &rpc.ListReq{})
	if err != nil {
		t.Fatal(err)
	}
	var out []rpc.AuditEntry
	for _, e := range al.Items {
		if strings.HasPrefix(e.Action, prefix) {
			out = append(out, e)
		}
	}
	return out
}

func TestTerminalOpenNeedsSessionAndTwoFactor(t *testing.T) {
	h := newHarness(t)
	sh := h.fakeTerminals()

	_, err := h.openTerm(rpc.Meta{ClientIP: adminIP}, "", "")
	wantCode(t, err, 401, "unauthorized")
	_, err = h.openTerm(rpc.Meta{ClientIP: adminIP, Ticket: "not-a-real-ticket"}, "", "")
	wantCode(t, err, 401, "unauthorized")

	m, secret, _ := h.signIn()
	// The re-check is on in the harness: a signed-in session is not enough.
	_, err = h.openTerm(m, "", "")
	wantCode(t, err, 403, "elevation_required")
	// The same ticket from another address is nobody.
	other := m
	other.ClientIP = "203.0.113.50"
	_, err = h.openTerm(other, "", "")
	wantCode(t, err, 401, "unauthorized")
	// An ordinary call cannot reach the stream method.
	if _, err := call[rpc.Empty, rpc.Empty](h, rpc.MTermOpen, m, &rpc.Empty{}); err == nil {
		t.Fatal("Term.Open answered a plain call")
	}

	if _, err := call[rpc.CodeReq, rpc.ElevateResp](h, rpc.MAuthElevate, m, &rpc.CodeReq{Code: h.code(secret)}); err != nil {
		t.Fatal(err)
	}
	c, err := h.openTerm(m, "120", "40")
	if err != nil {
		t.Fatalf("open after 2FA: %v", err)
	}
	defer c.Close()
	hello, _ := readUntil(t, c, term.Hello)
	var hi struct{ ID string }
	if json.Unmarshal([]byte(hello), &hi) != nil || hi.ID == "" {
		t.Fatalf("hello: %q", hello)
	}
	f := sh.last()
	if f.sizes[0] != [2]int{120, 40} {
		t.Fatalf("start size: %v", f.sizes)
	}

	// Typing reaches the shell and its output comes back.
	if err := term.WriteFrame(c, term.Input, []byte("echo hi\n")); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	typ, p, err := term.ReadFrame(c, nil)
	if err != nil || typ != term.Output || string(p) != "echo hi\n" {
		t.Fatalf("echo: %q %q %v", typ, p, err)
	}
	// Resizes are clamped to sane bounds.
	_ = term.WriteFrame(c, term.Resize, term.ResizePayload(5000, 2))
	_ = term.WriteFrame(c, term.Input, []byte("x"))
	readUntil(t, c, term.Output)
	f.mu.Lock()
	got := f.sizes[len(f.sizes)-1]
	f.mu.Unlock()
	if got != [2]int{term.MaxCols, term.MinRows} {
		t.Fatalf("resize: %v", got)
	}

	// The list shows it as this session's.
	lr, err := call[rpc.Empty, rpc.TermListResp](h, rpc.MTermList, m, &rpc.Empty{})
	if err != nil || len(lr.Sessions) != 1 || !lr.Sessions[0].Mine || lr.Sessions[0].ID != hi.ID ||
		lr.Sessions[0].IP != adminIP || lr.Sessions[0].User != "admin" || lr.Max != termMax || lr.IdleSec != int(termIdle/time.Second) || !lr.Supported {
		t.Fatalf("list: %+v %v", lr, err)
	}

	// Typing exit ends it, and the browser is told why.
	_ = term.WriteFrame(c, term.Input, []byte("exit\n"))
	why, _ := readUntil(t, c, term.Exit)
	if why != "Shell đã thoát" {
		t.Fatalf("exit reason: %q", why)
	}
	waitFor(t, func() bool { return len(h.core.term.list()) == 0 && f.isClosed() })

	acts := auditActions(t, h, m, "terminal.")
	if len(acts) != 2 || acts[0].Action != "terminal.close" || acts[1].Action != "terminal.open" {
		t.Fatalf("audit: %+v", acts)
	}
	for _, e := range acts {
		if e.Actor != "admin" || e.IP != adminIP || e.Target != "root" || !strings.Contains(e.Detail, hi.ID) {
			t.Fatalf("audit entry: %+v", e)
		}
	}
	if !strings.Contains(acts[0].Detail, "Shell đã thoát") {
		t.Fatalf("close detail: %q", acts[0].Detail)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition never became true")
}

func TestTerminalDefaultsOffWithoutPTY(t *testing.T) {
	h := newHarness(t)
	m, secret, _ := h.signIn()
	if _, err := call[rpc.CodeReq, rpc.ElevateResp](h, rpc.MAuthElevate, m, &rpc.CodeReq{Code: h.code(secret)}); err != nil {
		t.Fatal(err)
	}
	// Development mode never starts a shell.
	_, err := h.openTerm(m, "", "")
	wantCode(t, err, 503, "terminal_unsupported")
	lr, err := call[rpc.Empty, rpc.TermListResp](h, rpc.MTermList, m, &rpc.Empty{})
	if err != nil || lr.Supported || len(lr.Sessions) != 0 {
		t.Fatalf("list: %+v %v", lr, err)
	}
}

func TestTerminalLimitAndClose(t *testing.T) {
	h := newHarness(t)
	sh := h.fakeTerminals()
	m, secret, _ := h.signIn()
	if _, err := call[rpc.CodeReq, rpc.ElevateResp](h, rpc.MAuthElevate, m, &rpc.CodeReq{Code: h.code(secret)}); err != nil {
		t.Fatal(err)
	}
	var conns []net.Conn
	for i := 0; i < termMax; i++ {
		c, err := h.openTerm(m, "", "")
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		defer c.Close()
		readUntil(t, c, term.Hello)
		conns = append(conns, c)
	}
	_, err := h.openTerm(m, "", "")
	wantCode(t, err, 429, "terminal_limit")
	if sh.all[0].sizes[0] != [2]int{80, 24} {
		t.Fatalf("default size: %v", sh.all[0].sizes)
	}

	// Closing one from the list frees its slot.
	lr, err := call[rpc.Empty, rpc.TermListResp](h, rpc.MTermList, m, &rpc.Empty{})
	if err != nil || len(lr.Sessions) != termMax {
		t.Fatalf("list: %+v %v", lr, err)
	}
	if _, err := call[rpc.TermCloseReq, rpc.Empty](h, rpc.MTermClose, m, &rpc.TermCloseReq{ID: lr.Sessions[0].ID}); err != nil {
		t.Fatal(err)
	}
	_, err = call[rpc.TermCloseReq, rpc.Empty](h, rpc.MTermClose, m, &rpc.TermCloseReq{ID: lr.Sessions[0].ID})
	wantCode(t, err, 404, "not_found")
	closedOne, still := false, -1
	for i, c := range conns {
		gotExit := false
		_ = c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		for {
			typ, p, err := term.ReadFrame(c, nil)
			if err != nil {
				break
			}
			if typ == term.Exit && strings.HasPrefix(string(p), "Đóng từ danh sách phiên bởi admin") {
				closedOne, gotExit = true, true
			}
		}
		if !gotExit {
			still = i
		}
	}
	if !closedOne {
		t.Fatal("the closed terminal was not told why")
	}
	c, err := h.openTerm(m, "", "")
	if err != nil {
		t.Fatalf("open after closing one: %v", err)
	}
	c.Close()

	// A browser that goes away ends its shell.
	waitFor(t, func() bool { return len(h.core.term.list()) == termMax-1 })
	conns[still].Close()
	waitFor(t, func() bool { return len(h.core.term.list()) == termMax-2 })
}

func TestTerminalEndsWithPanelSessionAndWhenIdle(t *testing.T) {
	h := newHarness(t)
	h.fakeTerminals()
	ctx := context.Background()
	m, secret, _ := h.signIn()
	if _, err := call[rpc.CodeReq, rpc.ElevateResp](h, rpc.MAuthElevate, m, &rpc.CodeReq{Code: h.code(secret)}); err != nil {
		t.Fatal(err)
	}

	// Idle: nothing typed and nothing printed for longer than the limit.
	h.core.term.setLimits(termMax, 2*time.Minute)
	c, err := h.openTerm(m, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	readUntil(t, c, term.Hello)
	h.now = h.now.Add(time.Minute)
	_ = term.WriteFrame(c, term.Input, []byte("ls\n")) // activity resets the clock
	readUntil(t, c, term.Output)
	h.now = h.now.Add(90 * time.Second)
	h.core.sweepTerms(ctx)
	if len(h.core.term.list()) != 1 {
		t.Fatal("a terminal in use was closed as idle")
	}
	// Using the terminal counts as using the panel session.
	var lastSeen int64
	_ = h.db.QueryRow("SELECT last_seen FROM sessions WHERE stage = 'full'").Scan(&lastSeen)
	if lastSeen != h.now.Unix() {
		t.Fatalf("panel session last_seen = %d, want %d", lastSeen, h.now.Unix())
	}
	h.now = h.now.Add(150 * time.Second)
	h.core.sweepTerms(ctx)
	if why, _ := readUntil(t, c, term.Exit); why != "Để yên quá 2 phút" {
		t.Fatalf("idle reason: %q", why)
	}

	// Signing out ends the terminals of that session.
	h.core.term.setLimits(termMax, termIdle)
	c2, err := h.openTerm(m, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	readUntil(t, c2, term.Hello)
	if _, err := call[rpc.Empty, rpc.Empty](h, rpc.MAuthLogout, m, &rpc.Empty{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.core.term.kick:
	default:
		t.Fatal("sign-out did not ask the sweeper to look")
	}
	h.core.sweepTerms(ctx)
	if why, _ := readUntil(t, c2, term.Exit); why != "Phiên đăng nhập panel đã kết thúc" {
		t.Fatalf("logout reason: %q", why)
	}
	waitFor(t, func() bool { return len(h.core.term.list()) == 0 })
}

func TestFrameRoundTrip(t *testing.T) {
	var b bytes.Buffer
	if err := term.WriteFrame(&b, term.Input, []byte("abc")); err != nil {
		t.Fatal(err)
	}
	typ, p, err := term.ReadFrame(&b, nil)
	if err != nil || typ != term.Input || string(p) != "abc" {
		t.Fatalf("%q %q %v", typ, p, err)
	}
	if term.WriteFrame(&b, term.Output, make([]byte, term.MaxPayload+1)) == nil {
		t.Fatal("oversized frame written")
	}
	// A length beyond the limit is refused before anything is allocated.
	if _, _, err := term.ReadFrame(bytes.NewReader([]byte{'o', 0xff, 0xff, 0xff, 0xff}), nil); err != term.ErrFrame {
		t.Fatalf("huge frame: %v", err)
	}
	if _, _, err := term.ParseResize([]byte{1, 2, 3}); err == nil {
		t.Fatal("short resize accepted")
	}
}
