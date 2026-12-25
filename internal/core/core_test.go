package core

import (
	"bytes"
	"context"
	"debug/elf"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"runtime"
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
	// The 2FA re-check is off on a fresh panel; most tests exercise it, so
	// they run with it on (TestStepUp covers the default).
	if err := db.SetSetting(ctx, store.KeyStepUp, "1"); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c, err := New(ctx, paths, db, log, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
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
		rpc.MAuthElevate, rpc.MAuthStepUp, rpc.MAuthPassword, rpc.MAuthRecoveryRegen, rpc.MAuthSessions, rpc.MAuthSessionRevoke,
		rpc.MSystemOverview, rpc.MSystemHistory, rpc.MSystemTuning,
		rpc.MAuditList, rpc.MAuditVerify, rpc.MLoginsList,
		rpc.MFirewallStatus, rpc.MFirewallUnban,
		rpc.MHealth, rpc.MHealthIncidents, rpc.MHealthHistory, rpc.MBoard, rpc.MHealthFix,
		rpc.MWatchItem, rpc.MWatchUsage, rpc.MIncident, rpc.MIncidentLog, rpc.MAlertPlan, rpc.MAlertPlanTo, rpc.MReport, rpc.MReportSend,
		rpc.MAI, rpc.MAISet, rpc.MAIModels, rpc.MAIChats, rpc.MAIChat, rpc.MAIAsk, rpc.MAIStop, rpc.MAIForget,
		rpc.MUpdateStatus, rpc.MUpdateApply, rpc.MUpdateSettings,
		rpc.MLogsSystem, rpc.MLogsUnits, rpc.MLogsRequests, rpc.MRootInfo, rpc.MRootPassword,
		rpc.MFirewallRules, rpc.MFirewallApply, rpc.MFirewallConfirm, rpc.MFirewallRollback, rpc.MFirewallBan,
		rpc.MFirewallBanMany, rpc.MFirewallUnbanMany, rpc.MAttackers, rpc.MAttackerDetail,
		rpc.MGuardSettings, rpc.MGuardSettingsSet,
		rpc.MRedisUsers, rpc.MRedisUserSet, rpc.MRedisUserDelete,
		rpc.MSysUpdates, rpc.MSysUpdatesCheck, rpc.MSysUpgrade, rpc.MSysUpgradeLog, rpc.MSysReboot, rpc.MSysRebootCancel, rpc.MSwap, rpc.MSwapCreate,
		rpc.MSitesList, rpc.MSitesGet, rpc.MSitesCreate, rpc.MSitesUpdate, rpc.MSitesDelete, rpc.MSitesSSL, rpc.MSitesLogs, rpc.MSitesCheck, rpc.MSitesCloudflare, rpc.MSitesAPIRule, rpc.MTrafficAPIs, rpc.MSitesPause, rpc.MSitesDetach, rpc.MProjectsCopies, rpc.MMariaDBSlow, rpc.MMariaDBIndex, rpc.MTrafficSuspects, rpc.MTrafficBanAll, rpc.MTrafficNever, rpc.MTrafficGuard, rpc.MTrafficAttack, rpc.MCloudflareGet, rpc.MCloudflareBlocked, rpc.MCloudflareConnect, rpc.MCloudflareRemove, rpc.MRedisKeys, rpc.MRedisValue, rpc.MRedisKeysDelete, rpc.MRedisTTL, rpc.MRedisOverview, rpc.MRedisFlush, rpc.MSitesRedis,
		rpc.MHealthIgnore, rpc.MAlerts, rpc.MAlertsSet, rpc.MAlertsTest, rpc.MAlertsChats,
		rpc.MServiceLogs, rpc.MServiceConfig, rpc.MServiceConfigSet, rpc.MServiceUninstall,
		rpc.MPMA, rpc.MPMAInstall, rpc.MPMASettings, rpc.MPMAUninstall,
		rpc.MTermOpen, rpc.MTermList, rpc.MTermClose,
		rpc.MSitesCustomList, rpc.MSitesCustomAdd, rpc.MSitesCustomRemove, rpc.MSitesCustomSSL,
		rpc.MAPITokensList, rpc.MAPITokensCreate, rpc.MAPITokensRevoke,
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

// loginFrom runs the password step from ip and returns the pending session.
func (h *harness) loginFrom(ip string) rpc.Meta {
	h.t.Helper()
	m := rpc.Meta{ClientIP: ip}
	lr, err := call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, m, &rpc.LoginReq{Username: "admin", Password: h.pass})
	if err != nil {
		h.t.Fatalf("login from %s: %v", ip, err)
	}
	m.Ticket = lr.Ticket
	return m
}

func TestSecondFactorLocksTheAccountNotJustTheAddress(t *testing.T) {
	h := newHarness(t)
	_, secret, _ := h.signIn()

	// Someone who knows the password guesses codes from many addresses,
	// staying under every per-address and per-session limit.
	var lastErr error
	for i := 0; i < mfaMaxFails; i++ {
		m := h.loginFrom(fmt.Sprintf("203.0.113.%d", 10+i))
		_, lastErr = call[rpc.CodeReq, rpc.StageResp](h, rpc.MAuthTOTP, m, &rpc.CodeReq{Code: "000000"})
		if i < mfaMaxFails-1 {
			wantCode(t, lastErr, 400, "invalid_code")
		}
	}
	wantCode(t, lastErr, 429, "account_locked")

	// While locked, even the right code is refused, from any address.
	m := h.loginFrom(adminIP)
	_, err := call[rpc.CodeReq, rpc.StageResp](h, rpc.MAuthTOTP, m, &rpc.CodeReq{Code: h.code(secret)})
	wantCode(t, err, 429, "account_locked")

	// The lock ends on its own, and a success clears the counters.
	h.now = h.now.Add(mfaLockFor(1) + time.Second)
	m = h.loginFrom(adminIP)
	if _, err := call[rpc.CodeReq, rpc.StageResp](h, rpc.MAuthTOTP, m, &rpc.CodeReq{Code: h.code(secret)}); err != nil {
		t.Fatalf("right code after the lock expired: %v", err)
	}
	var fails, locks int
	h.db.QueryRow("SELECT mfa_fails, mfa_locks FROM users").Scan(&fails, &locks)
	if fails != 0 || locks != 0 {
		t.Fatalf("counters after success: fails=%d locks=%d", fails, locks)
	}
	if mfaLockFor(1) != 15*time.Minute || mfaLockFor(2) != 30*time.Minute || mfaLockFor(50) != mfaLockMax {
		t.Fatalf("lock durations: %v %v %v", mfaLockFor(1), mfaLockFor(2), mfaLockFor(50))
	}
}

func TestIPv6IsLimitedPerBlockNotPerAddress(t *testing.T) {
	h := newHarness(t)
	// Five wrong passwords, each from a different address of one /64.
	var err error
	for i := 0; i < maxLoginFails; i++ {
		m := rpc.Meta{ClientIP: fmt.Sprintf("2001:db8:1:2::%x", 0x10+i)}
		_, err = call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, m, &rpc.LoginReq{Username: "admin", Password: "guess"})
	}
	wantCode(t, err, 429, "banned")
	// A sixth address in that block is locked out too...
	_, err = call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, rpc.Meta{ClientIP: "2001:db8:1:2:ffff::1"}, &rpc.LoginReq{Username: "admin", Password: h.pass})
	wantCode(t, err, 429, "banned")
	// ...a neighbouring block is not.
	if _, err := call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, rpc.Meta{ClientIP: "2001:db8:1:3::1"}, &rpc.LoginReq{Username: "admin", Password: h.pass}); err != nil {
		t.Fatalf("another /64 was affected: %v", err)
	}
	var key, addr string
	if err := h.db.QueryRow("SELECT ip, addr FROM bans").Scan(&key, &addr); err != nil || key != "2001:db8:1:2::/64" || addr != "2001:db8:1:2::14" {
		t.Fatalf("ban row: key=%q addr=%q err=%v", key, addr, err)
	}

	// A session follows its block (addresses rotate within a /64) but not beyond it.
	m, _, _ := h.signIn()
	h.db.Exec("UPDATE sessions SET ip = '2001:db8:9:9::10'")
	m.ClientIP = "2001:db8:9:9:abcd::77"
	if _, err := call[rpc.Empty, rpc.MeResp](h, rpc.MAuthMe, m, &rpc.Empty{}); err != nil {
		t.Fatalf("same /64 should keep the session: %v", err)
	}
	m.ClientIP = "2001:db8:9:8::10"
	_, err = call[rpc.Empty, rpc.MeResp](h, rpc.MAuthMe, m, &rpc.Empty{})
	wantCode(t, err, 401, "unauthorized")

	// The rescue CLI (and the panel) lift the ban by the key that is displayed.
	if err := Unban(context.Background(), h.db, h.core.fw, "2001:db8:1:2::/64"); err != nil {
		t.Fatal(err)
	}
	if h.core.isBanned(context.Background(), "2001:db8:1:2::99") {
		t.Fatal("ban on the /64 was not lifted")
	}
	if err := Unban(context.Background(), h.db, h.core.fw, "10.0.0.0/8"); err == nil {
		t.Fatal("a wide prefix was accepted as a ban key")
	}
}

