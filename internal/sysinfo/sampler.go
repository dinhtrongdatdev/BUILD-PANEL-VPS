package sysinfo

import (
	"context"
	"math"
	"sync"
	"time"
)

// raw is one reading of the kernel's monotonically increasing counters plus
// the instantaneous gauges.
type raw struct {
	cpuTotal, cpuIdle uint64
	memTotalKB        uint64
	memAvailKB        uint64
	memCachedKB       uint64
	swapTotalKB       uint64
	swapFreeKB        uint64
	load1, load5      float64
	load15            float64
	rx, tx            uint64
	rd, wr            uint64
	uptime            float64
}

// point is one stored history sample.
type point struct {
	t                     int64
	cpu, mem, load        float64
	rx, tx, dread, dwrite float64
}

const (
	// Step is the sampling interval.
	Step = 5 * time.Second
	// historyLen keeps one hour at Step resolution, in memory only.
	historyLen = 720
)

// Sampler reads the counters on a fixed interval, turns them into rates and
// keeps a short ring of history. It costs a handful of small file reads per
// tick and no per-process work.
type Sampler struct {
	mu       sync.RWMutex
	prev     raw
	prevAt   time.Time
	havePrev bool
	cur      raw
	rates    point
	ring     [historyLen]point
	n, head  int
	host     Host

	procMu     sync.Mutex
	procPrev   map[int]uint64
	procPrevAt time.Time

	heavyMu    sync.Mutex
	heavyAt    time.Time
	heavyDisks []Disk
	heavyProcs []Proc
}

func NewSampler() *Sampler {
	return &Sampler{procPrev: map[int]uint64{}}
}

// Run samples until ctx is cancelled.
func (s *Sampler) Run(ctx context.Context) {
	s.mu.Lock()
	s.host = readHost()
	s.mu.Unlock()
	s.tick(time.Now())
	t := time.NewTicker(Step)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			s.tick(now)
		}
	}
}

