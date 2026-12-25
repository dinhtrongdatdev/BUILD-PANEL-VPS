package core

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"vpanel/internal/jobs"
	"vpanel/internal/rpc"
	"vpanel/internal/swapfile"
	"vpanel/internal/sysinfo"
	"vpanel/internal/tuner"
)

// Swap for a VPS that has none, from the System page and the overview.

const jobKeySwap = "swap"

func (c *Core) swapStatus(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.SwapStatus, error) {
	hw := sysinfo.Hardware()
	free := hw.DiskFreeGB * 1024
	if b := sysinfo.FreeBytes("/"); b >= 0 {
		free = int(b >> 20)
	}
	st := &rpc.SwapStatus{TotalMB: hw.SwapTotalMB, MemMB: hw.MemTotalMB, FreeMB: free, Sizes: []int{}, Job: c.jobs.Latest(jobKeySwap)}
	if st.TotalMB > 0 {
		return st, nil
	}
	if !c.dev && c.inContainer(ctx) {
		st.Reason = "VPS chạy dạng container (OpenVZ/LXC) nên dùng chung kernel với máy chủ vật lý, không tự tạo swap được. Hãy nhờ nhà cung cấp VPS cấp swap."
		return st, nil
	}
	if st.SuggestMB, st.Sizes = tuner.SwapAdvice(st.MemMB, free); st.SuggestMB == 0 {
		st.Reason = fmt.Sprintf("Ổ đĩa chỉ còn trống %d MB, cần ít nhất 2 GB để tạo swap. Hãy dọn bớt file rồi thử lại.", free)
	}
	return st, nil
}

func (c *Core) swapCreate(ctx context.Context, call *rpc.Call, req *rpc.SwapCreateReq) (*rpc.JobStartResp, error) {
	st, err := c.swapStatus(ctx, call, &rpc.Empty{})
	if err != nil {
		return nil, err
	}
	switch {
	case st.TotalMB > 0:
		return nil, rpc.Invalid(fmt.Sprintf("VPS đã có %d MB swap", st.TotalMB))
	case st.Reason != "":
		return nil, rpc.Invalid(st.Reason)
	case !slices.Contains(st.Sizes, req.SizeMB):
		return nil, rpc.Invalid("Dung lượng swap không hợp lệ hoặc ổ đĩa không đủ chỗ")
	case c.dev:
		return nil, rpc.Invalid("Không tạo swap trên máy phát triển")
	}
	size := fmt.Sprintf("%d MB", req.SizeMB)
	j, err := c.jobs.Start("swap", jobKeySwap, "Bật swap "+size, func(ctx context.Context, log jobs.Log) error {
		// Again inside the job: a second click may have waited for the first.
		if sysinfo.Hardware().SwapTotalMB > 0 {
			return errors.New("VPS đã có swap")
		}
		err := swapfile.Create(ctx, c.run, req.SizeMB, log.Printf)
		// Before the job shows as finished: the page then reads the
		// hardware and the checks again.
		if rerr := c.reload(ctx); rerr != nil {
			c.log.Warn("hardware not read again after creating swap", "err", rerr)
		}
		c.mon.invalidate()
		if err != nil {
			return err
		}
		log.Printf("Swap %s đã hoạt động.", size)
		return nil
	}, func(err error) {
		d := size
		if err != nil {
			d += ": " + firstLineOf(err)
		}
		c.record(context.Background(), call, "system.swap", swapfile.Path, d, err == nil)
	})
	if err != nil {
		return nil, dbFail(err)
	}
	return &rpc.JobStartResp{Job: j}, nil
}

// swapSuggest feeds the health page: the size to suggest on a VPS without
// swap (0: it has some, or cannot have any).
func (c *Core) swapSuggest(ctx context.Context) int {
	st, err := c.swapStatus(ctx, nil, &rpc.Empty{})
	if err != nil {
		return 0
	}
	return st.SuggestMB
}
