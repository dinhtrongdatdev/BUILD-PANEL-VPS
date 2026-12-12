package tuner

import "testing"

func hw(memMB, cores int) Hardware {
	return Hardware{Cores: cores, MemTotalMB: memMB, DiskTotalGB: 40, DiskFreeGB: 30}
}

func TestBufferPoolTracksPlanTable(t *testing.T) {
	// Real VPSes report slightly less than their nominal size.
	cases := []struct {
		mem      int
		min, max int
	}{
		{957, 96, 160},     // "1 GB"  -> ~128M
		{1967, 448, 544},   // "2 GB"  -> ~512M
		{3900, 1344, 1600}, // "4 GB"  -> ~1.5G
		{7900, 3700, 4096}, // "8 GB"  -> ~50%
		{16000, 7800, 8000},
	}
	for _, c := range cases {
		got := Compute(hw(c.mem, 2), ProfileBalanced).MariaDB.BufferPoolMB
		if got < c.min || got > c.max {
			t.Errorf("mem=%d: buffer pool %d MB not in [%d, %d]", c.mem, got, c.min, c.max)
		}
	}
}

func TestProfilesOrder(t *testing.T) {
	for _, mem := range []int{957, 1967, 3900, 7900, 32000} {
		bal := Compute(hw(mem, 2), ProfileBalanced)
		db := Compute(hw(mem, 2), ProfileDB)
		app := Compute(hw(mem, 2), ProfileApp)
		if !(db.MariaDB.BufferPoolMB >= bal.MariaDB.BufferPoolMB && bal.MariaDB.BufferPoolMB >= app.MariaDB.BufferPoolMB) {
			t.Errorf("mem=%d: pool order db=%d bal=%d app=%d", mem, db.MariaDB.BufferPoolMB, bal.MariaDB.BufferPoolMB, app.MariaDB.BufferPoolMB)
		}
		if !(app.GoApp.MemoryMaxMB >= bal.GoApp.MemoryMaxMB && bal.GoApp.MemoryMaxMB >= db.GoApp.MemoryMaxMB) {
			t.Errorf("mem=%d: app memory order app=%d bal=%d db=%d", mem, app.GoApp.MemoryMaxMB, bal.GoApp.MemoryMaxMB, db.GoApp.MemoryMaxMB)
		}
	}
}

func TestPlanNeverOvercommits(t *testing.T) {
	for _, mem := range []int{480, 957, 1967, 3900, 7900, 16000, 64000, 256000} {
		for _, p := range []Profile{ProfileBalanced, ProfileDB, ProfileApp} {
			pl := Compute(hw(mem, 4), p)
			d, a, pn := pl.MariaDB, pl.GoApp, pl.Panel
			if d.BufferPoolMB < 64 || d.BufferPoolMB > mem*7/10 {
				t.Errorf("mem=%d %s: pool %d out of bounds", mem, p, d.BufferPoolMB)
			}
			if mem >= 900 {
				if sum := d.BufferPoolMB + a.MemoryMaxMB + pn.CoreMemLimitMB + pn.WebMemLimitMB; sum > mem {
					t.Errorf("mem=%d %s: pool+app+panel = %d exceeds RAM", mem, p, sum)
				}
			}
			if !(a.GoMemLimitMB < a.MemoryHighMB && a.MemoryHighMB < a.MemoryMaxMB) {
				t.Errorf("mem=%d %s: GOMEMLIMIT %d < MemoryHigh %d < MemoryMax %d violated", mem, p, a.GoMemLimitMB, a.MemoryHighMB, a.MemoryMaxMB)
			}
			if d.LogFileMB < 48 || d.MaxConnections < 30 || d.MaxConnections > 500 || d.ThreadCacheSize < 8 {
				t.Errorf("mem=%d %s: mariadb bounds %+v", mem, p, d)
			}
			if pn.Argon2MemoryKiB < 19*1024 || pn.CoreMemLimitMB <= int(pn.Argon2MemoryKiB/1024) {
				t.Errorf("mem=%d %s: panel %+v", mem, p, pn)
			}
		}
	}
}

func TestDiskAndSwap(t *testing.T) {
	if p := Compute(Hardware{Cores: 2, MemTotalMB: 4000, Rotational: true}, ProfileBalanced); p.MariaDB.IOCapacity != 200 {
		t.Errorf("HDD io_capacity = %d", p.MariaDB.IOCapacity)
	}
	if p := Compute(Hardware{Cores: 8, MemTotalMB: 16000}, ProfileBalanced); p.MariaDB.IOCapacity != 2000 || !p.MariaDB.PerformanceSchema {
		t.Errorf("large SSD box: %+v", p.MariaDB)
	}
	small := Hardware{Cores: 1, MemTotalMB: 957, DiskTotalGB: 25, DiskFreeGB: 20}
	if p := Compute(small, ProfileBalanced); p.Kernel.SwapfileMB != 1024 || p.MariaDB.PerformanceSchema {
		t.Errorf("1 GB box: swap=%d ps=%v", p.Kernel.SwapfileMB, p.MariaDB.PerformanceSchema)
	}
	small.SwapTotalMB = 512
	if p := Compute(small, ProfileBalanced); p.Kernel.SwapfileMB != 0 {
		t.Error("swapfile planned although swap exists")
	}
	tight := Hardware{Cores: 1, MemTotalMB: 957, DiskTotalGB: 10, DiskFreeGB: 3}
	if p := Compute(tight, ProfileBalanced); p.Kernel.SwapfileMB != 0 {
		t.Error("swapfile planned on a nearly full disk")
	}
	big := Hardware{Cores: 4, MemTotalMB: 8000, DiskTotalGB: 80, DiskFreeGB: 60}
	if p := Compute(big, ProfileBalanced); p.Kernel.SwapfileMB != 0 {
		t.Error("swapfile planned on an 8 GB box")
	}
	if p := Compute(Hardware{Cores: 1, MemTotalMB: 1000, DiskTotalGB: 2}, ProfileBalanced); p.Journald.SystemMaxUseMB != 64 {
		t.Errorf("journald floor: %d", p.Journald.SystemMaxUseMB)
	}
}

func TestUnknownProfileFallsBack(t *testing.T) {
	if p := Compute(hw(2000, 2), Profile("nonsense")); p.Profile != ProfileBalanced {
		t.Errorf("profile = %q", p.Profile)
	}
}

func TestPHPSiteDefaults(t *testing.T) {
	prev := 0
	for _, mem := range []int{480, 957, 1967, 3900, 7900, 16000, 64000} {
		p := Compute(hw(mem, 2), ProfileBalanced).PHPFPM
		if p.SiteMaxChildren < prev || p.SiteMaxChildren < 1 {
			t.Errorf("mem=%d: children %d should grow with RAM", mem, p.SiteMaxChildren)
		}
		prev = p.SiteMaxChildren
		if p.PM != "ondemand" && p.PM != "dynamic" {
			t.Errorf("mem=%d: pm %q", mem, p.PM)
		}
		if mem < 3000 && p.PM != "ondemand" {
			t.Errorf("mem=%d: small VPS must start workers on demand", mem)
		}
		lim := PHPSiteMemoryMax(mem, p.SiteMaxChildren, p.SiteMemoryLimitMB, p.OpcacheMB)
		if lim > max(128, mem*7/10) || lim < 128 {
			t.Errorf("mem=%d: site memory max %d out of bounds", mem, lim)
		}
	}
}
