package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Level is the authorisation a method demands. It is enforced here, in the
// root process, for every call: the web tier cannot skip it.
type Level int

const (
	// LevelPeer: the caller only has to be the web tier (or root). Used for
	// bootstrap and for the first step of login.
	LevelPeer Level = iota
	// LevelPending: a session exists but 2FA may not be finished.
	LevelPending
	// LevelSession: a fully signed-in session.
	LevelSession
	// LevelElevated: fully signed in and 2FA was re-entered recently.
	LevelElevated
	// LevelRoot: only a local root process (the rescue CLI).
	LevelRoot
	// LevelToken: an API token (the remote API at /papi/), never a
	// session. Methods at this level check the token's own limits.
	LevelToken
)

// Meta is the per-request context the web tier attaches to a call.
type Meta struct {
	Ticket    string
	ClientIP  string
	UserAgent string
	// APIKey is the bearer token of a remote API call.
	APIKey string
}

// Session is a resolved, live session.
type Session struct {
	Hash          string
	PubID         string
	UserID        int64
	Username      string
	Stage         string
	ElevatedUntil int64
	// Elevated is decided by the Authenticator, which owns the clock.
	Elevated bool
}

// Call is what a method handler receives besides its typed request.
type Call struct {
	Meta
	PeerUID uint32
	Session *Session
	// Token is set instead of Session for LevelToken methods.
	Token *TokenCaller
}

// TokenCaller is a live API token. Sites are the websites it may change
// (empty: every website).
type TokenCaller struct {
	ID    int64
	Name  string
	Sites []string
}

// TokenAuthenticator turns an API key into a live token. The core
// implements it beside Authenticator.
type TokenAuthenticator interface {
	AuthenticateToken(ctx context.Context, m Meta) (*TokenCaller, error)
}

// Authenticator turns a ticket into a live session or ErrUnauthorized.
type Authenticator interface {
	Authenticate(ctx context.Context, m Meta) (*Session, error)
}

type handler func(ctx context.Context, c *Call, body []byte) (any, error)

// StreamHandler is a method whose request body is raw bytes (a file upload)
// rather than JSON. params come from the query string.
type StreamHandler func(ctx context.Context, c *Call, params url.Values, body io.Reader) (any, error)

// Download is what a download method returns: a body streamed back to the
// caller as is. Size is -1 when not known in advance.
type Download struct {
	Body io.ReadCloser
	Name string
	Size int64
}

// DownloadHandler is a method whose reply is a file rather than JSON.
type DownloadHandler func(ctx context.Context, c *Call, params url.Values) (*Download, error)

type method struct {
	level Level
	fn    handler
	// stream, when set, replaces fn; maxBytes bounds its body.
	stream   StreamHandler
	maxBytes int64
	// download, when set, replaces fn and streams a file back.
	download DownloadHandler
	// conn, when set, replaces fn and switches to a two-way stream.
	conn ConnHandler
}

type Server struct {
	methods map[string]method
	auth    Authenticator
	webUID  uint32
	dev     bool
	log     *slog.Logger
}

// NewServer builds a dispatcher. webUID is the only non-root uid allowed to
// connect. dev disables the peer check (non-Linux development only).
func NewServer(auth Authenticator, webUID uint32, dev bool, log *slog.Logger) *Server {
	return &Server{methods: map[string]method{}, auth: auth, webUID: webUID, dev: dev, log: log}
}

// maxBody: what the web tier may send the core in one call; the largest is
// a file saved from the editor (see the web tier's maxFileWrite).
const maxBody = 16 << 20

// Register binds a typed handler to a method name.
func Register[Req, Resp any](s *Server, name string, level Level, fn func(ctx context.Context, c *Call, req *Req) (*Resp, error)) {
	if _, dup := s.methods[name]; dup {
		panic("rpc: duplicate method " + name)
	}
	s.methods[name] = method{level: level, fn: func(ctx context.Context, c *Call, body []byte) (any, error) {
		req := new(Req)
		if len(body) > 0 {
			dec := json.NewDecoder(strings.NewReader(string(body)))
			dec.DisallowUnknownFields()
			if err := dec.Decode(req); err != nil {
				return nil, Invalid("Dữ liệu gửi lên không hợp lệ")
			}
		}
		return fn(ctx, c, req)
	}}
}

// RegisterStream binds a raw-body method. It goes through exactly the same
// peer and session checks as every other method before a byte is read.
func RegisterStream(s *Server, name string, level Level, maxBytes int64, fn StreamHandler) {
	if _, dup := s.methods[name]; dup {
		panic("rpc: duplicate method " + name)
	}
	s.methods[name] = method{level: level, stream: fn, maxBytes: maxBytes}
}

// RegisterDownload binds a method that streams a file back. It goes through
// the same peer and session checks as every other method.
func RegisterDownload(s *Server, name string, level Level, fn DownloadHandler) {
	if _, dup := s.methods[name]; dup {
		panic("rpc: duplicate method " + name)
	}
	s.methods[name] = method{level: level, download: fn}
}

