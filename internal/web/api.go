package web

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpanel/internal/rpc"
)

const (
	maxJSONBody = 64 << 10
	// maxFileWrite: a file saved from the editor (up to 2 MB, which JSON
	// may write out several times longer).
	maxFileWrite = 16 << 20
	// maxFileNames: an action on up to 5,000 files, each by its full path.
	maxFileNames = 4 << 20
	csrfHeader   = "X-Requested-With"
	csrfValue    = "vpanel"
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
	return decodeBodyMax(w, r, dst, maxJSONBody)
}

func decodeBodyMax(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct != "application/json" {
		return rpc.Invalid("Yêu cầu phải ở dạng JSON")
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			return rpc.Invalid(fmt.Sprintf("Dữ liệu gửi lên quá lớn (tối đa %d KB)", limit>>10))
		}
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
	return postMax[Req](s, method, maxJSONBody)
}

// postMax is post with a larger body allowed.
func postMax[Req any](s *Server, method string, limit int64) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req := new(Req)
		if err := decodeBodyMax(w, r, req, limit); err != nil {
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

// maxUpload is the largest file accepted (the core enforces it again).
const maxUpload = 2 << 30

// longRequest lifts the server's normal deadlines for one transfer, which
// over a slow link can take far longer.
func longRequest(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	deadline := time.Now().Add(2 * time.Hour)
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline)
}

// fileUpload streams a file to the core. It is never buffered or inspected
// here: the root tier writes it, inside /www/wwwroot only.
func (s *Server) fileUpload(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > maxUpload {
		s.writeError(w, rpc.NewError(http.StatusRequestEntityTooLarge, "too_large", "File lớn hơn giới hạn 2 GB"))
		return
	}
	q := r.URL.Query()
	s.streamUp(w, r, rpc.MFilesUpload, url.Values{"dir": {q.Get("dir")}, "name": {q.Get("name")}, "overwrite": {q.Get("overwrite")}})
}

// streamUp sends the request body to a raw-body core method.
func (s *Server) streamUp(w http.ResponseWriter, r *http.Request, method string, params url.Values) {
	if r.ContentLength > maxUpload {
		s.writeError(w, rpc.NewError(http.StatusRequestEntityTooLarge, "too_large", "File lớn hơn giới hạn 2 GB"))
		return
	}
	longRequest(w)
	data, err := s.core.InvokeStream(r.Context(), method, s.meta(r), params,
		http.MaxBytesReader(w, r.Body, maxUpload), r.ContentLength)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeRaw(w, r, data)
}

// asciiName is a filename safe for the plain filename= parameter.
func asciiName(n string) string {
	var b strings.Builder
	for _, r := range n {
		if r >= 0x20 && r < 0x7f && r != '"' && r != '\\' && r != ';' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "download"
	}
	return b.String()
}

// fileDownload streams a file (or a directory as .zip) from the core as an
// attachment. The browser is told never to render it: a downloaded HTML or
// SVG file must not run in the panel's origin.
func (s *Server) fileDownload(w http.ResponseWriter, r *http.Request) {
	s.download(w, r, rpc.MFilesDownload, url.Values{"path": {r.URL.Query().Get("path")}})
}

// viewTypes: the images the file manager shows, by extension.
var viewTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".bmp": "image/bmp", ".ico": "image/x-icon", ".svg": "image/svg+xml",
}

const maxView = 50 << 20

// fileView sends an image to be shown in the page. Only images: anything
// else a website may hold (an .html above all) must never be served as
// itself from the panel's own address. An SVG is a document too, and this one
// may be opened by itself: its policy allows no script and no request.
func (s *Server) fileView(w http.ResponseWriter, r *http.Request) {
	ctype, ok := viewTypes[strings.ToLower(path.Ext(r.URL.Query().Get("path")))]
	if !ok {
		s.writeError(w, rpc.Invalid("Chỉ xem được ảnh"))
		return
	}
	longRequest(w)
	body, name, size, err := s.core.InvokeDownload(r.Context(), rpc.MFilesDownload, s.meta(r), url.Values{"path": {r.URL.Query().Get("path")}})
	if err != nil {
		s.writeError(w, err)
		return
	}
	defer body.Close()
	// A folder comes as <name>.zip.
	if viewTypes[strings.ToLower(path.Ext(name))] != ctype {
		s.writeError(w, rpc.Invalid("Chỉ xem được ảnh"))
		return
	}
	if size < 0 || size > maxView {
		s.writeError(w, rpc.Invalid("Ảnh quá lớn để xem, hãy tải xuống"))
		return
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Content-Disposition", "inline")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", strconv.FormatInt(size, 10))
	_, _ = io.Copy(w, body)
}

