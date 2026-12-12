package core

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"vpanel/internal/auth"
	"vpanel/internal/rpc"
	"vpanel/internal/term"
)

// The browser terminal: a root shell on a pseudo-terminal, started here in
// the core and streamed to the browser through the web tier. Opening one is
// a sensitive action (the 2FA re-check, when the administrator has it on);
// every open and close goes to the audit log with who, from where and why
// it ended. What is typed is not recorded.
const (
	termMax   = 3                // terminals open at once
	termIdle  = 30 * time.Minute // closed after this long without input or output
	termSweep = 15 * time.Second // how often limits and panel sessions are checked
	// termWrite bounds one write to the web tier: a stuck relay must not
	// keep a root shell open forever.
	termWrite = 2 * time.Minute
)

var (
	errTermFull = rpc.NewError(http.StatusTooManyRequests, "terminal_limit",
		"Đã có "+strconv.Itoa(termMax)+" phiên terminal đang mở. Hãy đóng bớt một phiên rồi thử lại.")
	errTermUnsupported = rpc.NewError(http.StatusServiceUnavailable, "terminal_unsupported",
		"Máy này không mở được terminal (chế độ phát triển hoặc không phải Linux)")
)

// TermProc is a shell on a terminal. term.Proc is the real one; tests use a
// pipe (see SetShellStarter).
type TermProc interface {
	io.ReadWriter
	Resize(cols, rows int) error
	// Close hangs up and waits (briefly) for the shell to go.
	Close() error
}

// SetShellStarter replaces how a terminal starts its shell. Tests use it:
// development mode never starts one.
func (c *Core) SetShellStarter(start func(cols, rows int, id string) (TermProc, error)) {
	c.term.mu.Lock()
	c.term.start, c.term.supported = start, true
	c.term.mu.Unlock()
}

type termManager struct {
	mu   sync.Mutex
	open map[string]*termSession

	max   int
	idle  time.Duration
	start func(cols, rows int, id string) (TermProc, error)
	// supported is false when start can only fail.
	supported bool
	// kick asks the sweeper to look now (after a sign-out, for example).
	kick chan struct{}
}

type termSession struct {
	id      string
	call    rpc.Call // who opened it; the ticket is not kept
	hash    string   // the panel session it belongs to
	started time.Time
	last    atomic.Int64 // unix nanoseconds of the last input or output
	used    atomic.Bool  // input or output since the last sweep
	proc    TermProc
	// ready: the shell has started (guarded by termManager.mu). Until then
	// the session only holds its slot and nothing else may touch it.
	ready bool

	wmu   sync.Mutex
	conn  net.Conn
	ended bool // termEnd has run; a connection arriving later is refused

	once   sync.Once
	closed chan struct{}
}

func newTermManager(dev bool) *termManager {
	m := &termManager{open: map[string]*termSession{}, max: termMax, idle: termIdle, kick: make(chan struct{}, 1)}
	if !dev && term.Supported() == nil {
		m.supported = true
		m.start = startRootShell
	} else {
		m.start = func(int, int, string) (TermProc, error) { return nil, errTermUnsupported }
	}
	return m
}

// startRootShell starts a root login shell, as an SSH login would.
func startRootShell(cols, rows int, id string) (TermProc, error) {
	shell := "/bin/bash"
	if _, err := os.Stat(shell); err != nil {
		shell = "/bin/sh"
	}
	// The core runs with umask 077 (its unit says so); a shell from it would
	// create every file private to root, unlike an SSH login. /bin/sh sets
	// the usual 022 and then becomes the login shell.
	return term.Start(term.Options{
		Path: "/bin/sh",
		Args: []string{"sh", "-c", `umask 022 && exec "$1" -l`, "sh", shell},
		Dir:  "/root",
		Env: []string{
			"TERM=xterm-256color",
			"COLORTERM=truecolor",
			"HOME=/root",
			"USER=root",
			"LOGNAME=root",
			"SHELL=" + shell,
			"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
			"LANG=C.UTF-8",
			"VPANEL_TERMINAL=" + id,
		},
		Cols: cols,
		Rows: rows,
	})
}

func (m *termManager) limits() (most int, idle time.Duration, supported bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.max, m.idle, m.supported
}

// setLimits changes the limits (tests).
func (m *termManager) setLimits(most int, idle time.Duration) {
	m.mu.Lock()
	m.max, m.idle = most, idle
	m.mu.Unlock()
}

func (m *termManager) poke() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

