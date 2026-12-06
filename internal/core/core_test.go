package core

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vpanel/internal/auth"
	"vpanel/internal/config"
	"vpanel/internal/rpc"
	"vpanel/internal/store"
)

// harness runs a real Core behind its real dispatcher and talks to it with
// the real client, over a loopback listener instead of the unix socket.
type harness struct {
	t      *testing.T
	core   *Core
	client *rpc.Client
	db     *store.DB
	now    time.Time
	pass   string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	t.Setenv("VPANEL_DEV", "1") // disables the peer-uid check, as on any non-Linux host
	ctx := context.Background()
	dir := t.TempDir()
	paths := config.Paths{ConfDir: filepath.Join(dir, "etc"), DataDir: filepath.Join(dir, "lib"), RunDir: filepath.Join(dir, "run"), LogDir: filepath.Join(dir, "log")}
	db, err := store.Open(paths.DB())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	res, err := Bootstrap(ctx, db, BootstrapOptions{Port: 23456, Entrance: "testEntrance1"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Password == "" || res.Username != "admin" || res.Fingerprint == "" {
		t.Fatalf("bootstrap result: %+v", res)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c, err := New(ctx, paths, db, log, true)
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, core: c, db: db, now: time.Unix(1_800_000_000, 0), pass: res.Password}
	c.SetClock(func() time.Time { return h.now })

	ts := httptest.NewServer(c.RPCServer(0))
	t.Cleanup(ts.Close)
	addr := ts.Listener.Addr().String()
	h.client = rpc.NewClientDial(func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", addr)
	})
	return h
}

func call[Req, Resp any](h *harness, method string, m rpc.Meta, req *Req) (*Resp, error) {
	return rpc.Invoke[Req, Resp](context.Background(), h.client, method, m, req)
}

func wantCode(t *testing.T, err error, status int, code string) {
	t.Helper()
	var e *rpc.Error
	if !errors.As(err, &e) {
		t.Fatalf("want %d %s, got %v", status, code, err)
	}
	if e.Status != status || e.Code != code {
		t.Fatalf("want %d %s, got %d %s (%s)", status, code, e.Status, e.Code, e.Message)
	}
}

const adminIP = "198.51.100.10"

// signIn runs the whole first login (password, 2FA enrolment) and returns a
// full-session meta plus the TOTP secret and recovery codes.
func (h *harness) signIn() (rpc.Meta, string, []string) {
	h.t.Helper()
	m := rpc.Meta{ClientIP: adminIP, UserAgent: "test"}
	lr, err := call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, m, &rpc.LoginReq{Username: "admin", Password: h.pass})
	if err != nil || lr.Stage != rpc.StageEnroll || lr.Ticket == "" {
		h.t.Fatalf("login: %+v %v", lr, err)
	}
	m.Ticket = lr.Ticket
	es, err := call[rpc.Empty, rpc.EnrollStartResp](h, rpc.MAuthEnrollStart, m, &rpc.Empty{})
	if err != nil || es.Secret == "" {
		h.t.Fatalf("enroll start: %v", err)
	}
	code, _ := auth.TOTPNow(es.Secret, h.now)
	ec, err := call[rpc.CodeReq, rpc.EnrollConfirmResp](h, rpc.MAuthEnrollConfirm, m, &rpc.CodeReq{Code: code})
	if err != nil || ec.Stage != rpc.StageFull || len(ec.RecoveryCodes) != 10 || ec.Ticket == "" {
		h.t.Fatalf("enroll confirm: %+v %v", ec, err)
	}
	pending := m.Ticket
	m.Ticket = ec.Ticket
	if pending == m.Ticket {
		h.t.Fatal("ticket was not rotated on promotion")
	}
	// The pre-2FA ticket must be dead.
	old := m
	old.Ticket = pending
	_, err = call[rpc.Empty, rpc.MeResp](h, rpc.MAuthMe, old, &rpc.Empty{})
	wantCode(h.t, err, 401, "unauthorized")
	return m, es.Secret, ec.RecoveryCodes
}

func (h *harness) code(secret string) string {
	// Step into a fresh TOTP period so the code has not been used yet.
	h.now = h.now.Add(31 * time.Second)
	c, _ := auth.TOTPNow(secret, h.now)
	return c
}

