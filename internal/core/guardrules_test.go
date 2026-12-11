package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

// The default fast panel rule, which the older tests were written against,
// and the bans it gives on the 1st to 4th offence.
var (
	maxLoginFails = defaultGuard().Panel[0].Fails
	failWindow    = time.Duration(defaultGuard().Panel[0].Window) * time.Minute
	banSteps      = []time.Duration{15 * time.Minute, time.Hour, 6 * time.Hour, 24 * time.Hour}
)

func TestBanForKeepsTheOldLadderAndItsCap(t *testing.T) {
	for i, want := range banSteps {
		if got := banFor(15*time.Minute, i+1); got != want {
			t.Fatalf("offence %d: %s, want %s", i+1, got, want)
		}
	}
	if got := banFor(15*time.Minute, 9); got != 24*time.Hour {
		t.Fatalf("later offences: %s", got)
	}
	if got := banFor(24*time.Hour, 4); got != maxBanTime {
		t.Fatalf("capped: %s", got)
	}
	if got := banFor(time.Hour, 0); got != time.Hour {
		t.Fatalf("count 0: %s", got)
	}
}

func TestViDuration(t *testing.T) {
	for m, want := range map[int]string{1: "1 phút", 90: "1 giờ 30 phút", 1440: "1 ngày", 1500: "1 ngày 1 giờ", 10080: "7 ngày"} {
		if got := viMinutes(m); got != want {
			t.Fatalf("%d: %q, want %q", m, got, want)
		}
	}
}

func TestGuardSettingsNeed2FAAndAreChecked(t *testing.T) {
	h := newHarness(t)
	m, secret, _ := h.signIn()
	got, err := call[rpc.Empty, rpc.GuardSettingsResp](h, rpc.MGuardSettings, m, &rpc.Empty{})
	if err != nil || len(got.Settings.SSH) != 2 || got.Settings.SSH[0] != (rpc.GuardRule{Fails: 10, Window: 10, Ban: 15}) ||
		got.Settings.SSH[1].Window != 1440 || len(got.Defaults.Probe) != 2 {
		t.Fatalf("defaults: %+v %v", got, err)
	}
	want := rpc.GuardSettings{
		SSH:   []rpc.GuardRule{{Fails: 10, Window: 10, Ban: 15}, {Fails: 4, Window: 12 * 60, Ban: 6 * 60}, {Fails: 20, Window: 7 * 1440, Ban: 30 * 1440}},
		Panel: []rpc.GuardRule{{Fails: 5, Window: 15, Ban: 30}},
		Probe: []rpc.GuardRule{{Fails: 30, Window: 10, Ban: 15}},
	}
	_, err = call[rpc.GuardSettings, rpc.GuardSettingsResp](h, rpc.MGuardSettingsSet, m, &want)
	wantCode(t, err, 403, "elevation_required")
	if _, err := call[rpc.CodeReq, rpc.ElevateResp](h, rpc.MAuthElevate, m, &rpc.CodeReq{Code: h.code(secret)}); err != nil {
		t.Fatal(err)
	}

	bad := []rpc.GuardSettings{
		{SSH: nil, Panel: want.Panel, Probe: want.Probe},
		{SSH: []rpc.GuardRule{gr(2, 10, 15)}, Panel: want.Panel, Probe: want.Probe},
		{SSH: want.SSH, Panel: []rpc.GuardRule{gr(5, 0, 15)}, Probe: want.Probe},
		{SSH: want.SSH, Panel: []rpc.GuardRule{gr(5, 7*1440+1, 15)}, Probe: want.Probe},
		{SSH: want.SSH, Panel: want.Panel, Probe: []rpc.GuardRule{gr(30, 10, 30*1440+1)}},
		{SSH: want.SSH, Panel: want.Panel, Probe: []rpc.GuardRule{gr(30, 10, 15), gr(30, 10, 60)}},
		{SSH: append(append([]rpc.GuardRule{}, want.SSH...), rpc.GuardRule{Fails: 50, Window: 60, Ban: 60}), Panel: want.Panel, Probe: want.Probe},
	}
	for _, b := range bad {
		_, err := call[rpc.GuardSettings, rpc.GuardSettingsResp](h, rpc.MGuardSettingsSet, m, &b)
		wantCode(t, err, 400, "invalid")
	}
	got, err = call[rpc.GuardSettings, rpc.GuardSettingsResp](h, rpc.MGuardSettingsSet, m, &want)
	if err != nil || len(got.Settings.SSH) != 3 || got.Settings.SSH[1] != want.SSH[1] || got.Settings.Panel[0].Ban != 30 {
		t.Fatalf("saved: %+v %v", got, err)
	}
	var detail string
	if err := h.db.QueryRow("SELECT detail FROM audit WHERE action = 'security.guard_settings'").Scan(&detail); err != nil ||
		!strings.Contains(detail, "4 lần/12 giờ → chặn 6 giờ") {
		t.Fatalf("audit: %q %v", detail, err)
	}

	// A stored list that is no longer valid falls back to the default.
	h.db.Exec("UPDATE settings SET value = ? WHERE key = ?", `{"ssh":[{"fails":0,"window":1,"ban":1}],"panel":[{"fails":7,"window":15,"ban":15}]}`, keyGuardSettings)
	s := h.core.guardSettings(context.Background())
	if len(s.SSH) != 2 || s.Panel[0].Fails != 7 || len(s.Probe) != 2 {
		t.Fatalf("fallback: %+v", s)
	}
}

