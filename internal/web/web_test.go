package web

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vpanel/internal/auth"
	"vpanel/internal/config"
	"vpanel/internal/core"
	"vpanel/internal/rpc"
	"vpanel/internal/store"
)

// stack is the real web tier over TLS in front of a real core, both
// in-process: browser -> web (HTTPS, production cookies) -> RPC -> core.
type stack struct {
	t        testing.TB
	srv      *Server
	url      string
	entrance string
	pass     string
	http     *http.Client
	core     *core.Core
	secret   string // TOTP secret, once signIn has enrolled it
	db       *store.DB
}

func newStack(t testing.TB) *stack {
	t.Helper()
	t.Setenv("VPANEL_DEV", "1") // only relaxes the core's unix-peer check
	ctx := context.Background()
	dir := t.TempDir()
	paths := config.Paths{ConfDir: filepath.Join(dir, "etc"), DataDir: filepath.Join(dir, "lib"), RunDir: filepath.Join(dir, "run"), LogDir: filepath.Join(dir, "log")}
	db, err := store.Open(paths.DB())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	res, err := core.Bootstrap(ctx, db, core.BootstrapOptions{Port: 23456, Entrance: "webTestEntrance"})
	if err != nil {
		t.Fatal(err)
	}
	// these tests exercise the 2FA re-check, which a fresh panel has off
	if err := db.SetSetting(ctx, store.KeyStepUp, "1"); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c, err := core.New(ctx, paths, db, log, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	rpcSrv := httptest.NewServer(c.RPCServer(0))
	t.Cleanup(rpcSrv.Close)
	addr := rpcSrv.Listener.Addr().String()
	client := rpc.NewClientDial(func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", addr)
	})
	cfg, err := rpc.Invoke[rpc.Empty, rpc.WebConfig](ctx, client, rpc.MWebConfig, rpc.Meta{}, &rpc.Empty{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(client, cfg, false, log)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewTLSServer(s)
	t.Cleanup(ts.Close)

	hc := ts.Client()
	hc.Jar, _ = cookiejar.New(nil)
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &stack{t: t, srv: s, url: ts.URL, entrance: res.Entrance, pass: res.Password, http: hc, core: c, db: db}
}

type reply struct {
	status int
	header http.Header
	body   string
}

func (r reply) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(r.body), &m); err != nil {
		t.Fatalf("not JSON (%d): %q", r.status, r.body)
	}
	return m
}