func TestEveryPrivilegedMethodNeedsASession(t *testing.T) {
	h := newHarness(t)
	open := map[string]bool{rpc.MWebConfig: true, rpc.MGuardReport: true, rpc.MAuthLogin: true}
	for _, name := range []string{
		rpc.MAuthTOTP, rpc.MAuthEnrollStart, rpc.MAuthEnrollConfirm, rpc.MAuthMe, rpc.MAuthLogout,
		rpc.MAuthElevate, rpc.MAuthPassword, rpc.MAuthRecoveryRegen, rpc.MAuthSessions, rpc.MAuthSessionRevoke,
		rpc.MSystemOverview, rpc.MSystemHistory, rpc.MSystemTuning,
		rpc.MAuditList, rpc.MAuditVerify, rpc.MLoginsList,
		rpc.MFirewallStatus, rpc.MFirewallUnban,
	} {
		if open[name] {
			t.Fatalf("%s must not be open", name)
		}
		for _, ticket := range []string{"", "not-a-real-ticket"} {
			_, err := call[rpc.Empty, rpc.Empty](h, name, rpc.Meta{ClientIP: adminIP, Ticket: ticket}, &rpc.Empty{})
			wantCode(t, err, 401, "unauthorized")
		}
	}
	_, err := call[rpc.Empty, rpc.Empty](h, "No.Such", rpc.Meta{}, &rpc.Empty{})
	wantCode(t, err, 404, "not_found")
}

func TestPendingSessionCannotReachFullMethods(t *testing.T) {
	h := newHarness(t)
	m := rpc.Meta{ClientIP: adminIP}
	lr, err := call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, m, &rpc.LoginReq{Username: "admin", Password: h.pass})
	if err != nil {
		t.Fatal(err)
	}
	m.Ticket = lr.Ticket
	// Password alone is not enough for anything beyond finishing 2FA.
	for _, name := range []string{rpc.MSystemOverview, rpc.MAuditList, rpc.MFirewallStatus, rpc.MAuthSessions, rpc.MFirewallUnban} {
		_, err := call[rpc.Empty, rpc.Empty](h, name, m, &rpc.Empty{})
		wantCode(t, err, 401, "unauthorized")
	}
	me, err := call[rpc.Empty, rpc.MeResp](h, rpc.MAuthMe, m, &rpc.Empty{})
	if err != nil || me.Stage != rpc.StageEnroll || me.Hostname != "" {
		t.Fatalf("me while pending: %+v %v", me, err)
	}
	// A pending session expires quickly.
	h.now = h.now.Add(pendingTTL + time.Second)
	_, err = call[rpc.Empty, rpc.MeResp](h, rpc.MAuthMe, m, &rpc.Empty{})
	wantCode(t, err, 401, "unauthorized")
}

