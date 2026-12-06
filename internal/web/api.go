package web

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpanel/internal/rpc"
)

const (
	maxJSONBody = 64 << 10
	csrfHeader  = "X-Requested-With"
	csrfValue   = "vpanel"
	// gzipMin is the smallest reply worth compressing.
	gzipMin = 1024
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

var gzPool = sync.Pool{New: func() any {
	zw, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
	return zw
}}

// writeRaw relays a JSON reply from the core without re-encoding it.
//
// Replies to GET requests are compressed when large enough: they are lists
// and metrics (the hour of dashboard history shrinks about eightfold), which
// matters on a slow link to the VPS. Replies to POST requests are never
// compressed: those are the ones that can carry secrets such as recovery
// codes, and mixing secrets with compression is how BREACH-style leaks
// happen.
func writeRaw(w http.ResponseWriter, r *http.Request, data []byte) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet && len(data) >= gzipMin && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		h.Add("Vary", "Accept-Encoding")
		zw := gzPool.Get().(*gzip.Writer)
		zw.Reset(w)
		_, _ = zw.Write(data)
		_ = zw.Close()
		gzPool.Put(zw)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

func (s *Server) writeError(w http.ResponseWriter, err error) {
	var e *rpc.Error
	if !errors.As(err, &e) {
		s.log.Error("api: unexpected error", "err", err)
		e = rpc.ErrInternal
	}
	status := e.Status
	if status < 400 || status > 599 {
		status = http.StatusInternalServerError
	}
	writeJSON(w, status, rpc.ErrorBody{Error: e})
}

// meta builds the per-call context handed to the core.
func (s *Server) meta(r *http.Request) rpc.Meta {
	m := rpc.Meta{ClientIP: clientIP(r), UserAgent: cleanHeader(r.UserAgent(), 256)}
	if c, err := r.Cookie(s.cookieSession); err == nil {
		m.Ticket = c.Value
	}
	return m
}

// cleanHeader keeps printable ASCII only, so the value is always safe to
// put in an HTTP header on the socket and in a log line.
func cleanHeader(v string, max int) string {
	var b strings.Builder
	for _, r := range v {
		if b.Len() >= max {
			break
		}
		if r >= 0x20 && r < 0x7f {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// decodeBody reads a small JSON object into dst, rejecting unknown fields.
func decodeBody(w http.ResponseWriter, r *http.Request, dst any) error {
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct != "application/json" {
		return rpc.Invalid("Yêu cầu phải ở dạng JSON")
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return rpc.Invalid("Dữ liệu gửi lên không hợp lệ")
	}
	if _, err := dec.Token(); err != io.EOF {
		return rpc.Invalid("Dữ liệu gửi lên không hợp lệ")
	}
	return nil
}

type ticketCarrier interface{ TakeTicket() string }

// post exposes an RPC method as a JSON POST endpoint. The request is decoded
// into its type here (so malformed input never reaches the root tier) and
// the reply is relayed untouched.
func post[Req any](s *Server, method string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req := new(Req)
		if err := decodeBody(w, r, req); err != nil {
			s.writeError(w, err)
			return
		}
		data, err := rpc.InvokeRaw(r.Context(), s.core, method, s.meta(r), req)
		if err != nil {
			s.writeError(w, err)
			return
		}
		writeRaw(w, r, data)
	}
}

// postSession is post for the sign-in steps whose reply carries a session
// ticket. The ticket becomes the session cookie and is removed from the
// body, so it never reaches page JavaScript.
func postSession[Req any, Resp ticketCarrier](s *Server, method string, newResp func() Resp) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req := new(Req)
		if err := decodeBody(w, r, req); err != nil {
			s.writeError(w, err)
			return
		}
		data, err := rpc.InvokeRaw(r.Context(), s.core, method, s.meta(r), req)
		if err != nil {
			s.writeError(w, err)
			return
		}
		resp := newResp()
		if err := json.Unmarshal(data, resp); err != nil {
			s.writeError(w, err)
			return
		}
		if t := resp.TakeTicket(); t != "" {
			s.setSessionCookie(w, t)
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

// get exposes an RPC method that takes no input as a GET endpoint.
func get(s *Server, method string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := rpc.InvokeRaw(r.Context(), s.core, method, s.meta(r), &rpc.Empty{})
		if err != nil {
			s.writeError(w, err)
			return
		}
		writeRaw(w, r, data)
	}
}

// list exposes a paged RPC method; paging comes from the query string.
func list(s *Server, method string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		req := &rpc.ListReq{Query: q.Get("q")}
		if v := q.Get("before"); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				s.writeError(w, rpc.Invalid("Tham số before không hợp lệ"))
				return
			}
			req.Before = n
		}
		if v := q.Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 200 {
				s.writeError(w, rpc.Invalid("Tham số limit không hợp lệ"))
				return
			}
			req.Limit = n
		}
		data, err := rpc.InvokeRaw(r.Context(), s.core, method, s.meta(r), req)
		if err != nil {
			s.writeError(w, err)
			return
		}
		writeRaw(w, r, data)
	}
}

// nameSetter is a request type whose name comes from the URL path.
type nameSetter[T any] interface {
	*T
	SetName(string)
}

// named exposes an RPC method under a /{name} route. With hasBody the JSON
// body is decoded first; either way the name in the URL wins.
func named[Req any, P nameSetter[Req]](s *Server, method string, hasBody bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req := new(Req)
		if hasBody {
			if err := decodeBody(w, r, req); err != nil {
				s.writeError(w, err)
				return
			}
		}
		P(req).SetName(r.PathValue("name"))
		data, err := rpc.InvokeRaw(r.Context(), s.core, method, s.meta(r), req)
		if err != nil {
			s.writeError(w, err)
			return
		}
		writeRaw(w, r, data)
	}
}

