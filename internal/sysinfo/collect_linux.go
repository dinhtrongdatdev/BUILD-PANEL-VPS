//go:build linux

package sysinfo

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func readFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

func readRaw() (raw, error) {
	var r raw
	var ok bool
	if r.cpuTotal, r.cpuIdle, ok = parseCPUStat(readFile("/proc/stat")); !ok {
		return r, errors.New("sysinfo: cannot read /proc/stat")
	}
	m := parseMeminfo(readFile("/proc/meminfo"))
	r.memTotalKB = m["MemTotal"]
	r.memAvailKB = m["MemAvailable"]
	r.memCachedKB = m["Cached"] + m["Buffers"] + m["SReclaimable"]
	r.swapTotalKB = m["SwapTotal"]
	r.swapFreeKB = m["SwapFree"]
	r.load1, r.load5, r.load15 = parseLoadavg(readFile("/proc/loadavg"))
	r.rx, r.tx = parseNetDev(readFile("/proc/net/dev"))
	r.rd, r.wr = parseDiskstats(readFile("/proc/diskstats"))
	r.uptime = parseUptime(readFile("/proc/uptime"))
	return r, nil
}

func readHost() Host {
	h := Host{Arch: runtime.GOARCH}
	h.Hostname, _ = os.Hostname()
	h.OS = parseOSRelease(readFile("/etc/os-release"))
	h.Kernel = strings.TrimSpace(readFile("/proc/sys/kernel/osrelease"))
	h.CPUModel, h.Cores = parseCPUInfo(readFile("/proc/cpuinfo"))
	if h.Cores == 0 {
		h.Cores = runtime.NumCPU()
	}
	return h
}

// OSRelease returns the distribution ID and VERSION_ID (e.g. "ubuntu", "24.04").
func OSRelease() (id, version string) {
	return parseOSVersion(readFile("/etc/os-release"))
}

func statfs(path string) (total, free, avail, inodes, inodesFree uint64, ok bool) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return
	}
	bs := uint64(st.Bsize)
	return st.Blocks * bs, st.Bfree * bs, st.Bavail * bs, st.Files, st.Ffree, true
}

func readDisks() []Disk {
	const gb = 1 << 30
	var out []Disk
	for _, m := range parseMounts(readFile("/proc/mounts")) {
		total, free, avail, inodes, inodesFree, ok := statfs(m.point)
		if !ok || total == 0 {
			continue
		}
		d := Disk{
			Mount:   m.point,
			Device:  m.device,
			FS:      m.fs,
			TotalGB: round1(float64(total) / gb),
			UsedGB:  round1(float64(total-free) / gb),
			FreeGB:  round1(float64(avail) / gb),
		}
		// Same formula as df: space reserved for root is not "available".
		if used := total - free; used+avail > 0 {
			d.UsedPct = round1(100 * float64(used) / float64(used+avail))
		}
		if inodes > 0 {
			d.InodesUsedPct = round1(100 * float64(inodes-inodesFree) / float64(inodes))
		}
		out = append(out, d)
	}
	return out
}

// rootDiskRotational reports whether the disk under / is a spinning disk.
func rootDiskRotational() bool {
	var dev string
	for _, m := range parseMounts(readFile("/proc/mounts")) {
		if m.point == "/" {
			dev = filepath.Base(m.device)
		}
	}
	if dev == "" {
		return false
	}
	// Strip the partition suffix: sda1 -> sda, nvme0n1p2 -> nvme0n1.
	for len(dev) > 0 {
		if s := readFile("/sys/block/" + dev + "/queue/rotational"); s != "" {
			return strings.TrimSpace(s) == "1"
		}
		dev = dev[:len(dev)-1]
		dev = strings.TrimSuffix(dev, "p")
	}
	return false
}