func TestBansAreEventsRateCappedAndNeverInTheAuditChain(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	// A compromised web tier fabricates probe reports for many addresses at once.
	for i := 0; i < 60; i++ {
		ip := fmt.Sprintf("198.18.%d.%d", i/200, 1+i%200)
		if _, err := call[rpc.GuardReport, rpc.Empty](h, rpc.MGuardReport, rpc.Meta{}, &rpc.GuardReport{IP: ip, Kind: "entrance_probe", Count: 10000}); err != nil {
			t.Fatal(err)
		}
	}
	var bans, events, audited int
	h.db.QueryRow("SELECT COUNT(*) FROM bans").Scan(&bans)
	h.db.QueryRow("SELECT COUNT(*) FROM security_events WHERE kind = 'ban'").Scan(&events)
	h.db.QueryRow("SELECT COUNT(*) FROM audit").Scan(&audited)
	if bans != 30 || events != 30 {
		t.Fatalf("burst should be capped at 30 bans: bans=%d events=%d", bans, events)
	}
	if audited != 0 {
		t.Fatalf("automatic bans wrote %d audit rows; the audit chain must only grow with administrator actions", audited)
	}
	// The cap refills with time.
	h.now = h.now.Add(10 * time.Second)
	call[rpc.GuardReport, rpc.Empty](h, rpc.MGuardReport, rpc.Meta{}, &rpc.GuardReport{IP: "198.19.0.1", Kind: "entrance_probe", Count: 100})
	if !h.core.isBanned(ctx, "198.19.0.1") {
		t.Fatal("ban cap did not refill")
	}
	// Loopback, in any spelling, is never banned.
	for _, ip := range []string{"127.0.0.1", "127.9.9.9", "::1"} {
		call[rpc.GuardReport, rpc.Empty](h, rpc.MGuardReport, rpc.Meta{}, &rpc.GuardReport{IP: ip, Kind: "entrance_probe", Count: 100})
		if h.core.isBanned(ctx, ip) {
			t.Fatalf("%s was banned", ip)
		}
	}
}

