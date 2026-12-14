// Package web is the unprivileged, internet-facing half of the panel. It
// terminates TLS, hides everything behind the secret entrance, rate-limits,
// parses requests and serves the UI. It holds no credentials and cannot do
// anything privileged itself: every action is a typed call to the core,
// which checks the session on its own.
package web

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"runtime/debug"
	"strings"
	"time"

	"vpanel/internal/config"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
	"vpanel/internal/webui"
)

type Server struct {
	core    *rpc.Client
	cfg     *rpc.WebConfig
	gateKey []byte
	dev     bool
	log     *slog.Logger
	now     func() time.Time

	cookieSession string
	cookieGate    string

	limAll  *limiter // every request
	limAuth *limiter // sign-in and other secret-guessing endpoints
	limAPI  *limiter // the remote API (/papi/)
	probes  *probeReporter
	static  http.Handler
	api     http.Handler
	papi    http.Handler
	xorigin *http.CrossOriginProtection
}

// Run is the entry point of `vpanel web`.
func Run(ctx context.Context, log *slog.Logger) error {
	paths := config.Load()
	dev := config.DevMode()
	core := rpc.NewClient(paths.Socket())

	// The core may still be starting; wait for it rather than crash-loop.
	var cfg *rpc.WebConfig
	var err error
	for i := 0; ; i++ {
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		cfg, err = rpc.Invoke[rpc.Empty, rpc.WebConfig](cctx, core, rpc.MWebConfig, rpc.Meta{}, &rpc.Empty{})
		cancel()
		if err == nil {
			break
		}
		if i >= 30 || ctx.Err() != nil {
			return fmt.Errorf("cannot reach core at %s: %w", paths.Socket(), err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}

	s, err := New(core, cfg, dev, log)
	if err != nil {
		return err
	}
	s.Background(ctx)

	listen := cfg.Listen
	if dev {
		// Development mode serves plain HTTP, so it must never be reachable
		// from another machine, whatever address the core hands out.
		_, port, perr := net.SplitHostPort(cfg.Listen)
		if perr != nil {
			return fmt.Errorf("invalid listen address %q", cfg.Listen)
		}
		listen = net.JoinHostPort("127.0.0.1", port)
	}

	srv := &http.Server{
		Addr:              listen,
		Handler:           s,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    32 << 10,
		// TLS handshake noise from scanners is not worth a log line each.
		ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelDebug),
	}
	if !dev {
		cert, err := tls.X509KeyPair([]byte(cfg.TLSCertPEM), []byte(cfg.TLSKeyPEM))
		if err != nil {
			return fmt.Errorf("load tls certificate: %w", err)
		}
		srv.TLSConfig = &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{cert},
			CipherSuites: []uint16{
				tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
				tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
				tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
				tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
				tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305,
				tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305,
			},
		}
	}

	tcp, err := net.Listen("tcp", listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", listen, err)
	}
	var ln net.Listener = newLimitListener(tcp, maxConnsTotal, maxConnsPerIP)
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	log.Info("web ready", "listen", listen, "tls", !dev)
	if dev {
		// Browsers may resolve "localhost" to ::1 only; cover both loopbacks.
		if _, port, perr := net.SplitHostPort(listen); perr == nil {
			if ln6, lerr := net.Listen("tcp", net.JoinHostPort("::1", port)); lerr == nil {
				go func() { _ = srv.Serve(ln6) }()
			}
		}
		err = srv.Serve(ln)
	} else {
		err = srv.ServeTLS(ln, "", "")
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// New builds the web tier's HTTP handler. dev serves plain HTTP on loopback
// and therefore cannot use Secure, __Host- prefixed cookies.
func New(core *rpc.Client, cfg *rpc.WebConfig, dev bool, log *slog.Logger) (*Server, error) {
	key, err := base64.StdEncoding.DecodeString(cfg.GateKey)
	if err != nil || len(key) < 32 {
		return nil, errors.New("invalid gate key from core")
	}
	static, err := loadStatic(webui.FS())
	if err != nil {
		return nil, fmt.Errorf("load embedded ui: %w", err)
	}

	s := &Server{
		core:          core,
		cfg:           cfg,
		gateKey:       key,
		dev:           dev,
		log:           log,
		now:           time.Now,
		cookieSession: "__Host-vp_s",
		cookieGate:    "__Host-vp_g",
		limAll:        newLimiter(40, 160),
		limAuth:       newLimiter(10.0/60, 10),
		limAPI:        newLimiter(5, 30),
		probes:        newProbeReporter(core),
		static:        static,
		xorigin:       http.NewCrossOriginProtection(),
	}
	if dev {
		// Plain HTTP on loopback cannot carry __Host- cookies.
		s.cookieSession, s.cookieGate = "vp_s", "vp_g"
	}
	s.api = s.routes()
	s.papi = s.papiRoutes()
	return s, nil
}

// Background starts the periodic work: reporting probes to the core and
// sweeping idle rate-limit buckets.
func (s *Server) Background(ctx context.Context) {
	go s.probes.run(ctx, s.limAll, s.limAuth, s.limAPI)
}

// clientIP returns the peer address in canonical form: IPv4-mapped
// addresses as IPv4, no interface zone.
func clientIP(r *http.Request) string {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return ap.Addr().Unmap().WithZone("").String()
}

const csp = "default-src 'self'; script-src 'self'; style-src 'self'; style-src-attr 'unsafe-inline'; " +
	"img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; " +
	"form-action 'self'; frame-ancestors 'none'"

func securityHeaders(h http.Header) {
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
	h.Set("X-Robots-Tag", "noindex, nofollow")
}

func (s *Server) setCookie(w http.ResponseWriter, name, value string, maxAge int, sameSite http.SameSite) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   !s.dev,
		SameSite: sameSite,
	})
}

