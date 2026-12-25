package tuner

import (
	"slices"
	"testing"
)

func TestSwapAdvice(t *testing.T) {
	for _, c := range []struct {
		mem, free, want int
		sizes           []int
	}{
		{957, 20 * 1024, 1024, []int{512, 1024, 2048, 4096, 8192}},
		{1967, 26 * 1024, 2048, []int{512, 1024, 2048, 4096, 8192}},
		{3900, 40 * 1024, 2048, []int{512, 1024, 2048, 4096, 8192}},
		{15900, 200 * 1024, 4096, []int{512, 1024, 2048, 4096, 8192}},
		// Small disks: a smaller file, then none at all.
		{1967, 8 * 1024, 1024, []int{512, 1024, 2048, 4096}},
		{480, 3 * 1024, 512, []int{512, 1024}},
		{480, 2048, 512, []int{512, 1024}},
		{480, 1500, 0, []int{}},
		{480, 0, 0, []int{}},
	} {
		got, sizes := SwapAdvice(c.mem, c.free)
		if got != c.want || !slices.Equal(sizes, c.sizes) {
			t.Errorf("mem=%d free=%d: %d %v, want %d %v", c.mem, c.free, got, sizes, c.want, c.sizes)
		}
	}
	// What the installer creates by itself is what the page suggests.
	for _, mem := range []int{480, 957, 1967} {
		hw := Hardware{Cores: 1, MemTotalMB: mem, DiskTotalGB: 25, DiskFreeGB: 20}
		if s, _ := SwapAdvice(mem, 20*1024); s != Compute(hw, ProfileBalanced).Kernel.SwapfileMB {
			t.Errorf("mem=%d: page suggests %d, installer creates %d", mem, s, Compute(hw, ProfileBalanced).Kernel.SwapfileMB)
		}
	}
}