func (m *termManager) list() []*termSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*termSession, 0, len(m.open))
	for _, s := range m.open {
		if s.ready {
			out = append(out, s)
		}
	}
	return out
}

func (s *termSession) touch(now time.Time) {
	s.last.Store(now.UnixNano())
	s.used.Store(true)
}

// send writes one frame to the web tier.
func (s *termSession) send(typ byte, p []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if s.conn == nil {
		return net.ErrClosed
	}
	_ = s.conn.SetWriteDeadline(time.Now().Add(termWrite))
	return term.WriteFrame(s.conn, typ, p)
}

// termOpen checks the request, starts the shell and hands back the function
// that serves it once the connection has switched.
func (c *Core) termOpen(ctx context.Context, call *rpc.Call, params url.Values) (func(net.Conn), error) {
	cols, _ := strconv.Atoi(params.Get("cols"))
	rows, _ := strconv.Atoi(params.Get("rows"))
	cols, rows, err := term.ClampSize(cols, rows)
	if err != nil {
		return nil, rpc.Invalid("Kích thước terminal không hợp lệ")
	}
	m := c.term
	id, err := auth.RandomString(10, auth.AlphaNum)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	start := m.start
	if !m.supported {
		m.mu.Unlock()
		return nil, errTermUnsupported
	}
	if len(m.open) >= m.max {
		m.mu.Unlock()
		return nil, errTermFull
	}
	// The slot is taken before the shell starts, so two opens at once
	// cannot both slip under the limit.
	s := &termSession{id: id, hash: call.Session.Hash, started: c.now(), closed: make(chan struct{})}
	s.call = rpc.Call{Meta: call.Meta, PeerUID: call.PeerUID, Session: call.Session}
	s.call.Ticket = ""
	s.touch(s.started)
	m.open[id] = s
	m.mu.Unlock()

	proc, err := start(cols, rows, id)
	if err != nil {
		m.mu.Lock()
		delete(m.open, id)
		m.mu.Unlock()
		var e *rpc.Error
		if errors.As(err, &e) {
			return nil, e
		}
		c.log.Error("terminal: start shell", "err", err)
		c.record(ctx, call, "terminal.open", "root", "không khởi động được shell", false)
		return nil, rpc.NewError(http.StatusInternalServerError, "terminal_start", "Không khởi động được shell trên máy chủ")
	}
	m.mu.Lock()
	s.proc, s.ready = proc, true
	m.mu.Unlock()
	c.record(ctx, call, "terminal.open", "root", "phiên "+id+", "+strconv.Itoa(cols)+"×"+strconv.Itoa(rows), true)
	return func(conn net.Conn) { c.termServe(s, conn) }, nil
}

// termServe relays between the shell and the web tier until either side
// ends, then closes the session.
func (c *Core) termServe(s *termSession, conn net.Conn) {
	s.wmu.Lock()
	if s.ended {
		s.wmu.Unlock()
		_ = conn.Close()
		return
	}
	s.conn = conn
	s.wmu.Unlock()

	hello, _ := json.Marshal(map[string]string{"id": s.id})
	if err := s.send(term.Hello, hello); err != nil {
		c.termEnd(s, "Mất kết nối tới trình duyệt")
		<-s.closed
		return
	}

	// Shell → browser.
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := s.proc.Read(buf)
			if n > 0 {
				s.touch(c.now())
				if werr := s.send(term.Output, buf[:n]); werr != nil {
					c.termEnd(s, "Mất kết nối tới trình duyệt")
					return
				}
			}
			if err != nil {
				c.termEnd(s, "Shell đã thoát")
				return
			}
		}
	}()

	// Browser → shell.
	buf := make([]byte, 0, 4<<10)
	for {
		typ, p, err := term.ReadFrame(conn, buf)
		if err != nil {
			select {
			case <-s.closed:
			default:
				if errors.Is(err, term.ErrFrame) {
					c.termEnd(s, "Trình duyệt gửi dữ liệu không hợp lệ")
				} else {
					c.termEnd(s, "Trình duyệt đã đóng terminal")
				}
			}
			break
		}
		switch typ {
		case term.Input:
			s.touch(c.now())
			if _, err := s.proc.Write(p); err != nil {
				c.termEnd(s, "Shell đã thoát")
			}
		case term.Resize:
			cols, rows, err := term.ParseResize(p)
			if err == nil {
				err = s.proc.Resize(cols, rows)
			}
			if err != nil && !errors.Is(err, term.ErrFrame) {
				c.log.Warn("terminal: resize", "err", err)
			}
		default:
			c.termEnd(s, "Trình duyệt gửi dữ liệu không hợp lệ")
		}
		if p != nil && cap(p) > cap(buf) {
			buf = p[:0]
		}
	}
	<-s.closed
}

