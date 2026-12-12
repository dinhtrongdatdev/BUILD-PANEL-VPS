package web

import (
	"bufio"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"vpanel/internal/auth"
	"vpanel/internal/core"
	"vpanel/internal/term"
)

// echoShell echoes input back and exits on "exit\n".
type echoShell struct {
	pr *io.PipeReader
	pw *io.PipeWriter
	mu sync.Mutex
	sz [2]int
}

func (e *echoShell) Read(p []byte) (int, error) { return e.pr.Read(p) }
func (e *echoShell) Write(p []byte) (int, error) {
	if string(p) == "exit\n" {
		e.pw.Close()
		return len(p), nil
	}
	return e.pw.Write(p)
}
func (e *echoShell) Resize(c, r int) error {
	e.mu.Lock()
	e.sz = [2]int{c, r}
	e.mu.Unlock()
	return nil
}
func (e *echoShell) Close() error { e.pw.Close(); e.pr.Close(); return nil }

// wsClient is just enough of a browser's websocket for these tests.
type wsClient struct {
	c  net.Conn
	br *bufio.Reader
}

// dialWS performs the handshake with the stack's cookies. It returns the
// status line's code and, on 101, a client.
func (s *stack) dialWS(t *testing.T, path string, hdr map[string]string) (int, *wsClient) {
	t.Helper()
	u, _ := url.Parse(s.url)
	conn, err := tls.Dial("tcp", u.Host, &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}})
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 16)
	_, _ = rand.Read(key)
	req, _ := http.NewRequest("GET", s.url+path, nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", base64.StdEncoding.EncodeToString(key))
	req.Header.Set("Sec-WebSocket-Protocol", termProtocol)
	req.Header.Set("Origin", s.url)
	for _, c := range s.http.Jar.Cookies(u) {
		req.AddCookie(c)
	}
	for k, v := range hdr {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	if err := req.Write(conn); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		res.Body.Close()
		conn.Close()
		return res.StatusCode, nil
	}
	if res.Header.Get("Sec-WebSocket-Accept") != wsAcceptKey(req.Header.Get("Sec-WebSocket-Key")) ||
		res.Header.Get("Sec-WebSocket-Protocol") != termProtocol {
		t.Fatalf("handshake headers: %v", res.Header)
	}
	t.Cleanup(func() { conn.Close() })
	return res.StatusCode, &wsClient{c: conn, br: br}
}