func TestPasswordHashFollowsTheCurrentCost(t *testing.T) {
	h := newHarness(t)
	// Pretend the hash was made when the VPS was a different size.
	old := auth.Params{MemoryKiB: 9 * 1024, Time: 1, Threads: 1}
	oh, err := auth.Hash(h.pass, old)
	if err != nil {
		t.Fatal(err)
	}
	h.db.Exec("UPDATE users SET pass_hash = ?", oh)
	h.core.refreshDecoy(context.Background())
	if h.core.decoyParams() != old {
		t.Fatalf("decoy should cost the same as the stored hash: %+v", h.core.decoyParams())
	}
	h.loginFrom(adminIP)
	var stored string
	h.db.QueryRow("SELECT pass_hash FROM users").Scan(&stored)
	p, err := auth.ParamsOf(stored)
	if err != nil || p != h.core.argonParams() {
		t.Fatalf("hash was not brought up to the current cost: %+v (%v), want %+v", p, err, h.core.argonParams())
	}
	if h.core.decoyParams() != h.core.argonParams() {
		t.Fatal("decoy cost did not follow the rehash")
	}
	if ok, _ := auth.Verify(h.pass, stored); !ok {
		t.Fatal("rehashed password no longer verifies")
	}
}

func TestLiftedBanStartsCountingAfreshButRemembersTheOffence(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	guesser := rpc.Meta{ClientIP: "203.0.113.150"}
	fail := func() error {
		_, err := call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, guesser, &rpc.LoginReq{Username: "admin", Password: "guess"})
		return err
	}
	for i := 0; i < maxLoginFails; i++ {
		fail()
	}
	if !h.core.isBanned(ctx, guesser.ClientIP) {
		t.Fatal("not banned after repeated failures")
	}
	// The administrator lifts the ban.
	if found, err := removeBan(ctx, h.db, h.core.fw, guesser.ClientIP, h.now.Unix()); !found || err != nil {
		t.Fatalf("removeBan: %v %v", found, err)
	}
	// One more mistake, even within the same second, must not ban again on
	// the strength of the old ones...
	wantCode(t, fail(), 401, "invalid_credentials")
	if h.core.isBanned(ctx, guesser.ClientIP) {
		t.Fatal("re-banned immediately by failures that were already forgiven")
	}
	// ...but a real repeat is, and for longer than the first time.
	for i := 0; i < maxLoginFails; i++ {
		fail()
	}
	var count int
	var until int64
	h.db.QueryRow("SELECT count, until FROM bans WHERE ip = ?", guesser.ClientIP).Scan(&count, &until)
	if count != 2 || until != h.now.Add(banSteps[1]).Unix() {
		t.Fatalf("repeat offence: count=%d until=%d (want count 2, until %d)", count, until, h.now.Add(banSteps[1]).Unix())
	}
	// Lifting a ban that does not exist reports that, without error.
	if found, err := removeBan(ctx, h.db, h.core.fw, "198.51.100.200", h.now.Unix()); found || err != nil {
		t.Fatalf("removeBan on an unknown key: %v %v", found, err)
	}
}