func TestFullLoginElevationAndAudit(t *testing.T) {
	h := newHarness(t)
	m, secret, recovery := h.signIn()

	me, err := call[rpc.Empty, rpc.MeResp](h, rpc.MAuthMe, m, &rpc.Empty{})
	if err != nil || me.Stage != rpc.StageFull || !me.TOTPEnabled || me.RecoveryLeft != 10 {
		t.Fatalf("me: %+v %v", me, err)
	}
	if _, err := call[rpc.Empty, rpc.OverviewResp](h, rpc.MSystemOverview, m, &rpc.Empty{}); err != nil {
		t.Fatalf("overview: %v", err)
	}
	tr, err := call[rpc.Empty, rpc.TuningResp](h, rpc.MSystemTuning, m, &rpc.Empty{})
	if err != nil || tr.Plan.MariaDB.BufferPoolMB == 0 || tr.Hardware.Cores == 0 {
		t.Fatalf("tuning: %+v %v", tr, err)
	}

	// The session is bound to the address it was created on.
	other := m
	other.ClientIP = "203.0.113.77"
	_, err = call[rpc.Empty, rpc.MeResp](h, rpc.MAuthMe, other, &rpc.Empty{})
	wantCode(t, err, 401, "unauthorized")
	if _, err := call[rpc.Empty, rpc.MeResp](h, rpc.MAuthMe, m, &rpc.Empty{}); err != nil {
		t.Fatalf("replay from another address must not kill the real session: %v", err)
	}

	// Sensitive action: refused until 2FA is re-entered.
	h.db.Exec("INSERT INTO bans(ip, reason, until, count, created_at) VALUES('203.0.113.9', 'test', ?, 1, ?)", h.now.Add(time.Hour).Unix(), h.now.Unix())
	_, err = call[rpc.UnbanReq, rpc.Empty](h, rpc.MFirewallUnban, m, &rpc.UnbanReq{IP: "203.0.113.9"})
	wantCode(t, err, 403, "elevation_required")

	// The code used for enrolment cannot be replayed to elevate.
	stale, _ := auth.TOTPNow(secret, h.now)
	_, err = call[rpc.CodeReq, rpc.ElevateResp](h, rpc.MAuthElevate, m, &rpc.CodeReq{Code: stale})
	wantCode(t, err, 400, "invalid_code")
	// Recovery codes do not elevate either.
	_, err = call[rpc.CodeReq, rpc.ElevateResp](h, rpc.MAuthElevate, m, &rpc.CodeReq{Code: recovery[0]})
	wantCode(t, err, 400, "invalid_code")

	el, err := call[rpc.CodeReq, rpc.ElevateResp](h, rpc.MAuthElevate, m, &rpc.CodeReq{Code: h.code(secret)})
	if err != nil || el.ElevatedUntil != h.now.Add(elevateTTL).Unix() {
		t.Fatalf("elevate: %+v %v", el, err)
	}
	if _, err := call[rpc.UnbanReq, rpc.Empty](h, rpc.MFirewallUnban, m, &rpc.UnbanReq{IP: "203.0.113.9"}); err != nil {
		t.Fatalf("unban after elevation: %v", err)
	}
	fs, err := call[rpc.Empty, rpc.FirewallStatus](h, rpc.MFirewallStatus, m, &rpc.Empty{})
	if err != nil || len(fs.Bans) != 0 {
		t.Fatalf("firewall status: %+v %v", fs, err)
	}
	// Elevation wears off.
	h.now = h.now.Add(elevateTTL + time.Second)
	_, err = call[rpc.UnbanReq, rpc.Empty](h, rpc.MFirewallUnban, m, &rpc.UnbanReq{IP: "203.0.113.9"})
	wantCode(t, err, 403, "elevation_required")

	// Audit trail: every step above is there, and the chain is intact.
	al, err := call[rpc.ListReq, rpc.AuditListResp](h, rpc.MAuditList, m, &rpc.ListReq{})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, it := range al.Items {
		seen[it.Action] = true
	}
	for _, want := range []string{"auth.login", "auth.2fa_enable", "auth.elevate", "firewall.unban"} {
		if !seen[want] {
			t.Errorf("audit log is missing %s (have %v)", want, seen)
		}
	}
	av, err := call[rpc.Empty, rpc.AuditVerifyResp](h, rpc.MAuditVerify, m, &rpc.Empty{})
	if err != nil || !av.OK || av.Count < 4 {
		t.Fatalf("audit verify: %+v %v", av, err)
	}
	h.db.Exec("UPDATE audit SET detail = 'tampered' WHERE id = 2")
	av, _ = call[rpc.Empty, rpc.AuditVerifyResp](h, rpc.MAuditVerify, m, &rpc.Empty{})
	if av.OK || av.BrokenAt != 2 {
		t.Fatalf("tampering not detected: %+v", av)
	}

	// Idle timeout ends the session.
	h.now = h.now.Add(defaultIdle + time.Minute)
	_, err = call[rpc.Empty, rpc.MeResp](h, rpc.MAuthMe, m, &rpc.Empty{})
	wantCode(t, err, 401, "unauthorized")
}

