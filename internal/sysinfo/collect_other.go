//go:build !linux

package sysinfo

import (
	"errors"
	"math"
	"os"
	"runtime"
	"time"
)

// Non-Linux builds exist only so the panel can be run on a developer machine
// to work on the UI. They report plausible synthetic numbers.

var devStart = time.Now()

func wave(period, phase float64) float64 {
	t := time.Since(devStart).Seconds()
	return 0.5 + 0.5*math.Sin(2*math.Pi*t/period+phase)
}

func readRaw() (raw, error) {
	t := time.Since(devStart).Seconds()
	busy := 0.08 + 0.35*wave(90, 0) + 0.1*wave(13, 1)
	total := uint64(t * 100 * 2)
	return raw{
		cpuTotal:    total,
		cpuIdle:     uint64(float64(total) * (1 - busy)),
		memTotalKB:  2 * 1024 * 1024,
		memAvailKB:  uint64((1.1 - 0.3*wave(240, 2)) * 1024 * 1024),
		memCachedKB: 420 * 1024,
		swapTotalKB: 1024 * 1024,
		swapFreeKB:  990 * 1024,
		load1:       0.2 + wave(90, 0),
		load5:       0.4,
		load15:      0.3,
		rx:          uint64(t * (40_000 + 200_000*wave(60, 0.5))),
		tx:          uint64(t * (20_000 + 90_000*wave(45, 2.5))),
		rd:          uint64(t * 30_000),
		wr:          uint64(t * (80_000 + 100_000*wave(30, 1))),
		uptime:      86400*3 + t,
	}, nil
}

func readHost() Host {
	hn, _ := os.Hostname()
	return Host{
		Hostname: hn,
		OS:       "Dev (" + runtime.GOOS + ")",
		Kernel:   "dev",
		Arch:     runtime.GOARCH,
		CPUModel: "Synthetic CPU",
		Cores:    2,
	}
}

func OSRelease() (id, version string) { return runtime.GOOS, "dev" }

func readDisks() []Disk {
	return []Disk{{Mount: "/", Device: "/dev/vda1", FS: "ext4", TotalGB: 40, UsedGB: 11.4, FreeGB: 26.5, UsedPct: 30.1, InodesUsedPct: 6.2}}
}

func Hardware() HardwareFacts {
	return HardwareFacts{Cores: 2, MemTotalMB: 1967, SwapTotalMB: 0, DiskTotalGB: 40, DiskFreeGB: 26}
}

func (s *Sampler) topProcs(int) []Proc {
	return []Proc{
		{PID: 812, Name: "mariadbd", User: "mysql", CPUPct: round1(4 * wave(40, 0)), RSSMB: 212.4},
		{PID: 1033, Name: "shop-api", User: "app-shop", CPUPct: round1(9 * wave(25, 1)), RSSMB: 48.1},
		{PID: 640, Name: "nginx", User: "www-data", CPUPct: 0.3, RSSMB: 9.8},
		{PID: 590, Name: "vpanel", User: "root", CPUPct: 0.2, RSSMB: 21.5},
	}
}

// OOMKills is not available outside Linux.
func OOMKills() (uint64, bool) { return 0, false }

// ClockSynced is unknown outside Linux.
func ClockSynced() (synced, known bool) { return false, false }

// StepClock is not done off Linux.
func StepClock(time.Duration) error { return errors.New("không chỉnh đồng hồ ngoài Linux") }

// FreeBytes is unknown off Linux.
func FreeBytes(string) int64 { return -1 }