func (s *Server) projectLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	req := &rpc.ProjectLogsReq{Name: r.PathValue("name"), After: q.Get("after")}
	if v := q.Get("lines"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 2000 {
			s.writeError(w, rpc.Invalid("Tham số lines không hợp lệ"))
			return
		}
		req.Lines = n
	}
	data, err := rpc.InvokeRaw(r.Context(), s.core, rpc.MProjectsLogs, s.meta(r), req)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeRaw(w, r, data)
}

// maxUpload is the largest binary accepted (the core enforces it again).
const maxUpload = 300 << 20

// projectUpload streams a binary to the core. The file is never buffered or
// inspected here: the root tier validates it.
func (s *Server) projectUpload(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > maxUpload {
		s.writeError(w, rpc.NewError(http.StatusRequestEntityTooLarge, "too_large", "File lớn hơn giới hạn 300 MB"))
		return
	}
	// A large upload over a slow link takes longer than the server's normal
	// request deadline; extend it for this request only.
	rc := http.NewResponseController(w)
	deadline := time.Now().Add(20 * time.Minute)
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline)

	params := url.Values{"name": {r.PathValue("name")}}
	data, err := s.core.InvokeStream(r.Context(), rpc.MProjectsUpload, s.meta(r), params,
		http.MaxBytesReader(w, r.Body, maxUpload), r.ContentLength)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeRaw(w, r, data)
}

// routes builds the /api mux. Every route names exactly one RPC method; the
// core decides whether the caller may use it.
func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	// Sign-in steps are guessable secrets, so they get the strict limiter.
	strict := func(h http.HandlerFunc) http.Handler { return s.limited(s.limAuth, h) }

	mux.Handle("POST /api/auth/login", strict(postSession[rpc.LoginReq](s, rpc.MAuthLogin, func() *rpc.LoginResp { return new(rpc.LoginResp) })))
	mux.Handle("POST /api/auth/totp", strict(postSession[rpc.CodeReq](s, rpc.MAuthTOTP, func() *rpc.StageResp { return new(rpc.StageResp) })))
	mux.Handle("POST /api/auth/enroll/start", strict(post[rpc.Empty](s, rpc.MAuthEnrollStart)))
	mux.Handle("POST /api/auth/enroll/confirm", strict(postSession[rpc.CodeReq](s, rpc.MAuthEnrollConfirm, func() *rpc.EnrollConfirmResp { return new(rpc.EnrollConfirmResp) })))
	mux.Handle("POST /api/auth/elevate", strict(post[rpc.CodeReq](s, rpc.MAuthElevate)))
	mux.Handle("POST /api/auth/password", strict(post[rpc.ChangePasswordReq](s, rpc.MAuthPassword)))
	mux.Handle("POST /api/auth/recovery/regenerate", strict(post[rpc.CodeReq](s, rpc.MAuthRecoveryRegen)))

	mux.Handle("GET /api/auth/me", get(s, rpc.MAuthMe))
	mux.Handle("POST /api/auth/logout", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Sign out locally whatever the core answers.
		_, err := rpc.InvokeRaw(r.Context(), s.core, rpc.MAuthLogout, s.meta(r), &rpc.Empty{})
		s.clearSessionCookie(w)
		var e *rpc.Error
		if err != nil && !(errors.As(err, &e) && e.Status == http.StatusUnauthorized) {
			s.writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, rpc.Empty{})
	}))
	mux.Handle("GET /api/auth/sessions", get(s, rpc.MAuthSessions))
	mux.Handle("POST /api/auth/sessions/revoke", post[rpc.SessionRevokeReq](s, rpc.MAuthSessionRevoke))

	mux.Handle("GET /api/system/overview", get(s, rpc.MSystemOverview))
	mux.Handle("GET /api/system/history", get(s, rpc.MSystemHistory))
	mux.Handle("GET /api/system/tuning", get(s, rpc.MSystemTuning))

	mux.Handle("GET /api/audit", list(s, rpc.MAuditList))
	mux.Handle("GET /api/audit/verify", get(s, rpc.MAuditVerify))
	mux.Handle("GET /api/logins", list(s, rpc.MLoginsList))

	mux.Handle("GET /api/firewall/status", get(s, rpc.MFirewallStatus))
	mux.Handle("POST /api/firewall/unban", post[rpc.UnbanReq](s, rpc.MFirewallUnban))

	// Go projects. {name} travels in the URL and is copied into the request.
	mux.Handle("GET /api/projects", get(s, rpc.MProjectsList))
	mux.Handle("POST /api/projects", post[rpc.ProjectSettings](s, rpc.MProjectsCreate))
	mux.Handle("GET /api/projects/{name}", named[rpc.ProjectNameReq](s, rpc.MProjectsGet, false))
	mux.Handle("POST /api/projects/{name}", named[rpc.ProjectSettings](s, rpc.MProjectsUpdate, true))
	mux.Handle("POST /api/projects/{name}/delete", named[rpc.ProjectNameReq](s, rpc.MProjectsDelete, true))
	mux.Handle("POST /api/projects/{name}/action", named[rpc.ProjectActionReq](s, rpc.MProjectsAction, true))
	mux.Handle("POST /api/projects/{name}/rollback", named[rpc.ProjectRollbackReq](s, rpc.MProjectsRollback, true))
	mux.Handle("GET /api/projects/{name}/logs", http.HandlerFunc(s.projectLogs))
	mux.Handle("PUT /api/projects/{name}/binary", http.HandlerFunc(s.projectUpload))

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		s.writeError(w, rpc.ErrNotFound)
	})
	return mux
}