func TestSecondLoginTOTPAndRecoveryCodes(t *testing.T) {
	h := newHarness(t)
	first, secret, recovery := h.signIn()

	login := func() rpc.Meta {
		m := rpc.Meta{ClientIP: adminIP}
		lr, err := call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, m, &rpc.LoginReq{Username: "admin", Password: h.pass})
		if err != nil || lr.Stage != rpc.StageTOTP {
			t.Fatalf("login: %+v %v", lr, err)
		}
		m.Ticket = lr.Ticket
		return m
	}

	// TOTP code.
	m := login()
	sr, err := call[rpc.CodeReq, rpc.StageResp](h, rpc.MAuthTOTP, m, &rpc.CodeReq{Code: h.code(secret)})
	if err != nil || sr.Stage != rpc.StageFull || sr.Ticket == "" || sr.Ticket == m.Ticket {
		t.Fatalf("totp: %+v %v", sr, err)
	}
	second := m
	second.Ticket = sr.Ticket

	// A recovery code works exactly once.
	m = login()
	if _, err := call[rpc.CodeReq, rpc.StageResp](h, rpc.MAuthTOTP, m, &rpc.CodeReq{Code: recovery[4]}); err != nil {
		t.Fatalf("recovery code: %v", err)
	}
	m = login()
	_, err = call[rpc.CodeReq, rpc.StageResp](h, rpc.MAuthTOTP, m, &rpc.CodeReq{Code: recovery[4]})
	wantCode(t, err, 400, "invalid_code")
	me, _ := call[rpc.Empty, rpc.MeResp](h, rpc.MAuthMe, second, &rpc.Empty{})
	if me.RecoveryLeft != 9 {
		t.Fatalf("recovery left = %d", me.RecoveryLeft)
	}

	// Sessions list and revoke.
	sl, err := call[rpc.Empty, rpc.SessionsResp](h, rpc.MAuthSessions, second, &rpc.Empty{})
	if err != nil || len(sl.Sessions) != 3 {
		t.Fatalf("sessions: %+v %v", sl, err)
	}
	var cur, target string
	for _, s := range sl.Sessions {
		if s.Current {
			cur = s.ID
		} else if target == "" {
			target = s.ID
		}
	}
	if cur == "" || target == "" {
		t.Fatalf("no current/other session in %+v", sl.Sessions)
	}
	if _, err := call[rpc.SessionRevokeReq, rpc.Empty](h, rpc.MAuthSessionRevoke, second, &rpc.SessionRevokeReq{ID: target}); err != nil {
		t.Fatal(err)
	}

	// Changing the password needs the old password and a fresh code, and
	// ends every other session.
	const newPass = "a-Much-Better-Passw0rd"
	_, err = call[rpc.ChangePasswordReq, rpc.Empty](h, rpc.MAuthPassword, second, &rpc.ChangePasswordReq{Old: "wrong", New: newPass, Code: h.code(secret)})
	wantCode(t, err, 400, "wrong_password")
	_, err = call[rpc.ChangePasswordReq, rpc.Empty](h, rpc.MAuthPassword, second, &rpc.ChangePasswordReq{Old: h.pass, New: "short", Code: h.code(secret)})
	wantCode(t, err, 400, "invalid")
	if _, err := call[rpc.ChangePasswordReq, rpc.Empty](h, rpc.MAuthPassword, second, &rpc.ChangePasswordReq{Old: h.pass, New: newPass, Code: h.code(secret)}); err != nil {
		t.Fatalf("change password: %v", err)
	}
	if _, err := call[rpc.Empty, rpc.MeResp](h, rpc.MAuthMe, second, &rpc.Empty{}); err != nil {
		t.Fatalf("current session should survive a password change: %v", err)
	}
	_, err = call[rpc.Empty, rpc.MeResp](h, rpc.MAuthMe, first, &rpc.Empty{})
	wantCode(t, err, 401, "unauthorized")
	_, err = call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, rpc.Meta{ClientIP: adminIP}, &rpc.LoginReq{Username: "admin", Password: h.pass})
	wantCode(t, err, 401, "invalid_credentials")

	// Logout.
	if _, err := call[rpc.Empty, rpc.Empty](h, rpc.MAuthLogout, second, &rpc.Empty{}); err != nil {
		t.Fatal(err)
	}
	_, err = call[rpc.Empty, rpc.MeResp](h, rpc.MAuthMe, second, &rpc.Empty{})
	wantCode(t, err, 401, "unauthorized")
}