// The session cookie has no Max-Age: it dies with the browser, and the core
// enforces the real idle and absolute limits.
func (s *Server) setSessionCookie(w http.ResponseWriter, ticket string) {
	s.setCookie(w, s.cookieSession, ticket, 0, http.SameSiteStrictMode)
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	s.setCookie(w, s.cookieSession, "", -1, http.SameSiteStrictMode)
}

// crossSite reports whether the browser says this request was triggered by
// a different site (or a different port of this host).
func crossSite(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "cross-site", "same-site":
		return true
	}
	return false
}

// notFound is the answer to everything that has not passed the entrance. It
// is deliberately identical to Go's stock 404.
func notFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusNotFound)
	fmt.Fprintln(w, "404 page not found")
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if rec := recover(); rec != nil {
			if rec == http.ErrAbortHandler {
				panic(rec)
			}
			s.log.Error("panic in handler", "panic", rec, "stack", string(debug.Stack()))
			w.WriteHeader(http.StatusInternalServerError)
		}
	}()

	ip := clientIP(r)
	// Limits and the gate cookie work per key (an IPv4 address, an IPv6 /64,
	// or all of loopback), so rotating through one's own address block buys
	// nothing; the exact address is still what gets reported and logged.
	key := validate.KeyOf(ip)
	now := s.now()

	// ---- entrance ----
	// Until the gate is passed the only thing this port ever says is the
	// stock 404 below, even to a flood: no rate-limit status, no headers,
	// nothing that tells a scanner a panel is here. The 404 path does no
	// allocation-heavy work, so it needs no limiter of its own.
	entrance := "/" + s.cfg.Entrance
	p := strings.TrimSuffix(r.URL.Path, "/")
	if len(p) == len(entrance) && subtle.ConstantTimeCompare([]byte(p), []byte(entrance)) == 1 {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			notFound(w)
			return
		}
		// Lax, not Strict: the entrance is usually reached by clicking a saved
		// link from somewhere else, and a Strict cookie set on that response
		// would be withheld from the redirect that follows, leaving the
		// administrator staring at a 404. This cookie only reveals that a
		// panel exists; the session cookie, which grants access, is Strict.
		s.setCookie(w, s.cookieGate, newGateToken(s.gateKey, key, now), int(gateTTL.Seconds()), http.SameSiteLaxMode)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if strings.HasPrefix(r.URL.Path, papiPrefix) && s.servePAPI(w, r, ip, now) {
		return
	}
	gc, err := r.Cookie(s.cookieGate)
	if err != nil || !validGateToken(s.gateKey, key, gc.Value, now) {
		// A request a browser made on behalf of another site is not this
		// client probing. Any web page can make a visitor's browser fire
		// requests at this port (<img src=...>), and those never carry the
		// gate cookie; counting them would let that page get its visitor,
		// possibly the administrator, banned. Real scanners are not browsers
		// and send no such header; one that fakes it merely goes uncounted,
		// which costs nothing because the entrance cannot be guessed anyway.
		if !crossSite(r) {
			s.probes.add(ip, "entrance_probe", cleanHeader(r.Method+" "+r.URL.Path, 120))
		}
		notFound(w)
		return
	}

	// ---- past the gate ----
	if !s.limAll.allow(key, now) {
		s.writeError(w, rpc.ErrRateLimited)
		return
	}
	securityHeaders(w.Header())
	if strings.HasPrefix(r.URL.Path, "/api/") {
		s.serveAPI(w, r)
		return
	}
	s.static.ServeHTTP(w, r)
}

func (s *Server) serveAPI(w http.ResponseWriter, r *http.Request) {
	start := s.now()
	rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		// State-changing requests must come from our own pages: the browser
		// must say the request is same-origin, and the custom header (which
		// cross-site forms cannot send) must be present.
		if err := s.xorigin.Check(r); err != nil || r.Header.Get(csrfHeader) != csrfValue {
			s.writeError(rec, rpc.NewError(http.StatusForbidden, "bad_origin", "Yêu cầu không hợp lệ"))
			s.logAPI(r, rec.status, start)
			return
		}
	}
	s.api.ServeHTTP(rec, r)
	s.logAPI(r, rec.status, start)
}

// logAPI records changes and failures; successful polling reads are too
// frequent to be worth a line each.
func (s *Server) logAPI(r *http.Request, status int, start time.Time) {
	if r.Method == http.MethodGet && status < 400 {
		return
	}
	s.log.Info("api", "method", r.Method, "path", r.URL.Path, "status", status,
		"ip", clientIP(r), "ms", s.now().Sub(start).Milliseconds())
}

// limited wraps a handler with a per-address limiter and reports addresses
// that keep hitting it.
func (s *Server) limited(l *limiter, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r)
		if !l.allow(validate.KeyOf(ip), s.now()) {
			s.probes.add(ip, "rate_limited", cleanHeader(r.URL.Path, 120))
			s.writeError(w, rpc.ErrRateLimited)
			return
		}
		h.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
