package core

import (
	"runtime"
	"testing"

	"vpanel/internal/rpc"
)

func TestSwap(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()
	st, err := call[rpc.Empty, rpc.SwapStatus](h, rpc.MSwap, m, &rpc.Empty{})
	if err != nil || st.Sizes == nil {
		t.Fatalf("%+v %v", st, err)
	}
	// The synthetic hardware off Linux has 2 GB of RAM, no swap and a free disk.
	if runtime.GOOS != "linux" && (st.TotalMB != 0 || st.SuggestMB != 2048 || st.Reason != "") {
		t.Errorf("status: %+v", st)
	}
	// Only a size that was offered, and never on a development machine.
	for _, mb := range []int{-1, 0, 100, 1 << 30, 1024} {
		_, err := call[rpc.SwapCreateReq, rpc.JobStartResp](h, rpc.MSwapCreate, m, &rpc.SwapCreateReq{SizeMB: mb})
		wantCode(t, err, 400, "invalid")
	}
}