type peerKey struct{}

type peer struct {
	uid uint32
	ok  bool
}

// ConnContext records the connecting process's uid (SO_PEERCRED) for the
// lifetime of the connection. Install it on the http.Server.
func ConnContext(ctx context.Context, c net.Conn) context.Context {
	uid, ok := peerUID(c)
	return context.WithValue(ctx, peerKey{}, peer{uid, ok})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name, found := strings.CutPrefix(r.URL.Path, "/rpc/")
	if !found || r.Method != http.MethodPost {
		writeErr(w, ErrNotFound)
		return
	}

	// 1. Who is on the other end of the socket?
	p, _ := r.Context().Value(peerKey{}).(peer)
	if !s.dev {
		if !p.ok || (p.uid != 0 && p.uid != s.webUID) {
			s.log.Warn("rpc: rejected peer", "uid", p.uid, "method", name)
			writeErr(w, ErrForbidden)
			return
		}
	}

	m, ok := s.methods[name]
	if !ok {
		writeErr(w, ErrNotFound)
		return
	}

	c := &Call{
		Meta: Meta{
			Ticket:    r.Header.Get(hdrTicket),
			ClientIP:  r.Header.Get(hdrClientIP),
			UserAgent: r.Header.Get(hdrUA),
			APIKey:    r.Header.Get(hdrAPIKey),
		},
		PeerUID: p.uid,
	}

	// 2. Does the caller hold what this method demands?
	switch m.level {
	case LevelPeer:
	case LevelToken:
		ta, ok := s.auth.(TokenAuthenticator)
		if !ok {
			writeErr(w, ErrUnauthorized)
			return
		}
		tok, err := ta.AuthenticateToken(r.Context(), c.Meta)
		if err != nil {
			s.fail(w, name, err)
			return
		}
		c.Token = tok
	case LevelRoot:
		if !s.dev && p.uid != 0 {
			writeErr(w, ErrForbidden)
			return
		}
	default:
		sess, err := s.auth.Authenticate(r.Context(), c.Meta)
		if err != nil {
			s.fail(w, name, err)
			return
		}
		if m.level >= LevelSession && sess.Stage != StageFull {
			writeErr(w, ErrUnauthorized)
			return
		}
		if m.level == LevelElevated && !sess.Elevated {
			writeErr(w, ErrElevation)
			return
		}
		c.Session = sess
	}

	if m.conn != nil {
		s.serveConn(w, r, name, m, c)
		return
	}

	if m.download != nil {
		d, err := m.download(r.Context(), c, r.URL.Query())
		if err != nil {
			s.fail(w, name, err)
			return
		}
		defer d.Body.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set(hdrName, url.PathEscape(d.Name))
		if d.Size >= 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(d.Size, 10))
		}
		if _, err := io.Copy(w, d.Body); err != nil {
			s.log.Warn("rpc: download interrupted", "method", name, "err", err)
		}
		return
	}

	if m.stream != nil {
		resp, err := m.stream(r.Context(), c, r.URL.Query(), http.MaxBytesReader(w, r.Body, m.maxBytes))
		if err != nil {
			s.fail(w, name, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			s.log.Error("rpc: encode response", "method", name, "err", err)
		}
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		writeErr(w, Invalid("Dữ liệu gửi lên quá lớn"))
		return
	}

	resp, err := m.fn(r.Context(), c, body)
	if err != nil {
		s.fail(w, name, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		s.log.Error("rpc: encode response", "method", name, "err", err)
	}
}

// fail maps any error to the wire. Only *Error values are shown to callers;
// everything else is logged here and replaced by a generic 500.
func (s *Server) fail(w http.ResponseWriter, name string, err error) {
	var e *Error
	if errors.As(err, &e) {
		writeErr(w, e)
		return
	}
	s.log.Error("rpc: method failed", "method", name, "err", err)
	writeErr(w, ErrInternal)
}

func writeErr(w http.ResponseWriter, e *Error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(e.Status)
	_ = json.NewEncoder(w).Encode(ErrorBody{Error: e})
}

// Listen creates the unix socket, readable and writable only by ownerUID
// (root can always connect). A stale socket from a previous run is removed.
func Listen(path string, ownerUID int) (net.Listener, error) {
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&os.ModeSocket == 0 && st.Mode().IsDir() {
			return nil, errors.New("rpc: socket path is a directory")
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	old := umask(0o177)
	l, err := net.Listen("unix", path)
	umask(old)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	if ownerUID >= 0 {
		if err := os.Chown(path, ownerUID, 0); err != nil {
			l.Close()
			return nil, err
		}
	}
	return l, nil
}

// Serve runs the dispatcher on l until ctx is cancelled.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	srv := &http.Server{
		Handler:           s,
		ConnContext:       ConnContext,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
		close(done)
	}()
	err := srv.Serve(l)
	if errors.Is(err, http.ErrServerClosed) {
		<-done
		return nil
	}
	return err
}
