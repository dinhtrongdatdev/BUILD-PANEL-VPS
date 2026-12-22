package web

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"vpanel/internal/rpc"
	"vpanel/internal/term"
)

// The browser terminal. The page opens a websocket here; this tier checks
// that the request comes from the panel's own page, asks the core to open a
// shell (the core checks the session and the 2FA re-check), and from then
// on only relays frames: it never sees a shell or a terminal device.
//
// Every websocket message is one frame: a type byte (see package term) and
// its payload. The browser may only send Input and Resize.

const (
	termProtocol = "vpanel.term"
	// termPing: how often the browser is asked to show it is still there;
	// termDeadline: how long a silent browser is given before the terminal
	// is closed.
	termPing     = 30 * time.Second
	termDeadline = 75 * time.Second // three unanswered pings
)

// sameOrigin reports whether a websocket request comes from a page of this
// panel. Websocket handshakes are GET requests that a browser makes for any
// site, with cookies; the Origin header is what tells them apart. The
// session cookie is SameSite=Strict as well, so this is a second lock.
func (s *Server) sameOrigin(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin":
	default:
		return false
	}
	o := r.Header.Get("Origin")
	if o == "" {
		return false
	}
	u, err := url.Parse(o)
	if err != nil || u.Host == "" || u.Path != "" || u.User != nil {
		return false
	}
	want := "https"
	if s.dev {
		want = "http"
	}
	return u.Scheme == want && strings.EqualFold(u.Host, r.Host)
}

func (s *Server) terminalWS(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		s.writeError(w, rpc.NewError(http.StatusForbidden, "bad_origin", "Yêu cầu không hợp lệ"))
		return
	}
	if !wsHandshakeOK(r, termProtocol) {
		s.writeError(w, rpc.Invalid("Cần kết nối websocket"))
		return
	}
	q := r.URL.Query()
	params := url.Values{"cols": {q.Get("cols")}, "rows": {q.Get("rows")}}
	m := s.meta(r)

	ws, err := wsAccept(w, r, termProtocol, term.MaxPayload+1)
	if err != nil {
		s.log.Warn("terminal: websocket handshake", "ip", m.ClientIP, "err", err)
		return
	}
	start := s.now()

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	core, err := s.core.Dial(ctx, rpc.MTermOpen, m, params)
	cancel()
	if err != nil {
		var e *rpc.Error
		if !errors.As(err, &e) {
			s.log.Error("terminal: open", "err", err)
			e = rpc.ErrUnavailable
		}
		body, _ := json.Marshal(e)
		_ = ws.WriteBinary(append([]byte{term.Error}, body...))
		ws.Close(wsCloseNormal, "")
		if e.Status != http.StatusForbidden && e.Status != http.StatusUnauthorized {
			s.log.Info("terminal: refused", "ip", m.ClientIP, "code", e.Code)
		}
		return
	}
	s.log.Info("terminal: open", "ip", m.ClientIP)
	reason := s.relayTerminal(ws, core)
	s.log.Info("terminal: closed", "ip", m.ClientIP, "why", reason, "seconds", int(s.now().Sub(start).Seconds()))
}

// relayTerminal copies frames both ways until one side ends, then closes
// both. It returns which side ended first, for the log.
func (s *Server) relayTerminal(ws *wsConn, core net.Conn) string {
	done := make(chan string, 2)

	// Core → browser.
	go func() {
		buf := make([]byte, 0, 32<<10)
		out := make([]byte, 0, 1+term.MaxPayload)
		for {
			typ, p, err := term.ReadFrame(core, buf)
			if err != nil {
				done <- "core"
				return
			}
			out = append(append(out[:0], typ), p...)
			if err := ws.WriteBinary(out); err != nil {
				done <- "browser"
				return
			}
			if typ == term.Exit {
				done <- "shell"
				return
			}
		}
	}()

	// Browser → core, with a ping now and then: a browser that vanished
	// without closing (a laptop lid shut) stops answering, and its shell
	// is closed instead of waiting for the idle limit.
	go func() {
		t := time.NewTicker(termPing)
		defer t.Stop()
		for range t.C {
			if ws.Ping() != nil {
				return
			}
		}
	}()
	// The pongs keep it open: someone reading a long output types nothing.
	ws.SetIdle(termDeadline)
	go func() {
		for {
			msg, err := ws.ReadBinary()
			if err != nil {
				done <- "browser"
				return
			}
			if len(msg) == 0 {
				continue
			}
			typ, p := msg[0], msg[1:]
			if (typ != term.Input && typ != term.Resize) || (typ == term.Resize && len(p) != 4) {
				ws.Close(wsCloseProtocol, "")
				done <- "browser"
				return
			}
			_ = core.SetWriteDeadline(time.Now().Add(time.Minute))
			if err := term.WriteFrame(core, typ, p); err != nil {
				done <- "core"
				return
			}
		}
	}()

	why := <-done
	// Closing the core side makes the core hang up the shell; the core's
	// Exit frame (if any) has been relayed already when the shell ended.
	core.Close()
	ws.Close(wsCloseNormal, "")
	return why
}
