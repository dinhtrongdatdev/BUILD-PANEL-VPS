package core

import (
	"context"
	"testing"
	"time"

	"vpanel/internal/firewall"
	"vpanel/internal/rpc"
)

func TestHealthFixAllowsOnlyKnownRepairs(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()
	for _, id := range []string{"", "reboot", "timedatectl set-ntp true", "time-sync; rm -rf /"} {
		_, err := call[rpc.HealthFixReq, rpc.JobStartResp](h, rpc.MHealthFix, m, &rpc.HealthFixReq{ID: id})
		wantCode(t, err, 400, "invalid")
	}
	// A known repair is still refused on a development machine: it would
	// change the host.
	_, err := call[rpc.HealthFixReq, rpc.JobStartResp](h, rpc.MHealthFix, m, &rpc.HealthFixReq{ID: "time-sync"})
	wantCode(t, err, 400, "invalid")
}

func TestHealthStatusAndIncidents(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()
	st, err := call[rpc.Empty, rpc.HealthResp](h, rpc.MHealth, m, &rpc.Empty{})
	if err != nil {
		t.Fatal(err)
	}
	if st.Level == "" || st.CheckedAt == 0 || len(st.Checks) == 0 || st.Attacks.Top == nil {
		t.Fatalf("health: %+v", st)
	}
	// The failed sign-in of an attacker shows up in the summary.
	_, _ = call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, rpc.Meta{ClientIP: "198.51.100.77"}, &rpc.LoginReq{Username: "admin", Password: "wrong-password-1"})
	st, _ = call[rpc.Empty, rpc.HealthResp](h, rpc.MHealth, m, &rpc.Empty{})
	if st.Attacks.PanelFails < 1 || len(st.Attacks.Top) == 0 || st.Attacks.Top[0].IP != "198.51.100.77" {
		t.Fatalf("attacks: %+v", st.Attacks)
	}

	// An incident opens with a problem, keeps its start, takes the worst
	// level, and closes only after two good checks.
	ctx := context.Background()
	c := h.core
	disk := func(level string) []rpc.HealthCheck {
		return []rpc.HealthCheck{{Key: "disk:/", Where: "Ổ đĩa /", Title: "Ổ đĩa", Level: level, Value: level}}
	}
	t0 := h.now
	c.trackIncidents(ctx, disk("warn"), t0)
	cs := disk("crit")
	c.trackIncidents(ctx, cs, t0.Add(time.Minute))
	if cs[0].Since != t0.Unix() {
		t.Fatalf("since = %d, want %d", cs[0].Since, t0.Unix())
	}
	c.trackIncidents(ctx, disk("ok"), t0.Add(2*time.Minute))
	c.trackIncidents(ctx, disk("warn"), t0.Add(3*time.Minute)) // back before it closed
	c.trackIncidents(ctx, disk("ok"), t0.Add(4*time.Minute))
	c.trackIncidents(ctx, disk("ok"), t0.Add(5*time.Minute))
	inc, err := call[rpc.IncidentsReq, rpc.IncidentsResp](h, rpc.MHealthIncidents, m, &rpc.IncidentsReq{})
	if err != nil {
		t.Fatal(err)
	}
	// Only the test's own incident: the host's real disks may add others.
	var mine []rpc.Incident
	for _, x := range inc.Incidents {
		if x.Key == "disk:/" && x.Where == "Ổ đĩa /" && x.Title == "Ổ đĩa" {
			mine = append(mine, x)
		}
	}
	if len(mine) != 1 {
		t.Fatalf("incidents: %+v", inc.Incidents)
	}
	got := mine[0]
	if got.Level != "crit" || got.Started != t0.Unix() || got.Ended != t0.Add(5*time.Minute).Unix() || got.Where != "Ổ đĩa /" {
		t.Fatalf("incident: %+v", got)
	}
}

func TestHealthHistory(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()
	now := h.now.Unix() / 60 * 60
	for i := int64(0); i < 10; i++ {
		if _, err := h.db.Exec(`INSERT INTO metrics(t, cpu, mem, swap, load, disk, rx, tx, dread, dwrite, db_conns, redis_mem, fails)
			VALUES(?, ?, 50, 0, 0.5, 40, 100, 200, 0, 0, 3, -1, 1)`, now-i*60, float64(i)); err != nil {
			t.Fatal(err)
		}
	}
	hist, err := call[rpc.HealthHistoryReq, rpc.HealthHistory](h, rpc.MHealthHistory, m, &rpc.HealthHistoryReq{Range: "6h"})
	if err != nil {
		t.Fatal(err)
	}
	if hist.StepSec != 60 || len(hist.T) != 10 || hist.Mem[0] != 50 || hist.Fails[0] != 1 || hist.DBConns[0] != 3 {
		t.Fatalf("history: %+v", hist)
	}
	day, _ := call[rpc.HealthHistoryReq, rpc.HealthHistory](h, rpc.MHealthHistory, m, &rpc.HealthHistoryReq{Range: "24h"})
	var fails float64
	for _, f := range day.Fails {
		fails += f
	}
	if day.StepSec != 300 || fails != 10 {
		t.Fatalf("24h: step %d, fails %v", day.StepSec, fails)
	}
	_, err = call[rpc.HealthHistoryReq, rpc.HealthHistory](h, rpc.MHealthHistory, m, &rpc.HealthHistoryReq{Range: "1y"})
	wantCode(t, err, 400, "invalid")
}

func TestSSHBanSparesTheAdministrator(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	// The administrator signed in over SSH from this address.
	c.recordEvent(ctx, "203.0.113.5", "ssh_login", "root", 1)
	c.banScope(ctx, "203.0.113.5", "dò mật khẩu SSH", firewall.ScopeAll, 15*time.Minute)
	var n int
	_ = h.db.QueryRow("SELECT COUNT(*) FROM bans WHERE ip = '203.0.113.5'").Scan(&n)
	if n != 0 {
		t.Fatal("an administrator's address was banned")
	}
	c.banScope(ctx, "198.51.100.9", "dò mật khẩu SSH", firewall.ScopeAll, 15*time.Minute)
	var scope int
	if err := h.db.QueryRow("SELECT scope FROM bans WHERE ip = '198.51.100.9'").Scan(&scope); err != nil || scope != 1 {
		t.Fatalf("scope %d, err %v", scope, err)
	}
	// A later panel-only ban does not narrow it.
	c.ban(ctx, "198.51.100.9", "dò đường dẫn panel", 15*time.Minute)
	_ = h.db.QueryRow("SELECT scope FROM bans WHERE ip = '198.51.100.9'").Scan(&scope)
	if scope != 1 {
		t.Fatal("a panel ban narrowed an SSH ban")
	}
}
