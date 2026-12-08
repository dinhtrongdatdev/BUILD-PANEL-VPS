package core

import (
	"testing"

	"vpanel/internal/rpc"
)

func TestUpdateNotSupportedInDevelopment(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()
	st, err := call[rpc.UpdateStatusReq, rpc.UpdateStatus](h, rpc.MUpdateStatus, m, &rpc.UpdateStatusReq{})
	if err != nil {
		t.Fatal(err)
	}
	if st.Supported || st.Reason == "" || st.Current == "" || st.Settings.Hour != 4 || st.Settings.Auto {
		t.Fatalf("status: %+v", st)
	}
	// Applying needs elevation first, and is refused here anyway.
	_, err = call[rpc.UpdateApplyReq, rpc.JobStartResp](h, rpc.MUpdateApply, m, &rpc.UpdateApplyReq{Version: "v9.9.9"})
	if err == nil {
		t.Fatal("an update was started in development mode")
	}
	_, err = call[rpc.UpdateSettings, rpc.UpdateStatus](h, rpc.MUpdateSettings, m, &rpc.UpdateSettings{Auto: true, Hour: 3})
	wantCode(t, err, 403, "elevation_required")
}