func TestBruteForceGetsBanned(t *testing.T) {
	h := newHarness(t)
	attacker := rpc.Meta{ClientIP: "203.0.113.200", UserAgent: "hydra"}
	for i := 0; i < maxLoginFails-1; i++ {
		_, err := call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, attacker, &rpc.LoginReq{Username: "admin", Password: "guess"})
		wantCode(t, err, 401, "invalid_credentials")
	}
	// Unknown users are indistinguishable from wrong passwords.
	_, err := call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, attacker, &rpc.LoginReq{Username: "nobody", Password: "guess"})
	wantCode(t, err, 429, "banned")
	// Even the right password is refused while banned.
	_, err = call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, attacker, &rpc.LoginReq{Username: "admin", Password: h.pass})
	wantCode(t, err, 429, "banned")

	// Someone else is unaffected, and sees the ban and the attempts.
	m, _, _ := h.signIn()
	fs, err := call[rpc.Empty, rpc.FirewallStatus](h, rpc.MFirewallStatus, m, &rpc.Empty{})
	if err != nil || len(fs.Bans) != 1 || fs.Bans[0].IP != "203.0.113.200" || fs.Bans[0].Until != h.now.Add(banSteps[0]).Unix() {
		t.Fatalf("bans: %+v %v", fs, err)
	}
	ll, err := call[rpc.ListReq, rpc.LoginsListResp](h, rpc.MLoginsList, m, &rpc.ListReq{Limit: 3})
	if err != nil || len(ll.Items) != 3 || ll.NextBefore == 0 || !ll.Items[0].OK {
		t.Fatalf("logins: %+v %v", ll, err)
	}

	// The ban lapses, and a repeat offence is banned for longer.
	h.now = h.now.Add(banSteps[0] + failWindow + time.Second)
	for i := 0; i < maxLoginFails; i++ {
		call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, attacker, &rpc.LoginReq{Username: "admin", Password: "guess"})
	}
	var until int64
	var count int
	h.db.QueryRow("SELECT until, count FROM bans WHERE ip = '203.0.113.200'").Scan(&until, &count)
	if count != 2 || until != h.now.Add(banSteps[1]).Unix() {
		t.Fatalf("escalation: count=%d until=%d want %d", count, until, h.now.Add(banSteps[1]).Unix())
	}
}

func TestProbesAndWrongCodesAreContained(t *testing.T) {
	h := newHarness(t)
	// Entrance probing reported by the web tier leads to a ban.
	scanner := "203.0.113.50"
	for i := 0; i < 3; i++ {
		if _, err := call[rpc.GuardReport, rpc.Empty](h, rpc.MGuardReport, rpc.Meta{}, &rpc.GuardReport{IP: scanner, Kind: "entrance_probe", Detail: "GET /admin", Count: 10}); err != nil {
			t.Fatal(err)
		}
	}
	if !h.core.isBanned(context.Background(), scanner) {
		t.Fatal("scanner not banned after 30 probes")
	}
	_, err := call[rpc.GuardReport, rpc.Empty](h, rpc.MGuardReport, rpc.Meta{}, &rpc.GuardReport{IP: "not an ip", Kind: "entrance_probe"})
	wantCode(t, err, 400, "invalid")
	_, err = call[rpc.GuardReport, rpc.Empty](h, rpc.MGuardReport, rpc.Meta{}, &rpc.GuardReport{IP: scanner, Kind: "made_up"})
	wantCode(t, err, 400, "invalid")
	// Loopback is never banned (the panel must not lock out local tools).
	for i := 0; i < 4; i++ {
		call[rpc.GuardReport, rpc.Empty](h, rpc.MGuardReport, rpc.Meta{}, &rpc.GuardReport{IP: "127.0.0.1", Kind: "entrance_probe", Count: 100})
	}
	if h.core.isBanned(context.Background(), "127.0.0.1") {
		t.Fatal("loopback was banned")
	}

	// Guessing the 2FA code destroys the half-open session.
	_, secret, _ := h.signIn()
	_ = secret
	m := rpc.Meta{ClientIP: "198.51.100.99"}
	lr, err := call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, m, &rpc.LoginReq{Username: "admin", Password: h.pass})
	if err != nil {
		t.Fatal(err)
	}
	m.Ticket = lr.Ticket
	for i := 0; i < maxCodeFails-1; i++ {
		_, err = call[rpc.CodeReq, rpc.StageResp](h, rpc.MAuthTOTP, m, &rpc.CodeReq{Code: "000000"})
		wantCode(t, err, 400, "invalid_code")
	}
	_, err = call[rpc.CodeReq, rpc.StageResp](h, rpc.MAuthTOTP, m, &rpc.CodeReq{Code: "000000"})
	wantCode(t, err, 429, "banned")
	var n int
	h.db.QueryRow("SELECT COUNT(*) FROM sessions WHERE ip = '198.51.100.99'").Scan(&n)
	if n != 0 {
		t.Fatalf("half-open session survived %d wrong codes", maxCodeFails)
	}
}