func (w *wsClient) sendRaw(fin bool, op byte, p []byte) error {
	b0 := op
	if fin {
		b0 |= 0x80
	}
	hdr := []byte{b0, 0x80}
	switch n := len(p); {
	case n < 126:
		hdr[1] |= byte(n)
	case n <= 0xFFFF:
		hdr[1] |= 126
		hdr = binary.BigEndian.AppendUint16(hdr, uint16(n))
	default:
		hdr[1] |= 127
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	mask := []byte{1, 2, 3, 4}
	hdr = append(hdr, mask...)
	body := make([]byte, len(p))
	for i := range p {
		body[i] = p[i] ^ mask[i&3]
	}
	_, err := w.c.Write(append(hdr, body...))
	return err
}

func (w *wsClient) send(typ byte, p []byte) error {
	return w.sendRaw(true, wsBinary, append([]byte{typ}, p...))
}

// next returns the next data or close frame, answering nothing.
func (w *wsClient) next(t *testing.T) (op byte, p []byte) {
	t.Helper()
	_ = w.c.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		var h [2]byte
		if _, err := io.ReadFull(w.br, h[:]); err != nil {
			t.Fatalf("read frame: %v", err)
		}
		if h[1]&0x80 != 0 {
			t.Fatal("server frame is masked")
		}
		n := int(h[1] & 0x7F)
		switch n {
		case 126:
			var b [2]byte
			io.ReadFull(w.br, b[:])
			n = int(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			io.ReadFull(w.br, b[:])
			n = int(binary.BigEndian.Uint64(b[:]))
		}
		p = make([]byte, n)
		if _, err := io.ReadFull(w.br, p); err != nil {
			t.Fatalf("read payload: %v", err)
		}
		op = h[0] & 0x0F
		if op == wsPing || op == wsPong {
			continue
		}
		return op, p
	}
}

// until reads messages until one of type typ and returns its payload.
func (w *wsClient) until(t *testing.T, typ byte) string {
	t.Helper()
	for {
		op, p := w.next(t)
		if op == wsClose {
			t.Fatalf("closed while waiting for %q: %v", typ, p)
		}
		if len(p) > 0 && p[0] == typ {
			return string(p[1:])
		}
	}
}

func TestTerminalWebsocket(t *testing.T) {
	s := newStack(t)
	var shell *echoShell
	var mu sync.Mutex
	s.core.SetShellStarter(func(cols, rows int, _ string) (core.TermProc, error) {
		pr, pw := io.Pipe()
		mu.Lock()
		shell = &echoShell{pr: pr, pw: pw, sz: [2]int{cols, rows}}
		mu.Unlock()
		return shell, nil
	})
	path := "/api/terminal/ws?cols=100&rows=30"

	// Without the entrance cookie the port shows nothing at all.
	if code, _ := s.dialWS(t, path, nil); code != 404 {
		t.Fatalf("before the gate: %d", code)
	}
	s.signIn()

	// Only the panel's own page may open it.
	for name, hdr := range map[string]map[string]string{
		"other origin":     {"Origin": "https://evil.example"},
		"plain http":       {"Origin": strings.Replace(s.url, "https://", "http://", 1)},
		"no origin":        {"Origin": ""},
		"origin with path": {"Origin": s.url + "/x"},
		"cross-site fetch": {"Sec-Fetch-Site": "cross-site"},
	} {
		if code, _ := s.dialWS(t, path, hdr); code != 403 {
			t.Errorf("%s: %d", name, code)
		}
	}
	for name, hdr := range map[string]map[string]string{
		"no subprotocol": {"Sec-WebSocket-Protocol": ""},
		"bad key":        {"Sec-WebSocket-Key": "short"},
		"old version":    {"Sec-WebSocket-Version": "8"},
	} {
		if code, _ := s.dialWS(t, path, hdr); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}

	// The 2FA re-check is on: the socket opens but carries the refusal,
	// which the page turns into the 2FA prompt.
	_, ws := s.dialWS(t, path, nil)
	var e struct{ Code, Message string }
	if err := json.Unmarshal([]byte(ws.until(t, term.Error)), &e); err != nil || e.Code != "elevation_required" || e.Message == "" {
		t.Fatalf("error frame: %+v %v", e, err)
	}
	if op, _ := ws.next(t); op != wsClose {
		t.Fatalf("after the error: op %d", op)
	}

	// Elevate (in the next TOTP period, as a person would).
	later := time.Now().Add(31 * time.Second)
	s.core.SetClock(func() time.Time { return time.Now().Add(31 * time.Second) })
	code, _ := auth.TOTPNow(s.secret, later)
	if r := s.post("/api/auth/elevate", map[string]string{"code": code}); r.status != 200 {
		t.Fatalf("elevate: %d %s", r.status, r.body)
	}

	_, ws = s.dialWS(t, path, nil)
	if hello := ws.until(t, term.Hello); !strings.Contains(hello, `"id"`) {
		t.Fatalf("hello: %q", hello)
	}
	mu.Lock()
	if shell.sz != [2]int{100, 30} {
		t.Fatalf("size: %v", shell.sz)
	}
	mu.Unlock()
	if err := ws.send(term.Input, []byte("whoami\n")); err != nil {
		t.Fatal(err)
	}
	if out := ws.until(t, term.Output); out != "whoami\n" {
		t.Fatalf("output: %q", out)
	}
	// A message split into fragments, and a ping, are fine.
	_ = ws.sendRaw(false, wsBinary, []byte{term.Input, 'a'})
	_ = ws.sendRaw(true, wsPing, nil)
	_ = ws.sendRaw(true, wsContinuation, []byte("b"))
	if out := ws.until(t, term.Output); out != "ab" {
		t.Fatalf("fragmented: %q", out)
	}
	_ = ws.send(term.Resize, term.ResizePayload(132, 43))
	_ = ws.send(term.Input, []byte("."))
	ws.until(t, term.Output)
	mu.Lock()
	if shell.sz != [2]int{132, 43} {
		t.Fatalf("resize: %v", shell.sz)
	}
	mu.Unlock()
	r := s.get("/api/terminal/sessions")
	if r.status != 200 || !strings.Contains(r.body, `"mine":true`) {
		t.Fatalf("sessions: %d %s", r.status, r.body)
	}
	_ = ws.send(term.Input, []byte("exit\n"))
	if why := ws.until(t, term.Exit); why != "Shell đã thoát" {
		t.Fatalf("exit: %q", why)
	}

	// The browser may only type and resize: anything else ends the session.
	_, ws = s.dialWS(t, path, nil)
	ws.until(t, term.Hello)
	_ = ws.send(term.Output, []byte("fake"))
	for {
		op, p := ws.next(t)
		if op == wsClose {
			if binary.BigEndian.Uint16(p) != wsCloseProtocol {
				t.Fatalf("close code: %v", p)
			}
			break
		}
	}
	// Text messages are refused too.
	_, ws = s.dialWS(t, path, nil)
	ws.until(t, term.Hello)
	_ = ws.sendRaw(true, wsText, []byte("ls\n"))
	for {
		op, p := ws.next(t)
		if op == wsClose {
			if binary.BigEndian.Uint16(p) != wsCloseUnsupported {
				t.Fatalf("close code: %v", p)
			}
			break
		}
	}
	waitUntil(t, func() bool {
		r := s.get("/api/terminal/sessions")
		return r.status == 200 && strings.Contains(r.body, `"sessions":[]`)
	})
}

func waitUntil(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition never became true")
}
