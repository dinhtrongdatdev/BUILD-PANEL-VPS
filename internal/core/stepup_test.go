package core

import (
	"context"
	"testing"
	"time"

	"vpanel/internal/rpc"
	"vpanel/internal/store"
)

func TestStepUp(t *testing.T) {
	h := newHarness(t)
	// newHarness turns the re-check on; a fresh panel has it off.
	if err := h.db.SetSetting(context.Background(), store.KeyStepUp, "0"); err != nil {
		t.Fatal(err)
	}
	if err := h.core.reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	m, secret, _ := h.signIn()
	ban := func(ip string) {
		h.db.Exec("INSERT INTO bans(ip, reason, until, count, created_at) VALUES(?, 'test', ?, 1, ?)",
			ip, h.now.Add(time.Hour).Unix(), h.now.Unix())
	}
	unban := func(ip string) error {
		_, err := call[rpc.UnbanReq, rpc.Empty](h, rpc.MFirewallUnban, m, &rpc.UnbanReq{IP: ip})
		return err
	}

	// Off by default: a signed-in session does sensitive actions without
	// typing the code again.
	me, err := call[rpc.Empty, rpc.MeResp](h, rpc.MAuthMe, m, &rpc.Empty{})
	if err != nil || me.StepUp {
		t.Fatalf("me: %+v %v", me, err)
	}
	ban("203.0.113.9")
	if err := unban("203.0.113.9"); err != nil {
		t.Fatalf("unban with the re-check off: %v", err)
	}

	// Turning it on takes a valid code.
	_, err = call[rpc.StepUpReq, rpc.StepUpResp](h, rpc.MAuthStepUp, m, &rpc.StepUpReq{Enabled: true, Code: "000000"})
	wantCode(t, err, 400, "invalid_code")
	r, err := call[rpc.StepUpReq, rpc.StepUpResp](h, rpc.MAuthStepUp, m, &rpc.StepUpReq{Enabled: true, Code: h.code(secret)})
	if err != nil || !r.StepUp {
		t.Fatalf("step-up on: %+v %v", r, err)
	}
	if v, _, _ := h.db.Setting(context.Background(), store.KeyStepUp); v != "1" {
		t.Fatalf("stored setting = %q", v)
	}
	ban("203.0.113.10")
	wantCode(t, unban("203.0.113.10"), 403, "elevation_required")
	if _, err := call[rpc.CodeReq, rpc.ElevateResp](h, rpc.MAuthElevate, m, &rpc.CodeReq{Code: h.code(secret)}); err != nil {
		t.Fatalf("elevate: %v", err)
	}
	if err := unban("203.0.113.10"); err != nil {
		t.Fatalf("unban after elevation: %v", err)
	}

	// Turning it off takes a valid code too, even while elevated.
	_, err = call[rpc.StepUpReq, rpc.StepUpResp](h, rpc.MAuthStepUp, m, &rpc.StepUpReq{Enabled: false, Code: "000000"})
	wantCode(t, err, 400, "invalid_code")
	if !h.core.stepUpOn() {
		t.Fatal("a wrong code turned the re-check off")
	}
	r, err = call[rpc.StepUpReq, rpc.StepUpResp](h, rpc.MAuthStepUp, m, &rpc.StepUpReq{Enabled: false, Code: h.code(secret)})
	if err != nil || r.StepUp {
		t.Fatalf("step-up off: %+v %v", r, err)
	}
	h.now = h.now.Add(elevateTTL + time.Second) // the elevation is over...
	ban("203.0.113.11")
	if err := unban("203.0.113.11"); err != nil { // ...and is not needed
		t.Fatalf("unban with the re-check off again: %v", err)
	}
}