func TestWebConfigAndStrictDecoding(t *testing.T) {
	h := newHarness(t)
	wc, err := call[rpc.Empty, rpc.WebConfig](h, rpc.MWebConfig, rpc.Meta{}, &rpc.Empty{})
	if err != nil || wc.Entrance != "testEntrance1" || wc.TLSCertPEM == "" || wc.TLSKeyPEM == "" || wc.GateKey == "" {
		t.Fatalf("web config: %+v %v", wc, err)
	}
	// Unknown fields are rejected rather than ignored.
	type sneaky struct {
		Username string `json:"username"`
		Password string `json:"password"`
		IsAdmin  bool   `json:"is_admin"`
	}
	_, err = call[sneaky, rpc.LoginResp](h, rpc.MAuthLogin, rpc.Meta{ClientIP: adminIP}, &sneaky{Username: "admin", Password: h.pass, IsAdmin: true})
	wantCode(t, err, 400, "invalid")
}

func TestBanIsSoftWhileAdminIsSignedInFromThatAddress(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()
	h.now = h.now.Add(time.Second)

	// Someone on the administrator's own address keeps getting the password wrong.
	same := rpc.Meta{ClientIP: adminIP, UserAgent: "second tab"}
	for i := 0; i < maxLoginFails; i++ {
		call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, same, &rpc.LoginReq{Username: "admin", Password: "guess"})
	}
	// New sign-ins from that address are locked out...
	_, err := call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, same, &rpc.LoginReq{Username: "admin", Password: h.pass})
	wantCode(t, err, 429, "banned")
	// ...but the administrator's live session is untouched,
	if _, err := call[rpc.Empty, rpc.MeResp](h, rpc.MAuthMe, m, &rpc.Empty{}); err != nil {
		t.Fatalf("the signed-in administrator was cut off by a ban on their own address: %v", err)
	}
	// and the ban is recorded as sign-in-only, so it is never pushed to the firewall.
	var soft int
	var reason string
	if err := h.db.QueryRow("SELECT soft, reason FROM bans WHERE ip = ?", adminIP).Scan(&soft, &reason); err != nil {
		t.Fatal(err)
	}
	if soft != 1 || !strings.Contains(reason, "chỉ khóa đăng nhập") {
		t.Fatalf("soft=%d reason=%q", soft, reason)
	}
	fs, err := call[rpc.Empty, rpc.FirewallStatus](h, rpc.MFirewallStatus, m, &rpc.Empty{})
	if err != nil || len(fs.Bans) != 1 || !strings.Contains(fs.Bans[0].Reason, "chỉ khóa đăng nhập") {
		t.Fatalf("the soft ban should be visible in the panel: %+v %v", fs, err)
	}

	// Signing out does not turn the address into a stranger: it stays known
	// from its recent successful sign-in, so a repeat is soft as well.
	if _, err := call[rpc.Empty, rpc.Empty](h, rpc.MAuthLogout, m, &rpc.Empty{}); err != nil {
		t.Fatal(err)
	}
	h.now = h.now.Add(banSteps[0] + failWindow + time.Second)
	for i := 0; i < maxLoginFails; i++ {
		call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, same, &rpc.LoginReq{Username: "admin", Password: "guess"})
	}
	var count int
	if err := h.db.QueryRow("SELECT soft, count FROM bans WHERE ip = ?", adminIP).Scan(&soft, &count); err != nil || soft != 1 || count != 2 {
		t.Fatalf("second offence from the administrator's address: soft=%d count=%d err=%v", soft, count, err)
	}

	// An address the administrator has never used is still banned outright.
	stranger := rpc.Meta{ClientIP: "203.0.113.44"}
	for i := 0; i < maxLoginFails; i++ {
		call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, stranger, &rpc.LoginReq{Username: "admin", Password: "guess"})
	}
	if err := h.db.QueryRow("SELECT soft FROM bans WHERE ip = '203.0.113.44'").Scan(&soft); err != nil || soft != 0 {
		t.Fatalf("stranger ban: soft=%d err=%v", soft, err)
	}
}