// testELF is the smallest 64-bit ELF header debug/elf accepts, for the
// machine these tests run on.
func testELF(tail string) []byte {
	machine := elf.EM_X86_64
	if runtime.GOARCH == "arm64" {
		machine = elf.EM_AARCH64
	}
	hdr := elf.Header64{Type: uint16(elf.ET_EXEC), Machine: uint16(machine), Version: 1, Ehsize: 64, Phentsize: 56, Shentsize: 64}
	copy(hdr.Ident[:], []byte{0x7f, 'E', 'L', 'F', byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), 1})
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, hdr)
	b.WriteString(tail)
	return b.Bytes()
}

func (h *harness) upload(m rpc.Meta, dir, name string, data []byte, overwrite bool) (*rpc.FileUploadResp, error) {
	params := url.Values{"dir": {dir}, "name": {name}}
	if overwrite {
		params.Set("overwrite", "1")
	}
	raw, err := h.client.InvokeStream(context.Background(), rpc.MFilesUpload, m, params, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	out := new(rpc.FileUploadResp)
	return out, json.Unmarshal(raw, out)
}

func (h *harness) download(m rpc.Meta, p string) ([]byte, string, error) {
	body, name, _, err := h.client.InvokeDownload(context.Background(), rpc.MFilesDownload, m, url.Values{"path": {p}})
	if err != nil {
		return nil, "", err
	}
	defer body.Close()
	b, err := io.ReadAll(body)
	return b, name, err
}

func TestFileManagerOverRPC(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()

	// Nothing without a session, not even reading.
	_, err := call[rpc.FilePathReq, rpc.FileListResp](h, rpc.MFilesList, rpc.Meta{ClientIP: adminIP}, &rpc.FilePathReq{})
	wantCode(t, err, 401, "unauthorized")
	_, err = h.upload(rpc.Meta{ClientIP: adminIP}, "/www/wwwroot", "x", []byte("x"), false)
	wantCode(t, err, 401, "unauthorized")
	_, _, err = h.download(rpc.Meta{ClientIP: adminIP}, "/www/wwwroot/x")
	wantCode(t, err, 401, "unauthorized")

	if _, err := call[rpc.FilePathReq, rpc.FileEntryResp](h, rpc.MFilesMkdir, m, &rpc.FilePathReq{Path: "/www/wwwroot/site"}); err != nil {
		t.Fatal(err)
	}
	up, err := h.upload(m, "/www/wwwroot/site", "index.html", []byte("<h1>hi</h1>"), false)
	if err != nil || up.Entry.Path != "/www/wwwroot/site/index.html" || up.Entry.Size != 11 {
		t.Fatalf("upload: %+v %v", up, err)
	}
	_, err = h.upload(m, "/www/wwwroot/site", "index.html", []byte("again"), false)
	wantCode(t, err, 409, "exists")
	if _, err := h.upload(m, "/www/wwwroot/site", "index.html", []byte("<h1>v2</h1>"), true); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	// A Linux program is made executable on upload.
	bin, err := h.upload(m, "/www/wwwroot/site", "server", testELF("x"), false)
	if err != nil || (!bin.Entry.Executable && runtime.GOOS == "linux") {
		t.Fatalf("binary upload: %+v %v", bin, err)
	}

	list, err := call[rpc.FilePathReq, rpc.FileListResp](h, rpc.MFilesList, m, &rpc.FilePathReq{Path: "/www/wwwroot/site"})
	if err != nil || len(list.Entries) != 2 || list.Parent != "/www/wwwroot" {
		t.Fatalf("list: %+v %v", list, err)
	}
	rd, err := call[rpc.FilePathReq, rpc.FileReadResp](h, rpc.MFilesRead, m, &rpc.FilePathReq{Path: "/www/wwwroot/site/index.html"})
	if err != nil || rd.Content != "<h1>v2</h1>" {
		t.Fatalf("read: %+v %v", rd, err)
	}
	_, err = call[rpc.FilePathReq, rpc.FileReadResp](h, rpc.MFilesRead, m, &rpc.FilePathReq{Path: "/www/wwwroot/site/server"})
	wantCode(t, err, 415, "binary")
	if _, err := call[rpc.FileWriteReq, rpc.FileEntryResp](h, rpc.MFilesWrite, m, &rpc.FileWriteReq{Path: rd.Path, Content: "edited", ExpectMTimeMs: rd.MTimeMs}); err != nil {
		t.Fatalf("save: %v", err)
	}
	_, err = call[rpc.FileWriteReq, rpc.FileEntryResp](h, rpc.MFilesWrite, m, &rpc.FileWriteReq{Path: rd.Path, Content: "stale", ExpectMTimeMs: rd.MTimeMs - 5000})
	wantCode(t, err, 409, "conflict")
	data, name, err := h.download(m, "/www/wwwroot/site/index.html")
	if err != nil || string(data) != "edited" || name != "index.html" {
		t.Fatalf("download: %q %q %v", data, name, err)
	}
	zipped, name, err := h.download(m, "/www/wwwroot/site")
	if err != nil || name != "site.zip" || !bytes.HasPrefix(zipped, []byte("PK")) {
		t.Fatalf("folder download: %d bytes, %q, %v", len(zipped), name, err)
	}

	// Paths outside the area are refused, however they are written.
	for _, p := range []string{"/etc/passwd", "/www/wwwroot/../../etc/passwd", "/www/.recycle", "/www", "relative/path", "/www/wwwroot2/x"} {
		_, err := call[rpc.FilePathReq, rpc.FileReadResp](h, rpc.MFilesRead, m, &rpc.FilePathReq{Path: p})
		wantCode(t, err, 400, "invalid")
		_, _, err = h.download(m, p)
		wantCode(t, err, 400, "invalid")
	}

	// Delete goes to the bin, and comes back.
	if _, err := call[rpc.FileDeleteReq, rpc.Empty](h, rpc.MFilesDelete, m, &rpc.FileDeleteReq{Paths: []string{"/www/wwwroot/site/index.html"}}); err != nil {
		t.Fatal(err)
	}
	bin2, err := call[rpc.Empty, rpc.TrashResp](h, rpc.MFilesTrash, m, &rpc.Empty{})
	if err != nil || len(bin2.Items) != 1 || bin2.Items[0].OrigDir != "/www/wwwroot/site" {
		t.Fatalf("trash: %+v %v", bin2, err)
	}
	if _, err := call[rpc.TrashIDReq, rpc.Empty](h, rpc.MFilesRestore, m, &rpc.TrashIDReq{ID: bin2.Items[0].ID}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if rd, err := call[rpc.FilePathReq, rpc.FileReadResp](h, rpc.MFilesRead, m, &rpc.FilePathReq{Path: "/www/wwwroot/site/index.html"}); err != nil || rd.Content != "edited" {
		t.Fatalf("after restore: %+v %v", rd, err)
	}
	_, err = call[rpc.FileChmodReq, rpc.Empty](h, rpc.MFilesChmod, m, &rpc.FileChmodReq{Paths: []string{"/www/wwwroot/site/server"}, Mode: "4755"})
	wantCode(t, err, 400, "invalid")
	_, err = call[rpc.FileChownReq, rpc.Empty](h, rpc.MFilesChown, m, &rpc.FileChownReq{Paths: []string{"/www/wwwroot/site"}, Owner: "nobody"})
	wantCode(t, err, 400, "invalid")

	// Every change is in the audit log.
	al, _ := call[rpc.ListReq, rpc.AuditListResp](h, rpc.MAuditList, m, &rpc.ListReq{Limit: 100, Query: "file."})
	seen := map[string]bool{}
	for _, it := range al.Items {
		seen[it.Action] = true
	}
	for _, want := range []string{"file.mkdir", "file.upload", "file.save", "file.delete", "file.restore", "file.chmod"} {
		if !seen[want] {
			t.Errorf("audit log is missing %s", want)
		}
	}
}

func TestProjectsLifecycle(t *testing.T) {
	h := newHarness(t)
	m, secret, _ := h.signIn()
	spec := &rpc.ProjectSettings{Name: "shop-api", Exec: "/www/wwwroot/shop/server", Port: 8081, Env: []rpc.EnvVar{{Key: "DB_PASSWORD", Value: "s3cret"}}}

	// Deciding what runs, and as whom, needs the 2FA re-check...
	_, err := call[rpc.ProjectSettings, rpc.Project](h, rpc.MProjectsCreate, m, spec)
	wantCode(t, err, 403, "elevation_required")
	// ...and an unknown caller gets nothing at all.
	_, err = call[rpc.Empty, rpc.ProjectListResp](h, rpc.MProjectsList, rpc.Meta{ClientIP: adminIP}, &rpc.Empty{})
	wantCode(t, err, 401, "unauthorized")

	if _, err := call[rpc.CodeReq, rpc.ElevateResp](h, rpc.MAuthElevate, m, &rpc.CodeReq{Code: h.code(secret)}); err != nil {
		t.Fatal(err)
	}
	// The program does not exist yet: the project is made, waiting for it.
	p, err := call[rpc.ProjectSettings, rpc.Project](h, rpc.MProjectsCreate, m, spec)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if p.User != "app-shop-api" || p.Dir != "/www/wwwroot/shop" || p.Status.State != "no_binary" || !strings.Contains(p.Status.ExecProblem, "Không thấy") {
		t.Fatalf("created project: %+v", p)
	}
	// Its folder was made.
	if l, err := call[rpc.FilePathReq, rpc.FileListResp](h, rpc.MFilesList, m, &rpc.FilePathReq{Path: "/www/wwwroot/shop"}); err != nil || len(l.Entries) != 0 {
		t.Fatalf("project folder: %+v %v", l, err)
	}
	// Something that is not a program is named as the problem.
	h.upload(m, "/www/wwwroot/shop", "server", []byte("#!/bin/sh\necho hi\n"), false)
	got, _ := call[rpc.ProjectNameReq, rpc.Project](h, rpc.MProjectsGet, m, &rpc.ProjectNameReq{Name: "shop-api"})
	if got.Status.State != "no_binary" || !strings.Contains(got.Status.ExecProblem, "không phải chương trình Linux") {
		t.Fatalf("script as program: %+v", got.Status)
	}
	_, err = call[rpc.ProjectActionReq, rpc.ProjectStatus](h, rpc.MProjectsAction, m, &rpc.ProjectActionReq{Name: "shop-api", Action: "start"})
	wantCode(t, err, 400, "project_error")
	// The real program: now it can run.
	if _, err := h.upload(m, "/www/wwwroot/shop", "server", testELF("v1"), true); err != nil {
		t.Fatal(err)
	}
	got, _ = call[rpc.ProjectNameReq, rpc.Project](h, rpc.MProjectsGet, m, &rpc.ProjectNameReq{Name: "shop-api"})
	if got.Status.State == "no_binary" || got.Status.ExecProblem != "" || len(got.Env) != 1 {
		t.Fatalf("with the program in place: %+v", got)
	}
	if _, err := call[rpc.ProjectActionReq, rpc.ProjectStatus](h, rpc.MProjectsAction, m, &rpc.ProjectActionReq{Name: "shop-api", Action: "restart"}); err != nil {
		t.Fatalf("restart: %v", err)
	}

	// Rules.
	_, err = call[rpc.ProjectSettings, rpc.Project](h, rpc.MProjectsCreate, m, spec)
	wantCode(t, err, 409, "exists")
	for name, bad := range map[string]*rpc.ProjectSettings{
		"same port":           {Name: "blog", Exec: "/www/wwwroot/blog/app", Port: 8081},
		"panel port":          {Name: "blog", Exec: "/www/wwwroot/blog/app", Port: 23456},
		"same folder":         {Name: "blog", Exec: "/www/wwwroot/shop/other", Port: 8090},
		"folder inside":       {Name: "blog", Exec: "/www/wwwroot/shop/sub/app", Port: 8090},
		"folder around":       {Name: "blog", Exec: "/www/wwwroot/x", Dir: "/www/wwwroot", Port: 8090},
		"outside the root":    {Name: "blog", Exec: "/usr/bin/env", Port: 8090},
		"escape with ..":      {Name: "blog", Exec: "/www/wwwroot/../../bin/sh", Port: 8090},
		"space in the path":   {Name: "blog", Exec: "/www/wwwroot/my blog/app", Port: 8090},
		"no program":          {Name: "blog", Port: 8090},
		"reserved env var":    {Name: "blog", Exec: "/www/wwwroot/blog/app", Port: 8090, Env: []rpc.EnvVar{{Key: "PORT", Value: "1"}}},
		"name with traversal": {Name: "../etc", Exec: "/www/wwwroot/blog/app", Port: 8090},
	} {
		_, err := call[rpc.ProjectSettings, rpc.Project](h, rpc.MProjectsCreate, m, bad)
		var e *rpc.Error
		if !errors.As(err, &e) || e.Status != 400 {
			t.Errorf("%s: accepted or wrong error: %v", name, err)
		}
	}

	// The list never carries environment values.
	list, err := call[rpc.Empty, rpc.ProjectListResp](h, rpc.MProjectsList, m, &rpc.Empty{})
	if err != nil || len(list.Projects) != 1 || len(list.Projects[0].Env) != 0 || list.Defaults.NextPort != 8082 || list.Defaults.Root != "/www/wwwroot" {
		t.Fatalf("list: %+v %v", list, err)
	}
	// Settings change; the name in the request selects the project.
	upd, err := call[rpc.ProjectSettings, rpc.Project](h, rpc.MProjectsUpdate, m, &rpc.ProjectSettings{Name: "shop-api", Exec: "/www/wwwroot/shop/server", Port: 8085, Sandbox: "standard", MemoryMaxMB: 128})
	if err != nil || upd.Port != 8085 || upd.Sandbox != "standard" {
		t.Fatalf("update: %+v %v", upd, err)
	}
	if _, err := call[rpc.ProjectNameReq, rpc.Project](h, rpc.MProjectsFixPerms, m, &rpc.ProjectNameReq{Name: "shop-api"}); err != nil {
		t.Fatalf("fix permissions: %v", err)
	}
	logs, err := call[rpc.ProjectLogsReq, rpc.ProjectLogsResp](h, rpc.MProjectsLogs, m, &rpc.ProjectLogsReq{Name: "shop-api"})
	if err != nil || logs.Entries == nil {
		t.Fatalf("logs: %+v %v", logs, err)
	}

	// Deleting the project keeps its files.
	if _, err := call[rpc.ProjectNameReq, rpc.Empty](h, rpc.MProjectsDelete, m, &rpc.ProjectNameReq{Name: "shop-api"}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	_, err = call[rpc.ProjectNameReq, rpc.Project](h, rpc.MProjectsGet, m, &rpc.ProjectNameReq{Name: "shop-api"})
	wantCode(t, err, 404, "not_found")
	if l, err := call[rpc.FilePathReq, rpc.FileListResp](h, rpc.MFilesList, m, &rpc.FilePathReq{Path: "/www/wwwroot/shop"}); err != nil || len(l.Entries) != 1 {
		t.Fatalf("files after deleting the project: %+v %v", l, err)
	}

	// Every change is in the audit trail, and secrets are not.
	al, _ := call[rpc.ListReq, rpc.AuditListResp](h, rpc.MAuditList, m, &rpc.ListReq{Limit: 100})
	seen := map[string]bool{}
	for _, it := range al.Items {
		seen[it.Action] = true
		if strings.Contains(it.Detail, "s3cret") {
			t.Fatalf("environment secret leaked into the audit log: %q", it.Detail)
		}
	}
	for _, want := range []string{"project.create", "project.update", "project.fix_permissions", "project.restart", "project.delete"} {
		if !seen[want] {
			t.Errorf("audit log is missing %s (have %v)", want, seen)
		}
	}
}

func TestDatabaseServicesAreGuarded(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()
	// Nothing without a session.
	_, err := call[rpc.Empty, rpc.ServicesResp](h, rpc.MServicesList, rpc.Meta{ClientIP: adminIP}, &rpc.Empty{})
	wantCode(t, err, 401, "unauthorized")
	// Installing, deleting and loading need the 2FA re-check.
	_, err = call[rpc.ServiceReq, rpc.JobStartResp](h, rpc.MServiceInstall, m, &rpc.ServiceReq{Name: "mariadb"})
	wantCode(t, err, 403, "elevation_required")
	_, err = call[rpc.MariaDBDropReq, rpc.Empty](h, rpc.MMariaDBDrop, m, &rpc.MariaDBDropReq{Database: "shop"})
	wantCode(t, err, 403, "elevation_required")
	_, err = call[rpc.RedisSettingsReq, rpc.RedisStatus](h, rpc.MRedisSettings, m, &rpc.RedisSettingsReq{})
	wantCode(t, err, 403, "elevation_required")

	// Nothing is installed on a development machine.
	sv, err := call[rpc.Empty, rpc.ServicesResp](h, rpc.MServicesList, m, &rpc.Empty{})
	if err != nil || len(sv.Services) != 4 || sv.Services[0].Installed || sv.Services[1].State != "absent" || sv.Services[2].Name != "nginx" || sv.Services[3].Name != "php" || sv.Services[3].Installed {
		t.Fatalf("services: %+v %v", sv, err)
	}
	st, err := call[rpc.Empty, rpc.MariaDBStatus](h, rpc.MMariaDB, m, &rpc.Empty{})
	if err != nil || st.Installed || st.Tuning.BufferPoolMB == 0 {
		t.Fatalf("mariadb status: %+v %v", st, err)
	}
	_, err = call[rpc.MariaDBCreateReq, rpc.MariaDBCreateResp](h, rpc.MMariaDBCreate, m, &rpc.MariaDBCreateReq{Database: "shop", User: "shop"})
	if err == nil {
		t.Fatal("create succeeded without MariaDB")
	}
	// Bad input is refused before anything else.
	_, err = call[rpc.MariaDBCreateReq, rpc.MariaDBCreateResp](h, rpc.MMariaDBCreate, m, &rpc.MariaDBCreateReq{Database: "x`; DROP DATABASE mysql; --"})
	wantCode(t, err, 400, "invalid")
	_, err = call[rpc.MariaDBCreateReq, rpc.MariaDBCreateResp](h, rpc.MMariaDBCreate, m, &rpc.MariaDBCreateReq{Database: "shop", User: "root"})
	wantCode(t, err, 400, "invalid")
	rd, err := call[rpc.Empty, rpc.RedisStatus](h, rpc.MRedis, m, &rpc.Empty{})
	if err != nil || rd.Installed || rd.MaxMemoryMB < 64 {
		t.Fatalf("redis status: %+v %v", rd, err)
	}
	if bk, err := call[rpc.Empty, rpc.MariaDBBackupsResp](h, rpc.MMariaDBBackups, m, &rpc.Empty{}); err != nil || len(bk.Backups) != 0 || bk.KeepDays != 7 {
		t.Fatalf("backups: %+v %v", bk, err)
	}
	_, err = call[rpc.MariaDBBackupIDReq, rpc.Empty](h, rpc.MMariaDBBDelete, m, &rpc.MariaDBBackupIDReq{ID: "../../etc/passwd"})
	wantCode(t, err, 400, "invalid")
	_, err = call[rpc.JobReq, rpc.JobResp](h, rpc.MJobGet, m, &rpc.JobReq{ID: "nope"})
	wantCode(t, err, 404, "not_found")
}