func (r reply) errCode(t *testing.T) string {
	t.Helper()
	e, _ := r.json(t)["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

func (s *stack) do(method, path string, body any, hdr map[string]string) reply {
	s.t.Helper()
	var rd io.Reader
	if body != nil {
		switch b := body.(type) {
		case string:
			rd = strings.NewReader(b)
		default:
			raw, _ := json.Marshal(b)
			rd = bytes.NewReader(raw)
		}
	}
	req, err := http.NewRequest(method, s.url+path, rd)
	if err != nil {
		s.t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := s.http.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return reply{res.StatusCode, res.Header, string(raw)}
}

var apiHdr = map[string]string{"Content-Type": "application/json", "X-Requested-With": "vpanel"}

func (s *stack) post(path string, body any) reply { return s.do("POST", path, body, apiHdr) }
func (s *stack) get(path string) reply            { return s.do("GET", path, nil, nil) }

func (s *stack) passGate() {
	s.t.Helper()
	if r := s.get("/" + s.entrance); r.status != http.StatusSeeOther {
		s.t.Fatalf("entrance: %d", r.status)
	}
}

func cookieNamed(h http.Header, name string) *http.Cookie {
	res := http.Response{Header: h}
	for _, c := range res.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestNothingIsVisibleWithoutTheEntrance(t *testing.T) {
	s := newStack(t)
	for _, c := range []struct{ method, path string }{
		{"GET", "/"}, {"GET", "/index.html"}, {"GET", "/api/auth/me"}, {"GET", "/assets/app.js"},
		{"POST", "/api/auth/login"}, {"GET", "/wrongEntrance123"}, {"GET", "/" + s.entrance + "x"},
		{"GET", "/x/" + s.entrance}, {"POST", "/" + s.entrance},
	} {
		r := s.do(c.method, c.path, `{"username":"admin","password":"x"}`, apiHdr)
		if r.status != 404 || r.body != "404 page not found\n" {
			t.Errorf("%s %s: %d %q", c.method, c.path, r.status, r.body)
		}
		// Nothing that marks this as a panel.
		if r.header.Get("Content-Security-Policy") != "" || len(r.header.Values("Set-Cookie")) != 0 {
			t.Errorf("%s %s leaks headers: %v", c.method, c.path, r.header)
		}
	}
}

func TestEntranceSetsCookieAndUnlocks(t *testing.T) {
	s := newStack(t)
	r := s.get("/" + s.entrance + "/")
	if r.status != http.StatusSeeOther || r.header.Get("Location") != "/" {
		t.Fatalf("entrance: %d %v", r.status, r.header)
	}
	g := cookieNamed(r.header, "__Host-vp_g")
	// Lax so that following a saved link from another site still works; the
	// gate cookie grants nothing by itself.
	if g == nil || !g.HttpOnly || !g.Secure || g.SameSite != http.SameSiteLaxMode || g.Path != "/" || g.Domain != "" {
		t.Fatalf("gate cookie: %+v", g)
	}
	home := s.get("/")
	if home.status != 200 || !strings.HasPrefix(home.header.Get("Content-Type"), "text/html") {
		t.Fatalf("home: %d %v", home.status, home.header)
	}
	for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
		if home.header.Get(h) == "" {
			t.Errorf("missing %s", h)
		}
	}
	if csp := home.header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-eval") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("csp: %s", csp)
	}
	// Client-side routes get the app shell; missing files do not.
	if r := s.get("/logs"); r.status != 200 {
		t.Errorf("spa route: %d", r.status)
	}
	if r := s.get("/assets/missing.js"); r.status != 404 {
		t.Errorf("missing asset: %d", r.status)
	}
	me := s.get("/api/auth/me")
	if me.status != 401 || me.errCode(t) != "unauthorized" || me.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("me: %d %s", me.status, me.body)
	}
}

func TestStateChangingRequestsMustBeSameOrigin(t *testing.T) {
	s := newStack(t)
	s.passGate()
	creds := map[string]string{"username": "admin", "password": s.pass}
	json := "application/json"

	cases := []struct {
		name string
		hdr  map[string]string
		want int
		code string
	}{
		{"no custom header", map[string]string{"Content-Type": json}, 403, "bad_origin"},
		{"cross-site fetch", map[string]string{"Content-Type": json, "X-Requested-With": "vpanel", "Sec-Fetch-Site": "cross-site"}, 403, "bad_origin"},
		{"same-site but other port", map[string]string{"Content-Type": json, "X-Requested-With": "vpanel", "Sec-Fetch-Site": "same-site"}, 403, "bad_origin"},
		{"foreign origin", map[string]string{"Content-Type": json, "X-Requested-With": "vpanel", "Origin": "https://evil.example"}, 403, "bad_origin"},
		{"form content type", map[string]string{"Content-Type": "application/x-www-form-urlencoded", "X-Requested-With": "vpanel"}, 400, "invalid"},
	}
	for _, c := range cases {
		r := s.do("POST", "/api/auth/login", creds, c.hdr)
		if r.status != c.want || r.errCode(t) != c.code {
			t.Errorf("%s: %d %s", c.name, r.status, r.body)
		}
		if cookieNamed(r.header, "__Host-vp_s") != nil {
			t.Errorf("%s: a session cookie was issued", c.name)
		}
	}
	if r := s.do("POST", "/api/auth/login", creds, map[string]string{"Content-Type": json, "X-Requested-With": "vpanel", "Sec-Fetch-Site": "same-origin"}); r.status != 200 {
		t.Errorf("same-origin request refused: %d %s", r.status, r.body)
	}
}

func TestLoginFlowOverHTTP(t *testing.T) {
	s := newStack(t)
	s.passGate()

	if r := s.post("/api/auth/login", map[string]string{"username": "admin", "password": "wrong-password"}); r.status != 401 || r.errCode(t) != "invalid_credentials" {
		t.Fatalf("bad login: %d %s", r.status, r.body)
	}
	if r := s.post("/api/auth/login", map[string]any{"username": "admin", "password": s.pass, "admin": true}); r.status != 400 {
		t.Fatalf("unknown field accepted: %d %s", r.status, r.body)
	}
	if r := s.post("/api/auth/login", `{"username":"admin","password":"x"} {"again":1}`); r.status != 400 {
		t.Fatalf("trailing JSON accepted: %d", r.status)
	}

	r := s.post("/api/auth/login", map[string]string{"username": "admin", "password": s.pass})
	if r.status != 200 || r.json(t)["stage"] != "enroll" {
		t.Fatalf("login: %d %s", r.status, r.body)
	}
	if strings.Contains(r.body, "ticket") {
		t.Fatalf("session ticket leaked into the response body: %s", r.body)
	}
	sc := cookieNamed(r.header, "__Host-vp_s")
	if sc == nil || !sc.HttpOnly || !sc.Secure || sc.SameSite != http.SameSiteStrictMode || sc.Path != "/" || sc.MaxAge != 0 {
		t.Fatalf("session cookie: %+v", sc)
	}
	pending := sc.Value

	// Half-signed-in: the dashboard API is still closed.
	if r := s.get("/api/system/overview"); r.status != 401 {
		t.Fatalf("overview before 2FA: %d", r.status)
	}

	es := s.post("/api/auth/enroll/start", map[string]any{})
	if es.status != 200 {
		t.Fatalf("enroll start: %d %s", es.status, es.body)
	}
	secret, _ := es.json(t)["secret"].(string)
	if !strings.HasPrefix(es.json(t)["otpauth_url"].(string), "otpauth://totp/VPanel:admin") {
		t.Fatalf("otpauth url: %v", es.json(t)["otpauth_url"])
	}
	code, _ := auth.TOTPNow(secret, time.Now())
	ec := s.post("/api/auth/enroll/confirm", map[string]string{"code": code})
	if ec.status != 200 || ec.json(t)["stage"] != "full" || strings.Contains(ec.body, "ticket") {
		t.Fatalf("enroll confirm: %d %s", ec.status, ec.body)
	}
	if codes, _ := ec.json(t)["recovery_codes"].([]any); len(codes) != 10 {
		t.Fatalf("recovery codes: %v", ec.json(t)["recovery_codes"])
	}
	full := cookieNamed(ec.header, "__Host-vp_s")
	if full == nil || full.Value == pending {
		t.Fatal("session cookie was not rotated after 2FA")
	}

	me := s.get("/api/auth/me")
	if me.status != 200 || me.json(t)["stage"] != "full" || me.json(t)["totp_enabled"] != true {
		t.Fatalf("me: %d %s", me.status, me.body)
	}
	ov := s.get("/api/system/overview")
	if ov.status != 200 {
		t.Fatalf("overview: %d %s", ov.status, ov.body)
	}
	for _, k := range []string{"cpu", "mem", "disks", "net", "disk_io", "procs", "services", "host", "uptime_sec"} {
		if _, ok := ov.json(t)[k]; !ok {
			t.Errorf("overview missing %q", k)
		}
	}
	for _, p := range []string{"/api/system/history", "/api/system/tuning", "/api/audit?limit=5", "/api/audit/verify", "/api/logins", "/api/firewall/status", "/api/auth/sessions"} {
		if r := s.get(p); r.status != 200 {
			t.Errorf("GET %s: %d %s", p, r.status, r.body)
		}
	}
	for _, p := range []string{"/api/audit?limit=abc", "/api/audit?limit=0", "/api/audit?before=-1", "/api/audit?limit=100000"} {
		if r := s.get(p); r.status != 400 {
			t.Errorf("GET %s: %d", p, r.status)
		}
	}
	if r := s.get("/api/no/such/route"); r.status != 404 || r.errCode(t) != "not_found" {
		t.Errorf("unknown route: %d %s", r.status, r.body)
	}
	if r := s.do("DELETE", "/api/auth/me", nil, apiHdr); r.status != 404 && r.status != 405 {
		t.Errorf("wrong method: %d", r.status)
	}
	// Sensitive action is refused without a fresh 2FA check.
	if r := s.post("/api/firewall/unban", map[string]string{"ip": "203.0.113.9"}); r.status != 403 || r.errCode(t) != "elevation_required" {
		t.Errorf("unban without elevation: %d %s", r.status, r.body)
	}

	out := s.post("/api/auth/logout", map[string]any{})
	if out.status != 200 {
		t.Fatalf("logout: %d %s", out.status, out.body)
	}
	if c := cookieNamed(out.header, "__Host-vp_s"); c == nil || c.MaxAge >= 0 {
		t.Fatalf("logout did not clear the cookie: %+v", c)
	}
	if r := s.get("/api/auth/me"); r.status != 401 {
		t.Fatalf("me after logout: %d", r.status)
	}
	// Logging out twice is not an error.
	if r := s.post("/api/auth/logout", map[string]any{}); r.status != 200 {
		t.Fatalf("second logout: %d %s", r.status, r.body)
	}
}

func TestLoginEndpointIsRateLimited(t *testing.T) {
	s := newStack(t)
	// Freeze the web tier's clock so the limiter cannot refill mid-test,
	// however slow the machine is at hashing passwords.
	frozen := time.Now()
	s.srv.now = func() time.Time { return frozen }
	s.passGate()
	limited := 0
	for i := 0; i < 14; i++ {
		r := s.post("/api/auth/login", map[string]string{"username": "admin", "password": "nope-nope-nope"})
		switch r.status {
		case 401:
		case 429:
			if r.errCode(t) != "rate_limited" {
				t.Fatalf("429 body: %s", r.body)
			}
			limited++
		default:
			t.Fatalf("attempt %d: %d %s", i, r.status, r.body)
		}
	}
	if limited != 4 {
		t.Fatalf("expected the 11th-14th attempts to be limited, got %d limited", limited)
	}
}

func TestGateToken(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	now := time.Unix(1_800_000_000, 0)
	tok := newGateToken(key, "198.51.100.1", now)
	if !validGateToken(key, "198.51.100.1", tok, now.Add(time.Hour)) {
		t.Fatal("fresh token rejected")
	}
	if validGateToken(key, "198.51.100.2", tok, now) {
		t.Fatal("token accepted from another address")
	}
	if validGateToken(key, "198.51.100.1", tok, now.Add(gateTTL+time.Second)) {
		t.Fatal("expired token accepted")
	}
	if validGateToken(bytes.Repeat([]byte{8}, 32), "198.51.100.1", tok, now) {
		t.Fatal("token accepted under another key")
	}
	if validGateToken(key, "198.51.100.1", tok[:len(tok)-2]+"AA", now) || validGateToken(key, "198.51.100.1", "", now) || validGateToken(key, "198.51.100.1", "!!!", now) {
		t.Fatal("malformed token accepted")
	}
}

func TestLimiter(t *testing.T) {
	l := newLimiter(1, 3)
	now := time.Unix(1000, 0)
	for i := 0; i < 3; i++ {
		if !l.allow("a", now) {
			t.Fatalf("burst request %d denied", i)
		}
	}
	if l.allow("a", now) {
		t.Fatal("request over burst allowed")
	}
	if !l.allow("b", now) {
		t.Fatal("another key was affected")
	}
	if !l.allow("a", now.Add(1100*time.Millisecond)) {
		t.Fatal("token did not refill")
	}
	l.sweep(now.Add(time.Hour))
	if len(l.buckets) != 0 {
		t.Fatalf("sweep left %d buckets", len(l.buckets))
	}
	l.maxKeys = 1
	l.allow("x", now)
	if l.allow("y", now) {
		t.Fatal("limiter grew past its key cap")
	}
}

func TestWriteRawCompressesOnlyLargeGETReplies(t *testing.T) {
	big := []byte(`{"items":[` + strings.Repeat(`{"action":"auth.login","ok":true},`, 200) + `{}]}`)
	small := []byte(`{"stage":"full"}`)
	cases := []struct {
		name, method, accept string
		data                 []byte
		wantGzip             bool
	}{
		{"large GET", "GET", "gzip, br", big, true},
		{"small GET", "GET", "gzip", small, false},
		{"client without gzip", "GET", "", big, false},
		// POST replies can carry secrets (recovery codes): never compressed.
		{"large POST", "POST", "gzip", big, false},
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, "/api/x", nil)
		if c.accept != "" {
			req.Header.Set("Accept-Encoding", c.accept)
		}
		rec := httptest.NewRecorder()
		writeRaw(rec, req, c.data)
		got := rec.Header().Get("Content-Encoding") == "gzip"
		if got != c.wantGzip {
			t.Errorf("%s: gzip=%v, want %v", c.name, got, c.wantGzip)
			continue
		}
		body := rec.Body.Bytes()
		if got {
			zr, err := gzip.NewReader(bytes.NewReader(body))
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			body, _ = io.ReadAll(zr)
			if rec.Body.Len() >= len(c.data)/4 {
				t.Errorf("%s: compressed to %d of %d bytes, expected much less", c.name, rec.Body.Len(), len(c.data))
			}
		}
		if !bytes.Equal(body, c.data) {
			t.Errorf("%s: body was altered in transit", c.name)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: missing no-store", c.name)
		}
	}
}

