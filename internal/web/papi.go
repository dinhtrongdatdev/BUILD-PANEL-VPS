package web

import (
	"net/http"
	"strings"
	"time"

	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

// The remote API (/papi/v1): what another program (a SaaS) calls with an
// API token made in Settings → API. It does not go through the secret
// entrance or the gate cookie, and it never uses the session cookie, so the
// browser checks against cross-site requests do not apply. A request
// without a bearer key that looks like ours gets the same stock 404 as any
// other stranger (and counts as a probe), so the port still says nothing to
// a scanner; a wrong key is refused by the core, which counts it as a
// failed sign-in.

const (
	papiPrefix    = "/papi/"
	bearerPrefix  = "Bearer vpk_"
	maxPAPIHeader = 128 + len("Bearer ")
)

// papiKey returns the API key of a request, or "".
func papiKey(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, bearerPrefix) || len(h) > maxPAPIHeader {
		return ""
	}
	return strings.TrimPrefix(h, "Bearer ")
}

// servePAPI handles a /papi/ request. It reports whether it did (false:
// the caller answers 404 like any request that has not passed the
// entrance).
func (s *Server) servePAPI(w http.ResponseWriter, r *http.Request, ip string, now time.Time) bool {
	key := papiKey(r)
	if key == "" {
		return false
	}
	if !s.limAPI.allow(validate.KeyOf(ip), now) {
		s.probes.add(ip, "rate_limited", cleanHeader(r.URL.Path, 120))
		s.writeError(w, rpc.ErrRateLimited)
		return true
	}
	securityHeaders(w.Header())
	start := now
	rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	s.papi.ServeHTTP(rec, r)
	s.logAPI(r, rec.status, start)
	return true
}

// papiMeta is the call context of a remote API request.
func (s *Server) papiMeta(r *http.Request) rpc.Meta {
	return rpc.Meta{ClientIP: clientIP(r), UserAgent: cleanHeader(r.UserAgent(), 256), APIKey: papiKey(r)}
}

// papiCall runs one core method with a request built from the URL (and
// the body, when there is one).
func papiCall(s *Server, method string, status int, hasBody bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req := &rpc.CustomDomainReq{}
		if hasBody {
			if err := decodeBody(w, r, req); err != nil {
				s.writeError(w, err)
				return
			}
		}
		req.Site = r.PathValue("site")
		if d := r.PathValue("domain"); d != "" {
			req.Domain = d
		}
		data, err := rpc.InvokeRaw(r.Context(), s.core, method, s.papiMeta(r), req)
		if err != nil {
			s.writeError(w, err)
			return
		}
		code := status
		// Adding a name the site already has is not a new resource.
		if code == http.StatusAccepted && !strings.Contains(string(data), `"created":true`) {
			code = http.StatusOK
		}
		h := w.Header()
		h.Set("Content-Type", "application/json; charset=utf-8")
		h.Set("Cache-Control", "no-store")
		w.WriteHeader(code)
		_, _ = w.Write(data)
	}
}

func (s *Server) papiRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("POST /papi/v1/sites/{site}/domains", papiCall(s, rpc.MPAPIDomainAdd, http.StatusAccepted, true))
	mux.Handle("GET /papi/v1/sites/{site}/domains/{domain}", papiCall(s, rpc.MPAPIDomainGet, http.StatusOK, false))
	mux.Handle("DELETE /papi/v1/sites/{site}/domains/{domain}", papiCall(s, rpc.MPAPIDomainRemove, http.StatusOK, false))
	mux.Handle("/papi/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.writeError(w, rpc.NewError(http.StatusNotFound, "not_found", "Không có endpoint này"))
	}))
	return mux
}