func rate(cur, prev uint64, dt float64) float64 {
	if cur < prev || dt <= 0 { // counter reset (interface re-created, reboot)
		return 0
	}
	return float64(cur-prev) / dt
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func (s *Sampler) tick(now time.Time) {
	r, err := readRaw()
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := point{t: now.Unix(), load: r.load1}
	if r.memTotalKB > 0 {
		p.mem = round1(100 * float64(r.memTotalKB-min(r.memAvailKB, r.memTotalKB)) / float64(r.memTotalKB))
	}
	if s.havePrev {
		dt := now.Sub(s.prevAt).Seconds()
		if dTotal := r.cpuTotal - s.prev.cpuTotal; r.cpuTotal > s.prev.cpuTotal && r.cpuIdle >= s.prev.cpuIdle {
			busy := float64(dTotal) - float64(r.cpuIdle-s.prev.cpuIdle)
			p.cpu = round1(math.Max(0, math.Min(100, 100*busy/float64(dTotal))))
		}
		p.rx = math.Round(rate(r.rx, s.prev.rx, dt))
		p.tx = math.Round(rate(r.tx, s.prev.tx, dt))
		p.dread = math.Round(rate(r.rd, s.prev.rd, dt))
		p.dwrite = math.Round(rate(r.wr, s.prev.wr, dt))
		s.ring[s.head] = p
		s.head = (s.head + 1) % historyLen
		if s.n < historyLen {
			s.n++
		}
	}
	s.prev, s.prevAt, s.havePrev = r, now, true
	s.cur, s.rates = r, p
}

// Overview returns the current state. Disks and the process list are read on
// demand, so they cost nothing while nobody is looking at the dashboard.
func (s *Sampler) Overview(services []Service) Overview {
	s.mu.RLock()
	r, p, host := s.cur, s.rates, s.host
	s.mu.RUnlock()

	const kb = 1024
	mem := Mem{
		TotalMB:     int64(r.memTotalKB / kb),
		AvailableMB: int64(r.memAvailKB / kb),
		CachedMB:    int64(r.memCachedKB / kb),
		SwapTotalMB: int64(r.swapTotalKB / kb),
		SwapUsedMB:  int64((r.swapTotalKB - min(r.swapFreeKB, r.swapTotalKB)) / kb),
		UsedPct:     p.mem,
	}
	mem.UsedMB = mem.TotalMB - mem.AvailableMB
	host.BootTime = time.Now().Unix() - int64(r.uptime)

	disks, procs := s.heavy()
	if services == nil {
		services = []Service{}
	}
	return Overview{
		Time:      time.Now().Unix(),
		UptimeSec: int64(r.uptime),
		Host:      host,
		CPU:       CPU{UsagePct: p.cpu, Load1: r.load1, Load5: r.load5, Load15: r.load15},
		Mem:       mem,
		Disks:     disks,
		Net:       Net{RxBps: p.rx, TxBps: p.tx, RxBytes: r.rx, TxBytes: r.tx},
		DiskIO:    DiskIO{ReadBps: p.dread, WriteBps: p.dwrite},
		Procs:     procs,
		Services:  services,
	}
}

// heavyTTL is how long the disk and process lists are reused.
const heavyTTL = 2 * time.Second

// heavy returns the disk and process lists. They are the only parts of an
// overview that cost real work (a statfs per mount, a walk of /proc), so one
// reading is shared by every request in the next couple of seconds: several
// open dashboards or tabs cost the same as one. The slices are read-only.
func (s *Sampler) heavy() ([]Disk, []Proc) {
	s.heavyMu.Lock()
	defer s.heavyMu.Unlock()
	if s.heavyDisks != nil && time.Since(s.heavyAt) < heavyTTL {
		return s.heavyDisks, s.heavyProcs
	}
	disks := readDisks()
	if disks == nil {
		disks = []Disk{}
	}
	procs := s.topProcs(8)
	if procs == nil {
		procs = []Proc{}
	}
	s.heavyDisks, s.heavyProcs, s.heavyAt = disks, procs, time.Now()
	return disks, procs
}

// History returns the ring, oldest first.
func (s *Sampler) History() History {
	s.mu.RLock()
	defer s.mu.RUnlock()
	h := History{
		StepSec:   int(Step / time.Second),
		T:         make([]int64, 0, s.n),
		CPU:       make([]float64, 0, s.n),
		Mem:       make([]float64, 0, s.n),
		Load:      make([]float64, 0, s.n),
		Rx:        make([]float64, 0, s.n),
		Tx:        make([]float64, 0, s.n),
		DiskRead:  make([]float64, 0, s.n),
		DiskWrite: make([]float64, 0, s.n),
	}
	start := (s.head - s.n + historyLen) % historyLen
	for i := 0; i < s.n; i++ {
		p := s.ring[(start+i)%historyLen]
		h.T = append(h.T, p.t)
		h.CPU = append(h.CPU, p.cpu)
		h.Mem = append(h.Mem, p.mem)
		h.Load = append(h.Load, p.load)
		h.Rx = append(h.Rx, p.rx)
		h.Tx = append(h.Tx, p.tx)
		h.DiskRead = append(h.DiskRead, p.dread)
		h.DiskWrite = append(h.DiskWrite, p.dwrite)
	}
	return h
}

// HardwareFacts is what the tuner needs to know about the machine.
type HardwareFacts struct {
	Cores       int
	MemTotalMB  int
	SwapTotalMB int
	DiskTotalGB int
	DiskFreeGB  int
	Rotational  bool
}

// Avg is the mean of the samples over a recent period.
type Avg struct {
	CPU, Mem, Load        float64
	Rx, Tx, DRead, DWrite float64
	N                     int
}

// Average returns the mean of the samples taken in the last d.
func (s *Sampler) Average(d time.Duration) Avg {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var a Avg
	from := time.Now().Add(-d).Unix()
	start := (s.head - s.n + historyLen) % historyLen
	for i := 0; i < s.n; i++ {
		p := s.ring[(start+i)%historyLen]
		if p.t < from {
			continue
		}
		a.CPU += p.cpu
		a.Mem += p.mem
		a.Load += p.load
		a.Rx += p.rx
		a.Tx += p.tx
		a.DRead += p.dread
		a.DWrite += p.dwrite
		a.N++
	}
	if a.N > 0 {
		n := float64(a.N)
		a.CPU, a.Mem, a.Load = round1(a.CPU/n), round1(a.Mem/n), math.Round(a.Load/n*100)/100
		a.Rx, a.Tx, a.DRead, a.DWrite = math.Round(a.Rx/n), math.Round(a.Tx/n), math.Round(a.DRead/n), math.Round(a.DWrite/n)
	}
	return a
}

// Disks returns the mounted filesystems (shared with the overview).
func (s *Sampler) Disks() []Disk {
	d, _ := s.heavy()
	return d
}