// Hardware inspects the machine for the tuner.
func Hardware() HardwareFacts {
	const gb = 1 << 30
	m := parseMeminfo(readFile("/proc/meminfo"))
	_, cores := parseCPUInfo(readFile("/proc/cpuinfo"))
	if cores == 0 {
		cores = runtime.NumCPU()
	}
	f := HardwareFacts{
		Cores:       cores,
		MemTotalMB:  int(m["MemTotal"] / 1024),
		SwapTotalMB: int(m["SwapTotal"] / 1024),
		Rotational:  rootDiskRotational(),
	}
	if total, _, avail, _, _, ok := statfs("/"); ok {
		f.DiskTotalGB = int(total / gb)
		f.DiskFreeGB = int(avail / gb)
	}
	return f
}

var (
	userCacheMu sync.Mutex
	userCache   = map[uint32]string{}
)

func userName(uid uint32) string {
	userCacheMu.Lock()
	defer userCacheMu.Unlock()
	if n, ok := userCache[uid]; ok {
		return n
	}
	n := strconv.FormatUint(uint64(uid), 10)
	if u, err := user.LookupId(n); err == nil {
		n = u.Username
	}
	userCache[uid] = n
	return n
}

// clockTicks is USER_HZ, 100 on every Linux architecture we target.
const clockTicks = 100

// topProcs returns the n processes using the most CPU since the previous
// call, breaking ties by memory. It walks /proc once per call.
func (s *Sampler) topProcs(n int) []Proc {
	s.procMu.Lock()
	defer s.procMu.Unlock()

	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	now := time.Now()
	dt := now.Sub(s.procPrevAt).Seconds()
	pageMB := float64(os.Getpagesize()) / (1 << 20)
	cur := make(map[int]uint64, len(entries))
	var out []Proc
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := "/proc/" + e.Name()
		comm, ticks, rss, ok := parsePidStat(readFile(dir + "/stat"))
		if !ok || rss <= 0 { // rss 0 = kernel thread
			continue
		}
		cur[pid] = ticks
		p := Proc{PID: pid, Name: comm, RSSMB: round1(float64(rss) * pageMB)}
		if prev, seen := s.procPrev[pid]; seen && dt > 0 && ticks >= prev {
			p.CPUPct = round1(100 * float64(ticks-prev) / clockTicks / dt)
		}
		if fi, err := os.Stat(dir); err == nil {
			if st, ok := fi.Sys().(*syscall.Stat_t); ok {
				p.User = userName(st.Uid)
			}
		}
		out = append(out, p)
	}
	s.procPrev, s.procPrevAt = cur, now
	sort.Slice(out, func(i, j int) bool {
		if out[i].CPUPct != out[j].CPUPct {
			return out[i].CPUPct > out[j].CPUPct
		}
		return out[i].RSSMB > out[j].RSSMB
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// OOMKills is the kernel's count of processes killed for lack of memory
// since boot (/proc/vmstat oom_kill).
func OOMKills() (uint64, bool) {
	for _, l := range strings.Split(readFile("/proc/vmstat"), "\n") {
		if v, ok := strings.CutPrefix(l, "oom_kill "); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}

// ClockSynced reports whether the kernel clock is kept in sync (by NTP or
// chrony): the same flag timedatectl shows as "System clock synchronized".
func ClockSynced() (synced, known bool) {
	var tx unix.Timex
	if _, err := unix.Adjtimex(&tx); err != nil {
		return false, false
	}
	return tx.Status&unix.STA_UNSYNC == 0, true
}

// StepClock moves the system clock by d (root only).
func StepClock(d time.Duration) error {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_REALTIME, &ts); err != nil {
		return err
	}
	ts = unix.NsecToTimespec(ts.Nano() + d.Nanoseconds())
	return unix.ClockSettime(unix.CLOCK_REALTIME, &ts)
}

// FreeBytes is the space an unprivileged write could still use on the
// file system holding path (-1 when unknown).
func FreeBytes(path string) int64 {
	_, _, avail, _, _, ok := statfs(path)
	if !ok {
		return -1
	}
	return int64(avail)
}