// download streams a file from a core download method as an attachment.
func (s *Server) download(w http.ResponseWriter, r *http.Request, method string, params url.Values) {
	longRequest(w)
	body, name, size, err := s.core.InvokeDownload(r.Context(), method, s.meta(r), params)
	if err != nil {
		s.writeError(w, err)
		return
	}
	defer body.Close()
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", `attachment; filename="`+asciiName(name)+`"; filename*=UTF-8''`+url.PathEscape(name))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	if size >= 0 {
		h.Set("Content-Length", strconv.FormatInt(size, 10))
	}
	_, _ = io.Copy(w, body)
}

// query exposes a GET RPC method whose request is filled from the query
// string by fill.
func query[Req any](s *Server, method string, fill func(url.Values, *Req)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req := new(Req)
		fill(r.URL.Query(), req)
		data, err := rpc.InvokeRaw(r.Context(), s.core, method, s.meta(r), req)
		if err != nil {
			s.writeError(w, err)
			return
		}
		writeRaw(w, r, data)
	}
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
	mux.Handle("POST /api/auth/step-up", strict(post[rpc.StepUpReq](s, rpc.MAuthStepUp)))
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
	mux.Handle("GET /api/system/swap", get(s, rpc.MSwap))
	mux.Handle("POST /api/system/swap", post[rpc.SwapCreateReq](s, rpc.MSwapCreate))

	mux.Handle("GET /api/update", query(s, rpc.MUpdateStatus, func(q url.Values, r *rpc.UpdateStatusReq) {
		r.Refresh = q.Get("refresh") == "1"
	}))
	mux.Handle("POST /api/update/apply", post[rpc.UpdateApplyReq](s, rpc.MUpdateApply))
	mux.Handle("POST /api/update/settings", post[rpc.UpdateSettings](s, rpc.MUpdateSettings))
	mux.Handle("GET /api/redis/users", get(s, rpc.MRedisUsers))
	mux.Handle("POST /api/redis/users", post[rpc.RedisUserSetReq](s, rpc.MRedisUserSet))
	mux.Handle("POST /api/redis/users/delete", post[rpc.RedisUserDeleteReq](s, rpc.MRedisUserDelete))
	mux.Handle("GET /api/system/updates", get(s, rpc.MSysUpdates))
	mux.Handle("POST /api/system/updates/check", post[rpc.Empty](s, rpc.MSysUpdatesCheck))
	mux.Handle("POST /api/system/upgrade", post[rpc.UpgradeReq](s, rpc.MSysUpgrade))
	mux.Handle("GET /api/system/upgrade/log", query(s, rpc.MSysUpgradeLog, func(q url.Values, r *rpc.UpgradeLogReq) {
		r.After = q.Get("after")
		r.Lines, _ = strconv.Atoi(q.Get("lines"))
	}))
	mux.Handle("POST /api/system/reboot", post[rpc.RebootReq](s, rpc.MSysReboot))
	mux.Handle("POST /api/system/reboot/cancel", post[rpc.Empty](s, rpc.MSysRebootCancel))
	mux.Handle("GET /api/sites", get(s, rpc.MSitesList))
	mux.Handle("POST /api/sites", post[rpc.SiteSettings](s, rpc.MSitesCreate))
	mux.Handle("GET /api/sites/check", query(s, rpc.MSitesCheck, func(q url.Values, r *rpc.DomainCheckReq) { r.Domain = q.Get("domain") }))
	mux.Handle("GET /api/sites/{name}", named[rpc.SiteNameReq](s, rpc.MSitesGet, false))
	mux.Handle("POST /api/sites/api-rule", post[rpc.SiteAPIReq](s, rpc.MSitesAPIRule))
	mux.Handle("POST /api/sites/cloudflare", post[rpc.SiteCloudflareReq](s, rpc.MSitesCloudflare))
	mux.Handle("POST /api/sites/rate-limit", post[rpc.SiteRateReq](s, rpc.MSitesRateLimit))
	mux.Handle("POST /api/sites/{name}", named[rpc.SiteSettings](s, rpc.MSitesUpdate, true))
	mux.Handle("POST /api/sites/{name}/pause", named[rpc.SitePauseReq](s, rpc.MSitesPause, true))
	mux.Handle("POST /api/sites/{name}/detach", named[rpc.SiteDetachReq](s, rpc.MSitesDetach, true))
	mux.Handle("POST /api/sites/{name}/redis-prefix", named[rpc.SiteRedisReq](s, rpc.MSitesRedis, true))
	mux.Handle("POST /api/redis/keys", post[rpc.RedisKeysReq](s, rpc.MRedisKeys))
	mux.Handle("POST /api/redis/value", post[rpc.RedisValueReq](s, rpc.MRedisValue))
	mux.Handle("POST /api/redis/keys/delete", post[rpc.RedisKeysDeleteReq](s, rpc.MRedisKeysDelete))
	mux.Handle("POST /api/redis/keys/ttl", post[rpc.RedisTTLReq](s, rpc.MRedisTTL))
	mux.Handle("GET /api/redis/overview", get(s, rpc.MRedisOverview))
	mux.Handle("POST /api/redis/flush", post[rpc.Empty](s, rpc.MRedisFlush))
	mux.Handle("POST /api/sites/{name}/delete", named[rpc.SiteDeleteReq](s, rpc.MSitesDelete, true))
	mux.Handle("POST /api/sites/{name}/ssl", named[rpc.SiteSSLReq](s, rpc.MSitesSSL, true))
	mux.Handle("GET /api/sites/{name}/custom-domains", named[rpc.CustomDomainReq](s, rpc.MSitesCustomList, false))
	mux.Handle("POST /api/sites/{name}/custom-domains", named[rpc.CustomDomainReq](s, rpc.MSitesCustomAdd, true))
	mux.Handle("POST /api/sites/{name}/custom-domains/remove", named[rpc.CustomDomainReq](s, rpc.MSitesCustomRemove, true))
	mux.Handle("POST /api/sites/{name}/custom-domains/ssl", named[rpc.CustomDomainReq](s, rpc.MSitesCustomSSL, true))
	mux.Handle("GET /api/api-tokens", get(s, rpc.MAPITokensList))
	mux.Handle("POST /api/api-tokens", post[rpc.APITokenCreateReq](s, rpc.MAPITokensCreate))
	mux.Handle("POST /api/api-tokens/revoke", post[rpc.APITokenRevokeReq](s, rpc.MAPITokensRevoke))
	mux.Handle("POST /api/sites/{name}/php", named[rpc.SitePHPActionReq](s, rpc.MSitesPHPAction, true))
	mux.Handle("POST /api/sites/{name}/fix-perms", named[rpc.SiteNameReq](s, rpc.MSitesFixPerms, false))
	mux.Handle("GET /api/sites/{name}/nginx", named[rpc.SiteNameReq](s, rpc.MSitesNginx, false))
	mux.Handle("POST /api/sites/{name}/nginx", named[rpc.SiteNginxSetReq](s, rpc.MSitesNginxSet, true))
	mux.Handle("POST /api/sites/{name}/nginx/preview", named[rpc.SiteNginxSetReq](s, rpc.MSitesNginxPreview, true))
	mux.Handle("GET /api/sites/{name}/nginx/history/{id}", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := &rpc.SiteNginxVersionReq{Name: r.PathValue("name")}
		req.ID, _ = strconv.ParseInt(r.PathValue("id"), 10, 64)
		data, err := rpc.InvokeRaw(r.Context(), s.core, rpc.MSitesNginxVersion, s.meta(r), req)
		if err != nil {
			s.writeError(w, err)
			return
		}
		writeRaw(w, r, data)
	}))
	mux.Handle("GET /api/sites/{name}/logs", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		req := &rpc.SiteLogsReq{Name: r.PathValue("name"), Source: q.Get("source"), After: q.Get("after")}
		req.Lines, _ = strconv.Atoi(q.Get("lines"))
		data, err := rpc.InvokeRaw(r.Context(), s.core, rpc.MSitesLogs, s.meta(r), req)
		if err != nil {
			s.writeError(w, err)
			return
		}
		writeRaw(w, r, data)
	}))
	mux.Handle("GET /api/health", get(s, rpc.MHealth))
	mux.Handle("GET /api/health/incidents", query(s, rpc.MHealthIncidents, func(q url.Values, r *rpc.IncidentsReq) {
		r.Before, _ = strconv.ParseInt(q.Get("before"), 10, 64)
		r.Limit, _ = strconv.Atoi(q.Get("limit"))
	}))
	mux.Handle("GET /api/health/history", query(s, rpc.MHealthHistory, func(q url.Values, r *rpc.HealthHistoryReq) {
		r.Range = q.Get("range")
	}))
	mux.Handle("GET /api/monitor/board", query(s, rpc.MBoard, func(q url.Values, r *rpc.BoardReq) {
		r.Range = q.Get("range")
	}))
	mux.Handle("GET /api/monitor/item", query(s, rpc.MWatchItem, func(q url.Values, r *rpc.WatchItemReq) {
		r.Kind, r.Name, r.Range = q.Get("kind"), q.Get("name"), q.Get("range")
	}))
	mux.Handle("GET /api/monitor/usage", query(s, rpc.MWatchUsage, func(q url.Values, r *rpc.WatchUsageReq) {
		r.From, _ = strconv.ParseInt(q.Get("from"), 10, 64)
		r.To, _ = strconv.ParseInt(q.Get("to"), 10, 64)
	}))
	incident := func(q url.Values, r *rpc.IncidentReq) { r.ID, _ = strconv.ParseInt(q.Get("id"), 10, 64) }
	mux.Handle("GET /api/health/incident", query(s, rpc.MIncident, incident))
	mux.Handle("GET /api/health/incident/log", query(s, rpc.MIncidentLog, incident))
	mux.Handle("GET /api/alerts/plan", get(s, rpc.MAlertPlan))
	mux.Handle("POST /api/alerts/plan", post[rpc.AlertPlan](s, rpc.MAlertPlanTo))
	mux.Handle("GET /api/alerts/report", query(s, rpc.MReport, func(q url.Values, r *rpc.ReportReq) {
		r.Kind = q.Get("kind")
	}))
	mux.Handle("POST /api/alerts/report", post[rpc.ReportReq](s, rpc.MReportSend))
	mux.Handle("POST /api/health/ignore", post[rpc.HealthIgnoreReq](s, rpc.MHealthIgnore))
	mux.Handle("GET /api/ai", get(s, rpc.MAI))
	mux.Handle("POST /api/ai", post[rpc.AIConf](s, rpc.MAISet))
	mux.Handle("POST /api/ai/models", post[rpc.AIConf](s, rpc.MAIModels))
	mux.Handle("GET /api/ai/chats", get(s, rpc.MAIChats))
	mux.Handle("GET /api/ai/chat", query(s, rpc.MAIChat, func(q url.Values, r *rpc.AIChatReq) { r.ID, _ = strconv.ParseInt(q.Get("id"), 10, 64) }))
	mux.Handle("POST /api/ai/ask", post[rpc.AIAskReq](s, rpc.MAIAsk))
	mux.Handle("POST /api/ai/stop", post[rpc.Empty](s, rpc.MAIStop))
	mux.Handle("POST /api/ai/forget", post[rpc.AIChatReq](s, rpc.MAIForget))
	mux.Handle("GET /api/alerts", get(s, rpc.MAlerts))
	mux.Handle("POST /api/alerts", post[rpc.AlertsConf](s, rpc.MAlertsSet))
	mux.Handle("POST /api/alerts/test", post[rpc.AlertsTestReq](s, rpc.MAlertsTest))
	mux.Handle("POST /api/alerts/telegram-chats", post[rpc.AlertsConf](s, rpc.MAlertsChats))
	mux.Handle("POST /api/health/fix", post[rpc.HealthFixReq](s, rpc.MHealthFix))

	mux.Handle("GET /api/audit", list(s, rpc.MAuditList))
	mux.Handle("GET /api/audit/verify", get(s, rpc.MAuditVerify))
	mux.Handle("GET /api/logins", list(s, rpc.MLoginsList))

	mux.Handle("GET /api/firewall/status", get(s, rpc.MFirewallStatus))
	mux.Handle("GET /api/firewall/rules", get(s, rpc.MFirewallRules))
	mux.Handle("POST /api/firewall/rules", post[rpc.FirewallApplyReq](s, rpc.MFirewallApply))
	mux.Handle("POST /api/firewall/confirm", post[rpc.Empty](s, rpc.MFirewallConfirm))
	mux.Handle("POST /api/firewall/rollback", post[rpc.Empty](s, rpc.MFirewallRollback))
	mux.Handle("POST /api/firewall/ban", post[rpc.BanReq](s, rpc.MFirewallBan))
	mux.Handle("POST /api/firewall/ban-many", post[rpc.BanManyReq](s, rpc.MFirewallBanMany))
	mux.Handle("POST /api/firewall/unban-many", post[rpc.UnbanManyReq](s, rpc.MFirewallUnbanMany))
	mux.Handle("GET /api/firewall/bans", query(s, rpc.MFirewallBans, func(q url.Values, r *rpc.BansReq) {
		r.Query = q.Get("q")
		r.Limit, _ = strconv.Atoi(q.Get("limit"))
		r.Offset, _ = strconv.Atoi(q.Get("offset"))
	}))
	mux.Handle("GET /api/security/guard", get(s, rpc.MGuardSettings))
	mux.Handle("POST /api/security/guard", post[rpc.GuardSettings](s, rpc.MGuardSettingsSet))
	mux.Handle("GET /api/security/attackers", query(s, rpc.MAttackers, func(q url.Values, r *rpc.AttackersReq) {
		r.Hours, _ = strconv.Atoi(q.Get("hours"))
		r.Query = q.Get("q")
		r.Limit, _ = strconv.Atoi(q.Get("limit"))
		r.Offset, _ = strconv.Atoi(q.Get("offset"))
	}))
	mux.Handle("GET /api/security/attackers/detail", query(s, rpc.MAttackerDetail, func(q url.Values, r *rpc.AttackerDetailReq) {
		r.IP = q.Get("ip")
		r.Hours, _ = strconv.Atoi(q.Get("hours"))
	}))
	mux.Handle("GET /api/system/root", get(s, rpc.MRootInfo))
	mux.Handle("POST /api/system/root/password", post[rpc.RootPasswordReq](s, rpc.MRootPassword))
	mux.Handle("GET /api/logs/units", get(s, rpc.MLogsUnits))
	mux.Handle("GET /api/logs/system", query(s, rpc.MLogsSystem, func(q url.Values, r *rpc.SystemLogsReq) {
		r.Source, r.Unit, r.Priority, r.Query, r.After = q.Get("source"), q.Get("unit"), q.Get("priority"), q.Get("q"), q.Get("after")
		r.Lines, _ = strconv.Atoi(q.Get("lines"))
	}))
	mux.Handle("GET /api/logs/requests", query(s, rpc.MLogsRequests, func(q url.Values, r *rpc.RequestLogsReq) {
		r.Query, r.After = q.Get("q"), q.Get("after")
		r.Lines, _ = strconv.Atoi(q.Get("lines"))
	}))
	mux.Handle("POST /api/firewall/unban", post[rpc.UnbanReq](s, rpc.MFirewallUnban))

	// Go projects. {name} travels in the URL and is copied into the request.
	mux.Handle("GET /api/projects", query(s, rpc.MProjectsList, func(q url.Values, r *rpc.ProjectListReq) { r.Runtime = q.Get("runtime") }))
	mux.Handle("POST /api/projects/{name}/python-install", named[rpc.ProjectNameReq](s, rpc.MProjectsPyInstall, false))
	mux.Handle("POST /api/projects/{name}/node-install", named[rpc.ProjectNameReq](s, rpc.MProjectsNodeInstall, false))
	mux.Handle("GET /api/node", get(s, rpc.MNode))
	mux.Handle("GET /api/traffic", query(s, rpc.MTraffic, func(q url.Values, r *rpc.TrafficReq) { r.Window, _ = strconv.Atoi(q.Get("window")) }))
	mux.Handle("GET /api/traffic/suspects", query(s, rpc.MTrafficSuspects, func(q url.Values, r *rpc.TrafficSuspectsReq) {
		r.State, r.Site, r.Via, r.Query = q.Get("state"), q.Get("site"), q.Get("via"), q.Get("q")
		r.Limit, _ = strconv.Atoi(q.Get("limit"))
		r.Offset, _ = strconv.Atoi(q.Get("offset"))
	}))
	mux.Handle("POST /api/traffic/suspects/ban", post[rpc.TrafficBanAllReq](s, rpc.MTrafficBanAll))
	mux.Handle("POST /api/traffic/never", post[rpc.TrafficNeverReq](s, rpc.MTrafficNever))
	mux.Handle("POST /api/traffic/guard", post[rpc.TrafficGuardReq](s, rpc.MTrafficGuard))
	mux.Handle("POST /api/traffic/attack", post[rpc.TrafficAttackReq](s, rpc.MTrafficAttack))
	mux.Handle("GET /api/cloudflare", get(s, rpc.MCloudflareGet))
	mux.Handle("GET /api/cloudflare/blocked", query(s, rpc.MCloudflareBlocked, func(q url.Values, r *rpc.BansReq) {
		r.Query = q.Get("q")
		r.Limit, _ = strconv.Atoi(q.Get("limit"))
		r.Offset, _ = strconv.Atoi(q.Get("offset"))
	}))
	mux.Handle("POST /api/cloudflare/connect", post[rpc.CloudflareConnectReq](s, rpc.MCloudflareConnect))
	mux.Handle("POST /api/cloudflare/remove", post[rpc.CloudflareRemoveReq](s, rpc.MCloudflareRemove))
	mux.Handle("GET /api/traffic/apis", query(s, rpc.MTrafficAPIs, func(q url.Values, r *rpc.TrafficReq) {
		r.Name = q.Get("name")
		r.Window, _ = strconv.Atoi(q.Get("window"))
	}))
	mux.Handle("GET /api/traffic/site", query(s, rpc.MTrafficSite, func(q url.Values, r *rpc.TrafficReq) {
		r.Window, _ = strconv.Atoi(q.Get("window"))
		r.Name = q.Get("name")
	}))
	mux.Handle("POST /api/node/install", post[rpc.NodeVersionReq](s, rpc.MNodeInstall))
	mux.Handle("POST /api/node/upgrade", post[rpc.NodeVersionReq](s, rpc.MNodeUpgrade))
	mux.Handle("POST /api/node/uninstall", post[rpc.NodeVersionReq](s, rpc.MNodeUninstall))
	mux.Handle("POST /api/node/default", post[rpc.NodeVersionReq](s, rpc.MNodeDefault))
	mux.Handle("GET /api/python", get(s, rpc.MPython))
	mux.Handle("POST /api/python/install", post[rpc.PythonVersionReq](s, rpc.MPythonInstall))
	mux.Handle("POST /api/python/upgrade", post[rpc.PythonVersionReq](s, rpc.MPythonUpgrade))
	mux.Handle("POST /api/python/uninstall", post[rpc.PythonVersionReq](s, rpc.MPythonUninstall))
	mux.Handle("GET /api/php", get(s, rpc.MPHP))
	mux.Handle("POST /api/php/install", post[rpc.PHPVersionReq](s, rpc.MPHPInstall))
	mux.Handle("POST /api/php/upgrade", post[rpc.PHPVersionReq](s, rpc.MPHPUpgrade))
	mux.Handle("POST /api/php/uninstall", post[rpc.PHPVersionReq](s, rpc.MPHPUninstall))
	mux.Handle("GET /api/php/extensions", query(s, rpc.MPHPExtensions, func(q url.Values, r *rpc.PHPVersionReq) { r.Version = q.Get("version") }))
	mux.Handle("POST /api/php/extensions", post[rpc.PHPExtensionSetReq](s, rpc.MPHPExtensionSet))
	mux.Handle("GET /api/php/config", query(s, rpc.MPHPConfig, func(q url.Values, r *rpc.PHPVersionReq) { r.Version = q.Get("version") }))
	mux.Handle("POST /api/php/config", post[rpc.PHPConfigSetReq](s, rpc.MPHPConfigSet))

	mux.Handle("GET /api/phpmyadmin", get(s, rpc.MPMA))
	mux.Handle("POST /api/phpmyadmin/install", post[rpc.PMAInstallReq](s, rpc.MPMAInstall))
	mux.Handle("POST /api/phpmyadmin/settings", post[rpc.PMASettingsReq](s, rpc.MPMASettings))
	mux.Handle("POST /api/phpmyadmin/uninstall", post[rpc.Empty](s, rpc.MPMAUninstall))
	mux.Handle("POST /api/projects", post[rpc.ProjectSettings](s, rpc.MProjectsCreate))
	mux.Handle("GET /api/projects/{name}", named[rpc.ProjectNameReq](s, rpc.MProjectsGet, false))
	mux.Handle("POST /api/projects/{name}", named[rpc.ProjectSettings](s, rpc.MProjectsUpdate, true))
	mux.Handle("POST /api/projects/{name}/copies", named[rpc.ProjectCopiesReq](s, rpc.MProjectsCopies, true))
	mux.Handle("POST /api/projects/{name}/delete", named[rpc.ProjectNameReq](s, rpc.MProjectsDelete, true))
	mux.Handle("POST /api/projects/{name}/action", named[rpc.ProjectActionReq](s, rpc.MProjectsAction, true))
	mux.Handle("POST /api/projects/{name}/fix-permissions", named[rpc.ProjectNameReq](s, rpc.MProjectsFixPerms, true))
	mux.Handle("POST /api/projects/{name}/free-port", named[rpc.ProjectNameReq](s, rpc.MProjectsFreePort, true))
	mux.Handle("GET /api/projects/{name}/logs", http.HandlerFunc(s.projectLogs))

	// MariaDB, Redis and the background jobs that install and back them up.
	mux.Handle("GET /api/services", get(s, rpc.MServicesList))
	mux.Handle("POST /api/services/{name}/install", named[rpc.ServiceReq](s, rpc.MServiceInstall, true))
	mux.Handle("POST /api/services/{name}/action", named[rpc.ServiceActionReq](s, rpc.MServiceAction, true))
	mux.Handle("POST /api/services/{name}/upgrade", named[rpc.ServiceReq](s, rpc.MServiceUpgrade, true))
	mux.Handle("GET /api/services/{name}/config", named[rpc.ServiceReq](s, rpc.MServiceConfig, false))
	mux.Handle("POST /api/services/{name}/config", named[rpc.ServiceConfigSetReq](s, rpc.MServiceConfigSet, true))
	mux.Handle("POST /api/services/{name}/uninstall", named[rpc.ServiceUninstallReq](s, rpc.MServiceUninstall, true))
	mux.Handle("GET /api/services/{name}/logs", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		req := &rpc.ServiceLogsReq{Name: r.PathValue("name"), Source: q.Get("source"), After: q.Get("after")}
		if v := q.Get("lines"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 2000 {
				s.writeError(w, rpc.Invalid("Tham số lines không hợp lệ"))
				return
			}
			req.Lines = n
		}
		data, err := rpc.InvokeRaw(r.Context(), s.core, rpc.MServiceLogs, s.meta(r), req)
		if err != nil {
			s.writeError(w, err)
			return
		}
		writeRaw(w, r, data)
	}))
	mux.Handle("GET /api/jobs/{id}", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		after, _ := strconv.Atoi(r.URL.Query().Get("after"))
		data, err := rpc.InvokeRaw(r.Context(), s.core, rpc.MJobGet, s.meta(r), &rpc.JobReq{ID: r.PathValue("id"), After: after})
		if err != nil {
			s.writeError(w, err)
			return
		}
		writeRaw(w, r, data)
	}))
	mux.Handle("GET /api/mariadb", get(s, rpc.MMariaDB))
	mux.Handle("POST /api/mariadb/databases", post[rpc.MariaDBCreateReq](s, rpc.MMariaDBCreate))
	mux.Handle("POST /api/mariadb/databases/delete", post[rpc.MariaDBDropReq](s, rpc.MMariaDBDrop))
	mux.Handle("POST /api/mariadb/users/password", post[rpc.MariaDBPasswordReq](s, rpc.MMariaDBPassword))
	mux.Handle("POST /api/mariadb/users/password/show", post[rpc.MariaDBUserReq](s, rpc.MMariaDBPasswordShow))
	mux.Handle("POST /api/mariadb/tune", post[rpc.Empty](s, rpc.MMariaDBTune))
	mux.Handle("GET /api/mariadb/slow", query(s, rpc.MMariaDBSlow, func(q url.Values, r *rpc.MariaDBSlowReq) { r.Hours, _ = strconv.Atoi(q.Get("hours")) }))
	mux.Handle("POST /api/mariadb/index", post[rpc.MariaDBIndexReq](s, rpc.MMariaDBIndex))
	mux.Handle("GET /api/mariadb/backups", get(s, rpc.MMariaDBBackups))
	mux.Handle("POST /api/mariadb/backups", post[rpc.MariaDBDatabaseReq](s, rpc.MMariaDBBackup))
	mux.Handle("POST /api/mariadb/backups/delete", post[rpc.MariaDBBackupIDReq](s, rpc.MMariaDBBDelete))
	mux.Handle("POST /api/mariadb/backups/restore", post[rpc.MariaDBRestoreReq](s, rpc.MMariaDBRestore))
	mux.Handle("GET /api/mariadb/backups/download", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.download(w, r, rpc.MMariaDBDownload, url.Values{"id": {r.URL.Query().Get("id")}})
	}))
	mux.Handle("PUT /api/mariadb/import", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.streamUp(w, r, rpc.MMariaDBImport, url.Values{"database": {r.URL.Query().Get("database")}})
	}))
	mux.Handle("GET /api/redis", get(s, rpc.MRedis))
	mux.Handle("POST /api/redis/settings", post[rpc.RedisSettingsReq](s, rpc.MRedisSettings))

	// File manager.
	byPath := func(q url.Values, r *rpc.FilePathReq) { r.Path = q.Get("path") }
	mux.Handle("GET /api/files", query(s, rpc.MFilesList, byPath))
	mux.Handle("GET /api/files/read", query(s, rpc.MFilesRead, byPath))
	mux.Handle("GET /api/files/size", query(s, rpc.MFilesSize, byPath))
	mux.Handle("GET /api/files/search", query(s, rpc.MFilesSearch, func(q url.Values, r *rpc.FileSearchReq) {
		r.Path, r.Query = q.Get("path"), q.Get("q")
	}))
	mux.Handle("GET /api/files/owners", get(s, rpc.MFilesOwners))
	mux.Handle("GET /api/files/trash", get(s, rpc.MFilesTrash))
	mux.Handle("GET /api/files/download", http.HandlerFunc(s.fileDownload))
	mux.Handle("GET /api/files/view", http.HandlerFunc(s.fileView))
	mux.Handle("PUT /api/files/upload", http.HandlerFunc(s.fileUpload))
	mux.Handle("POST /api/files/write", postMax[rpc.FileWriteReq](s, rpc.MFilesWrite, maxFileWrite))
	mux.Handle("POST /api/files/mkdir", post[rpc.FilePathReq](s, rpc.MFilesMkdir))
	mux.Handle("POST /api/files/rename", post[rpc.FileRenameReq](s, rpc.MFilesRename))
	mux.Handle("POST /api/files/copy", postMax[rpc.FileTransferReq](s, rpc.MFilesCopy, maxFileNames))
	mux.Handle("POST /api/files/move", postMax[rpc.FileTransferReq](s, rpc.MFilesMove, maxFileNames))
	mux.Handle("POST /api/files/delete", postMax[rpc.FileDeleteReq](s, rpc.MFilesDelete, maxFileNames))
	mux.Handle("POST /api/files/chmod", post[rpc.FileChmodReq](s, rpc.MFilesChmod))
	mux.Handle("POST /api/files/chown", post[rpc.FileChownReq](s, rpc.MFilesChown))
	mux.Handle("POST /api/files/label", post[rpc.FileLabelReq](s, rpc.MFilesLabel))
	mux.Handle("POST /api/files/extract", post[rpc.FileExtractReq](s, rpc.MFilesExtract))
	mux.Handle("POST /api/files/compress", postMax[rpc.FileCompressReq](s, rpc.MFilesCompress, maxFileNames))
	mux.Handle("POST /api/files/trash/restore", post[rpc.TrashIDReq](s, rpc.MFilesRestore))
	mux.Handle("POST /api/files/trash/purge", post[rpc.TrashIDReq](s, rpc.MFilesPurge))

	// Scheduled tasks.
	mux.Handle("GET /api/tasks", get(s, rpc.MTasksList))
	mux.Handle("POST /api/tasks", post[rpc.TaskSettings](s, rpc.MTasksCreate))
	mux.Handle("POST /api/tasks/preview", post[rpc.TaskPreviewReq](s, rpc.MTasksPreview))
	mux.Handle("GET /api/tasks/{name}", named[rpc.TaskIDReq](s, rpc.MTasksGet, false))
	mux.Handle("POST /api/tasks/{name}", named[rpc.TaskSettings](s, rpc.MTasksUpdate, true))
	mux.Handle("POST /api/tasks/{name}/delete", named[rpc.TaskIDReq](s, rpc.MTasksDelete, true))
	mux.Handle("POST /api/tasks/{name}/toggle", named[rpc.TaskToggleReq](s, rpc.MTasksToggle, true))
	mux.Handle("POST /api/tasks/{name}/run", named[rpc.TaskIDReq](s, rpc.MTasksRun, true))
	mux.Handle("GET /api/tasks/{name}/runs/{run}", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("name"), 10, 64)
		run, _ := strconv.ParseInt(r.PathValue("run"), 10, 64)
		data, err := rpc.InvokeRaw(r.Context(), s.core, rpc.MTasksRunLog, s.meta(r), &rpc.TaskRunReq{ID: id, Run: run})
		if err != nil {
			s.writeError(w, err)
			return
		}
		writeRaw(w, r, data)
	}))

	// Backups made by backup tasks, and the storages they are copied to.
	mux.Handle("GET /api/backups", get(s, rpc.MBackupsList))
	mux.Handle("POST /api/backups/{name}/delete", named[rpc.BackupIDReq](s, rpc.MBackupsDelete, true))
	mux.Handle("POST /api/backups/{name}/restore", named[rpc.BackupRestoreReq](s, rpc.MBackupsRestore, true))
	mux.Handle("GET /api/backups/{name}/download", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.download(w, r, rpc.MBackupsDownload, url.Values{"id": {r.PathValue("name")}})
	}))
	mux.Handle("GET /api/backup-targets", get(s, rpc.MBackupTargets))
	mux.Handle("POST /api/backup-targets", post[rpc.BackupTarget](s, rpc.MBackupTargetSet))
	mux.Handle("POST /api/backup-targets/{name}/delete", named[rpc.BackupIDReq](s, rpc.MBackupTargetDelete, true))
	mux.Handle("POST /api/backup-targets/{name}/test", named[rpc.BackupIDReq](s, rpc.MBackupTargetTest, true))

	// Browser terminal: a websocket, relayed to a shell the core starts.
	mux.Handle("GET /api/terminal/ws", http.HandlerFunc(s.terminalWS))
	mux.Handle("GET /api/terminal/sessions", get(s, rpc.MTermList))
	mux.Handle("POST /api/terminal/sessions/close", post[rpc.TermCloseReq](s, rpc.MTermClose))

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		s.writeError(w, rpc.ErrNotFound)
	})
	return mux
}