// termEnd closes a session once: tells the browser why, hangs up the shell
// and writes the audit entry. It waits for the shell to go.
func (c *Core) termEnd(s *termSession, reason string) {
	s.once.Do(func() {
		_ = s.send(term.Exit, []byte(reason))
		s.wmu.Lock()
		s.ended = true
		if s.conn != nil {
			_ = s.conn.Close()
		}
		s.wmu.Unlock()
		if s.proc != nil {
			_ = s.proc.Close()
		}
		c.term.mu.Lock()
		delete(c.term.open, s.id)
		c.term.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		dur := viDuration(c.now().Sub(s.started))
		c.record(ctx, &s.call, "terminal.close", "root", "phiên "+s.id+": "+reason+" (mở "+dur+")", true)
		cancel()
		close(s.closed)
	})
}

// watchTerms enforces the idle limit and ends terminals whose panel session
// has ended (signed out, revoked, expired). A terminal in use counts as use
// of its panel session, so typing keeps the session alive.
func (c *Core) watchTerms(ctx context.Context) {
	t := time.NewTicker(termSweep)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			for _, s := range c.term.list() {
				c.termEnd(s, "Panel đang dừng hoặc khởi động lại")
			}
			return
		case <-t.C:
		case <-c.term.kick:
		}
		c.sweepTerms(ctx)
	}
}

func (c *Core) sweepTerms(ctx context.Context) {
	now := c.now()
	idle := int64(c.idleTimeout().Seconds())
	_, limit, _ := c.term.limits()
	for _, s := range c.term.list() {
		if now.Sub(time.Unix(0, s.last.Load())) > limit {
			go c.termEnd(s, "Để yên quá "+viDuration(limit))
			continue
		}
		var (
			stage             string
			lastSeen, expires int64
		)
		err := c.db.QueryRowContext(ctx, "SELECT stage, last_seen, expires_at FROM sessions WHERE hash = ?", s.hash).
			Scan(&stage, &lastSeen, &expires)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (stage != rpc.StageFull || now.Unix() >= expires)) {
			go c.termEnd(s, "Phiên đăng nhập panel đã kết thúc")
			continue
		}
		if err != nil {
			if ctx.Err() == nil {
				c.log.Warn("terminal: check session", "err", err)
			}
			continue
		}
		if s.used.Swap(false) {
			// Typing in the terminal is using the panel.
			_, _ = c.db.ExecContext(ctx, "UPDATE sessions SET last_seen = ? WHERE hash = ? AND last_seen < ?",
				now.Unix(), s.hash, now.Unix())
		} else if now.Unix()-lastSeen > idle {
			go c.termEnd(s, "Phiên đăng nhập panel đã hết hạn")
		}
	}
}

func (c *Core) termList(_ context.Context, call *rpc.Call, _ *rpc.Empty) (*rpc.TermListResp, error) {
	most, idle, supported := c.term.limits()
	out := &rpc.TermListResp{Sessions: []rpc.TermSession{}, Max: most, IdleSec: int(idle / time.Second), Supported: supported}
	for _, s := range c.term.list() {
		out.Sessions = append(out.Sessions, rpc.TermSession{
			ID: s.id, User: s.call.Session.Username, IP: s.call.ClientIP, Shell: "root",
			Started: s.started.Unix(), LastActive: time.Unix(0, s.last.Load()).Unix(),
			Mine: s.hash == call.Session.Hash,
		})
	}
	slices.SortFunc(out.Sessions, func(a, b rpc.TermSession) int {
		return cmp.Or(cmp.Compare(a.Started, b.Started), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

func (c *Core) termClose(_ context.Context, call *rpc.Call, req *rpc.TermCloseReq) (*rpc.Empty, error) {
	c.term.mu.Lock()
	s := c.term.open[req.ID]
	ok := s != nil && s.ready
	c.term.mu.Unlock()
	if !ok {
		return nil, rpc.NewError(http.StatusNotFound, "not_found", "Phiên terminal này đã đóng")
	}
	c.termEnd(s, "Đóng từ danh sách phiên bởi "+call.Session.Username+" ("+call.ClientIP+")")
	return &rpc.Empty{}, nil
}
