package core

import (
	"context"
	"testing"

	"vpanel/internal/rpc"
)

func TestSystemUpdatesInDevelopment(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	st, err := c.sysUpdates(ctx, nil, &rpc.Empty{})
	if err != nil || st.Packages == nil || st.Removals == nil || st.Upgrade.Running {
		t.Fatalf("%+v %v", st, err)
	}
	if _, err := c.sysUpgrade(ctx, &rpc.Call{}, &rpc.UpgradeReq{}); err == nil {
		t.Fatal("an upgrade started on a development machine")
	}
	if _, err := c.sysReboot(ctx, &rpc.Call{}, &rpc.RebootReq{DelaySec: 60}); err == nil {
		t.Fatal("a development machine was rebooted")
	}
	if _, err := c.sysUpgradeLog(ctx, nil, &rpc.UpgradeLogReq{After: "../../etc/shadow"}); err == nil {
		t.Fatal("a forged cursor was accepted")
	}
}