func TestFloodNeverRevealsThePanelButLimitsKnownVisitors(t *testing.T) {
	s := newStack(t)
	// Far beyond any rate limit, without the entrance: still nothing but 404.
	for i := 0; i < 400; i++ {
		if r := s.get("/probe"); r.status != 404 || r.body != "404 page not found\n" {
			t.Fatalf("request %d before the gate: %d %q", i, r.status, r.body)
		}
	}
	// Past the gate the general limiter answers properly.
	s.passGate()
	limited := false
	for i := 0; i < 400; i++ {
		r := s.get("/api/auth/me")
		if r.status == 429 {
			if r.errCode(t) != "rate_limited" {
				t.Fatalf("429 body: %s", r.body)
			}
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("400 rapid requests past the gate were never rate limited")
	}
}

func TestConnectionLimit(t *testing.T) {
	base, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := newLimitListener(base, 10, 2)
	defer l.Close()
	accepted := make(chan net.Conn, 8)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			accepted <- c
		}
	}()
	dial := func() net.Conn {
		c, err := net.Dial("tcp", base.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	take := func() net.Conn {
		select {
		case c := <-accepted:
			return c
		case <-time.After(2 * time.Second):
			t.Fatal("connection within the limit was not accepted")
			return nil
		}
	}
	c1, c2 := dial(), dial()
	s1, s2 := take(), take()
	defer c1.Close()
	defer c2.Close()
	defer s2.Close()

	// A third connection from the same address is closed without being served.
	c3 := dial()
	c3.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := c3.Read(make([]byte, 1)); err == nil {
		t.Fatal("connection over the per-address limit was served")
	}
	c3.Close()
	select {
	case <-accepted:
		t.Fatal("connection over the limit reached the server")
	case <-time.After(100 * time.Millisecond):
	}

	// Closing one frees a slot, and closing twice does not free two.
	s1.Close()
	s1.Close()
	c4 := dial()
	defer c4.Close()
	s4 := take()
	defer s4.Close()
	c5 := dial()
	defer c5.Close()
	select {
	case <-accepted:
		t.Fatal("a double Close released two slots")
	case <-time.After(150 * time.Millisecond):
	}
	l.mu.Lock()
	total, n := l.total, len(l.perIP)
	l.mu.Unlock()
	if total != 2 || n != 1 {
		t.Fatalf("bookkeeping: total=%d addresses=%d", total, n)
	}
}

func TestRequestsAnotherSiteTriggersAreNotCountedAsProbes(t *testing.T) {
	s := newStack(t)
	pending := func() int {
		s.srv.probes.mu.Lock()
		defer s.srv.probes.mu.Unlock()
		n := 0
		for _, e := range s.srv.probes.counts {
			n += e.count
		}
		return n
	}
	// What <img src="https://panel:port/x"> on someone else's page produces:
	// a browser request without the gate cookie, marked cross-site.
	for _, site := range []string{"cross-site", "same-site"} {
		for i := 0; i < 40; i++ {
			r := s.do("GET", "/x.png", nil, map[string]string{"Sec-Fetch-Site": site, "Sec-Fetch-Dest": "image"})
			if r.status != 404 {
				t.Fatalf("status %d", r.status)
			}
		}
	}
	if n := pending(); n != 0 {
		t.Fatalf("%d cross-site requests were counted as probes; a web page could get its visitor banned", n)
	}
	// A scanner (no fetch metadata) and a mistyped address-bar URL still count.
	s.do("GET", "/admin", nil, nil)
	s.do("GET", "/admin", nil, map[string]string{"Sec-Fetch-Site": "none"})
	if n := pending(); n != 2 {
		t.Fatalf("direct probes counted = %d, want 2", n)
	}
}

func TestProjectAndFileRoutesAreWiredAndGuarded(t *testing.T) {
	s := newStack(t)
	s.signIn()

	list := s.get("/api/projects")
	if list.status != 200 {
		t.Fatalf("list: %d %s", list.status, list.body)
	}
	if d, _ := list.json(t)["defaults"].(map[string]any); d["next_port"] != float64(8081) || d["root"] != "/www/wwwroot" {
		t.Fatalf("defaults: %v", list.json(t)["defaults"])
	}
	if r := s.get("/api/projects/nope"); r.status != 404 || r.errCode(t) != "not_found" {
		t.Errorf("unknown project: %d %s", r.status, r.body)
	}
	if r := s.get("/api/projects/nope/logs?lines=99999"); r.status != 400 {
		t.Errorf("bad lines: %d %s", r.status, r.body)
	}
	// Anything that changes what runs, or as whom, needs the 2FA re-check.
	for _, c := range []struct {
		path string
		body any
	}{
		{"/api/projects", map[string]any{"name": "shop", "exec": "/www/wwwroot/shop/app", "port": 8081}},
		{"/api/projects/shop", map[string]any{"exec": "/www/wwwroot/shop/app", "port": 8082}},
		{"/api/projects/shop/delete", map[string]any{}},
		{"/api/projects/shop/fix-permissions", map[string]any{}},
	} {
		if r := s.post(c.path, c.body); r.status != 403 || r.errCode(t) != "elevation_required" {
			t.Errorf("POST %s: %d %s", c.path, r.status, r.body)
		}
	}
	// The name in the URL is the one that counts, whatever the body says.
	if r := s.post("/api/projects/shop/action", map[string]any{"name": "other", "action": "stop"}); r.status != 404 {
		t.Errorf("action on unknown project: %d %s", r.status, r.body)
	}

	// File manager: upload, list, download.
	octet := map[string]string{"Content-Type": "application/octet-stream", "X-Requested-With": "vpanel"}
	if r := s.do("PUT", "/api/files/upload?dir=/www/wwwroot&name=hello.txt", "xin chao", octet); r.status != 200 {
		t.Fatalf("upload: %d %s", r.status, r.body)
	}
	if r := s.do("PUT", "/api/files/upload?dir=/www/wwwroot&name=hello.txt", "x", octet); r.status != 409 || r.errCode(t) != "exists" {
		t.Errorf("upload over an existing file: %d %s", r.status, r.body)
	}
	// An upload is a state change like any other: no custom header, no entry.
	if r := s.do("PUT", "/api/files/upload?dir=/www/wwwroot&name=x.txt", "x", map[string]string{"Content-Type": "application/octet-stream"}); r.status != 403 || r.errCode(t) != "bad_origin" {
		t.Errorf("upload without the CSRF header: %d %s", r.status, r.body)
	}
	// Images are shown as themselves, and nothing else is: an .html served
	// from the panel's address would run as the panel.
	octets := map[string]string{"Content-Type": "application/octet-stream"}
	for k, v := range octet {
		octets[k] = v
	}
	for name, body := range map[string]string{"a.PNG": "\x89PNG", "b.svg": "<svg onload='x()'/>", "c.html": "<script>1</script>"} {
		if r := s.do("PUT", "/api/files/upload?dir=/www/wwwroot&name="+name, body, octets); r.status != 200 {
			t.Fatalf("upload %s: %d %s", name, r.status, r.body)
		}
	}
	if r := s.get("/api/files/view?path=/www/wwwroot/a.PNG"); r.status != 200 || r.header.Get("Content-Type") != "image/png" || r.body != "\x89PNG" {
		t.Errorf("view png: %d %v", r.status, r.header)
	}
	if r := s.get("/api/files/view?path=/www/wwwroot/b.svg"); r.status != 200 || r.header.Get("Content-Type") != "image/svg+xml" ||
		!strings.HasPrefix(r.header.Get("Content-Security-Policy"), "sandbox; default-src 'none'") {
		t.Errorf("view svg: %d %v", r.status, r.header)
	}
	if r := s.post("/api/files/mkdir", map[string]any{"path": "/www/wwwroot/dir.png"}); r.status != 200 {
		t.Fatalf("mkdir: %d %s", r.status, r.body)
	}
	for _, p := range []string{"/www/wwwroot/c.html", "/www/wwwroot/hello.txt", "/www/wwwroot/dir.png", "/etc/x.png", ""} {
		if r := s.get("/api/files/view?path=" + p); r.status == 200 {
			t.Errorf("view %q: %d %v", p, r.status, r.header)
		}
	}
	// The editor saves files much larger than an ordinary request (up to
	// its 2 MB), and says so plainly when one is too large.
	big := strings.Repeat("dòng có dấu \"ngoặc\" và \\ gạch\n", 9000) // ~350 KB, longer as JSON
	if r := s.post("/api/files/write", map[string]any{"path": "/www/wwwroot/big.txt", "content": big, "create": true}); r.status != 200 {
		t.Fatalf("saving a large file: %d %.300s", r.status, r.body)
	}
	if r := s.get("/api/files/read?path=/www/wwwroot/big.txt"); r.status != 200 || !strings.Contains(r.body, "ngoặc") {
		t.Fatalf("read back: %d %.200s", r.status, r.body)
	}
	if r := s.post("/api/files/write", map[string]any{"path": "/www/wwwroot/big.txt", "content": strings.Repeat("x", 17<<20)}); r.status != 400 || !strings.Contains(r.body, "quá lớn") {
		t.Errorf("too large: %d %.200s", r.status, r.body)
	}
	if r := s.post("/api/files/mkdir", map[string]any{"path": "/www/wwwroot/d", "pad": strings.Repeat("x", 100<<10)}); r.status != 400 {
		t.Errorf("ordinary requests stay small: %d", r.status)
	}
	// A thousand files and more in one action: refused for what they are
	// (not there), not for the length of the request.
	many := make([]string, 2000)
	for i := range many {
		many[i] = fmt.Sprintf("/www/wwwroot/shop/storage/uploads/anh-san-pham-%04d.jpg", i)
	}
	for _, action := range []string{"delete", "copy", "move", "compress"} {
		body := map[string]any{"paths": many}
		switch action {
		case "copy", "move":
			body = map[string]any{"sources": many, "dest": "/www/wwwroot"}
		case "compress":
			body["dest"] = "/www/wwwroot/many.zip"
		}
		if r := s.post("/api/files/"+action, body); r.status != 404 {
			t.Errorf("%s of 2,000 files: %d %.200s", action, r.status, r.body)
		}
	}
	if r := s.get("/api/files?path=/www/wwwroot"); r.status != 200 || !strings.Contains(r.body, `"name":"hello.txt"`) {
		t.Fatalf("list: %d %s", r.status, r.body)
	}
	dl := s.get("/api/files/download?path=/www/wwwroot/hello.txt")
	if dl.status != 200 || dl.body != "xin chao" {
		t.Fatalf("download: %d %q", dl.status, dl.body)
	}
	// A downloaded file is never rendered in the panel's origin.
	if cd := dl.header.Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment;") {
		t.Errorf("Content-Disposition: %q", cd)
	}
	if csp := dl.header.Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") || dl.header.Get("Content-Type") != "application/octet-stream" {
		t.Errorf("download headers: %v", dl.header)
	}
	if r := s.get("/api/files/download?path=/etc/passwd"); r.status != 400 {
		t.Errorf("download outside the area: %d %s", r.status, r.body)
	}
	if r := s.get("/api/files/read?path=/www/wwwroot/../../etc/shadow"); r.status != 400 {
		t.Errorf("read with ..: %d %s", r.status, r.body)
	}
}