// sshFails records n failed SSH connections from ip, as one scan would, and
// runs the judgement that follows.
func (h *harness) sshFails(ip string, n int) {
	h.t.Helper()
	c := h.core
	ctx := context.Background()
	c.recordEvent(ctx, ip, "ssh_fail", "kết nối SSH thất bại", n)
	c.sshJudge(ctx, map[string]*sshBatch{validate.KeyOf(ip): {addr: ip, n: n, last: h.now}})
}

func banOf(h *harness, ip string) (until int64, count int, reason string) {
	h.t.Helper()
	h.db.QueryRow("SELECT until, count, reason FROM bans WHERE ip = ?", ip).Scan(&until, &count, &reason)
	return
}

func TestSlowSSHScannerIsBanned(t *testing.T) {
	h := newHarness(t)
	ip := "203.0.113.61"

	// Four failures spread over the day stay under both default rules.
	for i := 0; i < 4; i++ {
		h.sshFails(ip, 1)
		h.now = h.now.Add(3 * time.Hour)
	}
	if until, _, _ := banOf(h, ip); until != 0 {
		t.Fatal("banned below the threshold")
	}
	// The fifth within 24 hours bans it for a day, on every port.
	h.sshFails(ip, 1)
	until, count, reason := banOf(h, ip)
	if count != 1 || until != h.now.Add(24*time.Hour).Unix() || !strings.Contains(reason, "5 kết nối thất bại trong 1 ngày") {
		t.Fatalf("slow scanner: until=%d count=%d reason=%q", until, count, reason)
	}
	var scope int
	h.db.QueryRow("SELECT scope FROM bans WHERE ip = ?", ip).Scan(&scope)
	if scope == 0 {
		t.Fatal("an SSH ban must cover every port")
	}

	// After the ban, counting starts afresh: one more failure is not a
	// second offence...
	h.now = h.now.Add(24*time.Hour + time.Minute)
	h.sshFails(ip, 1)
	if _, count, _ := banOf(h, ip); count != 1 {
		t.Fatalf("re-banned on the first failure after a ban: count=%d", count)
	}
	// ...but five more are, and that one lasts four times as long.
	h.sshFails(ip, 4)
	until, count, _ = banOf(h, ip)
	if count != 2 || until != h.now.Add(4*24*time.Hour).Unix() {
		t.Fatalf("repeat: until=%d count=%d", until, count)
	}

	// A burst still meets the fast rule, which bans for 15 minutes; when both
	// rules match the longer ban wins.
	burst := "203.0.113.62"
	h.sshFails(burst, 10)
	if until, _, reason := banOf(h, burst); until != h.now.Add(24*time.Hour).Unix() || !strings.Contains(reason, "trong 1 ngày") {
		t.Fatalf("burst: until=%d reason=%q", until, reason)
	}

	// The administrator's own address is never banned, and is not checked
	// again on every scan.
	adm := "198.51.100.66"
	h.core.recordEvent(context.Background(), adm, "ssh_login", "đăng nhập SSH thành công: root", 1)
	h.sshFails(adm, 6)
	if until, _, _ := banOf(h, adm); until != 0 {
		t.Fatal("the administrator's address was banned")
	}
	var spared int
	h.db.QueryRow("SELECT COUNT(*) FROM security_events WHERE ip = ? AND kind = 'ssh_spared'", adm).Scan(&spared)
	h.sshFails(adm, 1)
	var again int
	h.db.QueryRow("SELECT COUNT(*) FROM security_events WHERE ip = ? AND kind = 'ssh_spared'", adm).Scan(&again)
	if spared != 1 || again != 1 {
		t.Fatalf("spared events: %d then %d", spared, again)
	}
}

func TestCustomRulesApplyToPanelAndProbes(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if err := h.db.SetSettingJSON(ctx, keyGuardSettings, rpc.GuardSettings{
		SSH:   defaultGuard().SSH,
		Panel: []rpc.GuardRule{{Fails: 3, Window: 60, Ban: 120}},
		Probe: []rpc.GuardRule{{Fails: 8, Window: 60, Ban: 45}},
	}); err != nil {
		t.Fatal(err)
	}
	attacker := rpc.Meta{ClientIP: "203.0.113.71"}
	for i := 0; i < 2; i++ {
		_, err := call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, attacker, &rpc.LoginReq{Username: "admin", Password: "guess"})
		wantCode(t, err, 401, "invalid_credentials")
		h.now = h.now.Add(20 * time.Minute)
	}
	_, err := call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, attacker, &rpc.LoginReq{Username: "admin", Password: "guess"})
	wantCode(t, err, 429, "banned")
	if until, _, reason := banOf(h, "203.0.113.71"); until != h.now.Add(2*time.Hour).Unix() || !strings.Contains(reason, "3 lần trong 1 giờ") {
		t.Fatalf("panel: until=%d reason=%q", until, reason)
	}

	scanner := "203.0.113.72"
	for i := 0; i < 2; i++ {
		if _, err := call[rpc.GuardReport, rpc.Empty](h, rpc.MGuardReport, rpc.Meta{}, &rpc.GuardReport{IP: scanner, Kind: "entrance_probe", Count: 4}); err != nil {
			t.Fatal(err)
		}
		h.now = h.now.Add(10 * time.Minute)
	}
	if until, _, reason := banOf(h, scanner); until != h.now.Add(-10*time.Minute+45*time.Minute).Unix() || !strings.Contains(reason, "8 lần trong 1 giờ") {
		t.Fatalf("probe: until=%d reason=%q", until, reason)
	}
}

func gr(fails, window, ban int) rpc.GuardRule {
	return rpc.GuardRule{Fails: fails, Window: window, Ban: ban}
}
