package tuner

import "math"

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// floorTo rounds v down to a multiple of step.
func floorTo(v, step int) int { return v / step * step }

// ValidProfile reports whether p is a known profile.
func ValidProfile(p Profile) bool {
	return p == ProfileBalanced || p == ProfileDB || p == ProfileApp
}

// dbFraction is the share of RAM given to the InnoDB buffer pool under the
// balanced profile. Small machines need most of their memory for the OS and
// the apps, so the share grows with size: 12.5% at 1 GB, 25% at 2 GB, 37.5%
// at 4 GB, and 50% from 8 GB up.
func dbFraction(memMB int) float64 {
	if memMB <= 0 {
		return 0.125
	}
	f := 0.125 * (math.Log2(float64(memMB)/1024) + 1)
	return math.Max(0.125, math.Min(0.5, f))
}

// Compute derives every setting from the hardware. It is a pure function:
// the same hardware and profile always give the same plan.
func Compute(hw Hardware, profile Profile) Plan {
	if !ValidProfile(profile) {
		profile = ProfileBalanced
	}
	mem := hw.MemTotalMB
	if mem < 256 {
		mem = 256
	}
	cores := clamp(hw.Cores, 1, 256)

	// ---- MariaDB ----
	frac := dbFraction(mem)
	switch profile {
	case ProfileDB:
		frac = math.Min(0.65, frac*1.3)
	case ProfileApp:
		frac *= 0.6
	}
	pool := clamp(floorTo(int(float64(mem)*frac), 16), 64, mem*7/10)
	db := MariaDB{
		BufferPoolMB:      pool,
		LogFileMB:         clamp(floorTo(pool/4, 16), 48, 2048),
		MaxConnections:    clamp(mem/25, 30, 500),
		TableOpenCache:    clamp(mem/2, 400, 4000),
		PerformanceSchema: mem >= 4000,
	}
	db.ThreadCacheSize = clamp(db.MaxConnections/4, 8, 100)
	switch {
	case mem < 2000:
		db.TmpTableMB = 16
	case mem < 4000:
		db.TmpTableMB = 32
	case mem < 16000:
		db.TmpTableMB = 64
	default:
		db.TmpTableMB = 128
	}
	switch {
	case hw.Rotational:
		db.IOCapacity, db.IOCapacityMax = 200, 400
	case cores >= 4:
		db.IOCapacity, db.IOCapacityMax = 2000, 4000
	default:
		db.IOCapacity, db.IOCapacityMax = 1000, 2000
	}

	// ---- nginx ----
	ng := Nginx{WorkerProcesses: clamp(cores, 1, 8)}
	switch {
	case mem < 1000:
		ng.WorkerConnections, ng.SSLSessionCacheMB = 1024, 5
	case mem < 4000:
		ng.WorkerConnections, ng.SSLSessionCacheMB = 2048, 10
	case mem < 8000:
		ng.WorkerConnections, ng.SSLSessionCacheMB = 4096, 10
	default:
		ng.WorkerConnections, ng.SSLSessionCacheMB = 8192, 20
	}
	ng.RlimitNofile = max(8192, ng.WorkerConnections*4)

	// ---- php-fpm (phpMyAdmin only, spawned on demand) ----
	php := PHPFPM{IdleTimeoutSec: 30}
	switch {
	case mem < 2000:
		php.MaxChildren = 2
	case mem < 4000:
		php.MaxChildren = 3
	default:
		php.MaxChildren = 4
	}
	// ---- PHP websites: each runs its own php-fpm ----
	php.PM = "ondemand"
	switch {
	case mem < 1500:
		php.SiteMaxChildren, php.SiteMemoryLimitMB, php.OpcacheMB = 4, 128, 64
	case mem < 3000:
		php.SiteMaxChildren, php.SiteMemoryLimitMB, php.OpcacheMB = 6, 256, 96
	case mem < 6000:
		php.SiteMaxChildren, php.SiteMemoryLimitMB, php.OpcacheMB, php.PM = 10, 256, 128, "dynamic"
	case mem < 12000:
		php.SiteMaxChildren, php.SiteMemoryLimitMB, php.OpcacheMB, php.PM = 16, 256, 192, "dynamic"
	default:
		php.SiteMaxChildren, php.SiteMemoryLimitMB, php.OpcacheMB, php.PM = 24, 512, 256, "dynamic"
	}

	// ---- the panel itself ----
	pn := Panel{Argon2Threads: 1, WebMemLimitMB: 48}
	switch {
	case mem < 1000:
		pn.Argon2MemoryKiB, pn.Argon2Time = 19*1024, 2
	case mem < 2000:
		pn.Argon2MemoryKiB, pn.Argon2Time = 32*1024, 2
	case mem < 4000:
		pn.Argon2MemoryKiB, pn.Argon2Time = 46*1024, 2
	default:
		pn.Argon2MemoryKiB, pn.Argon2Time = 64*1024, 3
	}
	// The core must be able to hold one argon2 computation on top of its
	// normal working set.
	pn.CoreMemLimitMB = 48 + int(pn.Argon2MemoryKiB/1024)

	// ---- Go apps: what is left after everything else ----
	osReserve := clamp(mem*15/100, 160, 1024)
	dbOverhead := 96 + db.MaxConnections // per-connection buffers, ~1 MB each in practice
	other := 64 + pn.CoreMemLimitMB + pn.WebMemLimitMB
	budget := mem - pool - dbOverhead - osReserve - other
	appMax := clamp(floorTo(budget*6/10, 16), 64, 8192)
	app := GoApp{
		MemoryMaxMB:  appMax,
		MemoryHighMB: floorTo(appMax*85/100, 8),
		CPUQuotaPct:  cores * 100,
		LimitNofile:  65535,
	}
	app.GoMemLimitMB = app.MemoryHighMB * 9 / 10

	// ---- kernel ----
	kn := Kernel{Swappiness: 10, BBR: true, FileMax: 2097152, Somaxconn: 4096}
	if mem < 2000 {
		kn.Somaxconn = 1024
	}
	if hw.SwapTotalMB == 0 && hw.DiskFreeGB >= 6 {
		switch {
		case mem <= 1100:
			kn.SwapfileMB = 1024
		case mem <= 2100:
			kn.SwapfileMB = 2048
		}
		// Never spend more than a fifth of the free disk on swap.
		if kn.SwapfileMB > hw.DiskFreeGB*1024/5 {
			kn.SwapfileMB = floorTo(hw.DiskFreeGB*1024/5, 256)
		}
	}

	// ---- journald: 2% of the disk, bounded ----
	jd := Journald{SystemMaxUseMB: clamp(hw.DiskTotalGB*1024/50, 64, 1024)}

	return Plan{
		Profile:  profile,
		MariaDB:  db,
		Nginx:    ng,
		PHPFPM:   php,
		GoApp:    app,
		Panel:    pn,
		Kernel:   kn,
		Journald: jd,
	}
}

// PHPSiteMemoryMax is the memory cgroup limit of one PHP website: every
// worker at its memory_limit plus OPcache and the master, never more than
// 70% of the RAM. A runaway website is stopped by the kernel before the
// rest of the VPS suffers.
func PHPSiteMemoryMax(memMB, children, memoryLimitMB, opcacheMB int) int {
	want := children*memoryLimitMB + opcacheMB + 64
	return clamp(want, 128, max(128, memMB*7/10))
}
