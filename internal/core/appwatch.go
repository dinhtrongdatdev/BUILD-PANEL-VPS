package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/netip"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"vpanel/internal/goapp"
	"vpanel/internal/health"
	"vpanel/internal/procwatch"
	"vpanel/internal/pyrt"
	"vpanel/internal/rpc"
)

// Signs that a Go project has been taken over: its program file changed
// behind the panel's back, other programs or ports inside it, connections
// to mining pools or to very many machines, CPU pinned at its limit.

type binRecord struct {
	Hash  string `json:"hash"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

func binKey(name string) string { return "project.bin." + name }

func hashFile(p string) (binRecord, error) {
	f, err := os.Open(p)
	if err != nil {
		return binRecord{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return binRecord{}, err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return binRecord{}, err
	}
	return binRecord{Hash: hex.EncodeToString(h.Sum(nil)), Size: fi.Size(), MTime: fi.ModTime().UnixNano()}, nil
}

// recordBinary remembers a project's program file as the administrator
// started it from the panel.
func (c *Core) recordBinary(ctx context.Context, s rpc.ProjectSettings) {
	if c.dev || s.Runtime != goapp.RuntimeGo {
		return
	}
	if rec, err := hashFile(c.apps.ExecPath(s.Exec)); err == nil {
		_ = c.db.SetSettingJSON(ctx, binKey(s.Name), rec)
	}
}

// binaryChanged compares the program file with what was recorded (a file
// with the same size and time is not hashed again). The first look records
// it. "" = it is the same; else the start of the new file's hash.
func (c *Core) binaryChanged(ctx context.Context, s rpc.ProjectSettings) string {
	if s.Runtime != goapp.RuntimeGo {
		return "" // its code is read-only while it runs
	}
	var rec binRecord
	found, _ := c.db.SettingJSON(ctx, binKey(s.Name), &rec)
	p := c.apps.ExecPath(s.Exec)
	fi, err := os.Stat(p)
	if err != nil {
		return "" // no program file: the unit check reports it
	}
	if !found {
		c.recordBinary(ctx, s)
		return ""
	}
	if fi.Size() == rec.Size && fi.ModTime().UnixNano() == rec.MTime {
		return ""
	}
	now, err := hashFile(p)
	if err != nil {
		return ""
	}
	if now.Hash == rec.Hash { // touched, not changed
		_ = c.db.SetSettingJSON(ctx, binKey(s.Name), now)
		return ""
	}
	return now.Hash[:16]
}

// ownProgram tells whether a program file is the project's own: its Go
// program, or the Python or Node.js it runs on (their workers too).
func (c *Core) ownProgram(s rpc.ProjectSettings) func(exe string) bool {
	switch s.Runtime {
	case goapp.RuntimePython:
		return func(exe string) bool { return strings.HasPrefix(exe, pyrt.PythonDir+"/") }
	case goapp.RuntimeNode:
		// A typed command, like a script of package.json (sh, then node),
		// may run anything installed on the server or built in the
		// project's folder. None of that can be written while the app
		// runs; a program in a folder it may write, or in /tmp, was put
		// there by the app.
		dir := c.apps.ExecPath(s.Dir)
		return func(exe string) bool {
			for _, w := range s.Writable {
				if goapp.Contains(dir+"/"+w, exe) {
					return false
				}
			}
			return goapp.Contains(dir, exe) || strings.HasPrefix(exe, "/usr/") || strings.HasPrefix(exe, "/opt/")
		}
	}
	prog := c.apps.ExecPath(s.Exec)
	return func(exe string) bool { return exe == prog }
}

// sumStates adds up a number systemd has for each of the units. The first
// must have it: a copy that is down counts as nothing.
func sumStates(states map[string]map[string]string, units []string, key string) (int64, bool) {
	var sum int64
	for i, u := range units {
		n, err := strconv.ParseInt(states[u][key], 10, 64) // "not set" is 2^64-1: out of range
		if err != nil || n < 0 || n >= 1<<60 {
			if i == 0 {
				return 0, false
			}
			continue
		}
		sum += n
	}
	return sum, true
}

// watchApps looks at every project once.
func (c *Core) watchApps(ctx context.Context, now time.Time, states map[string]map[string]string, cores int) []health.AppWatch {
	all, err := c.allProjects(ctx)
	if err != nil || len(all) == 0 {
		return nil
	}
	socks := procwatch.Sockets()
	m := c.mon
	var out []health.AppWatch
	alive := map[string]bool{}
	for _, p := range all {
		s := p.s
		unit, units := goapp.UnitName(s.Name), goapp.Units(s)
		alive[unit] = true
		a := health.AppWatch{Name: s.Name, BinaryChanged: c.binaryChanged(ctx, s)}
		own := c.ownProgram(s)
		var snap procwatch.Snapshot
		for _, u := range units {
			x := procwatch.Unit(u, socks)
			snap.Procs, snap.Conns = append(snap.Procs, x.Procs...), append(snap.Conns, x.Conns...)
		}
		ownPort := func(p uint16) bool { return slices.Contains(goapp.Ports(s), int(p)) }
		strangers := map[string]bool{}
		for _, pr := range snap.Procs {
			if pr.Exe == "" || own(strings.TrimSuffix(pr.Exe, " (deleted)")) {
				continue
			}
			name := pr.Comm
			if name == "" {
				name = pr.Exe
			}
			strangers[name] = true
		}
		for n := range strangers {
			a.Strangers = append(a.Strangers, n)
		}
		sort.Strings(a.Strangers)
		ports, remotes, mining := map[string]bool{}, map[netip.Addr]bool{}, map[string]bool{}
		for _, cn := range snap.Conns {
			if cn.Listen {
				if !ownPort(cn.Local.Port()) {
					ports[strconv.Itoa(int(cn.Local.Port()))] = true
				}
				continue
			}
			if cn.Remote.Addr().IsLoopback() || ownPort(cn.Local.Port()) {
				continue
			}
			a.Outbound++
			remotes[cn.Remote.Addr()] = true
			if procwatch.MiningPorts[cn.Remote.Port()] {
				mining[cn.Remote.String()] = true
			}
		}
		ownListen := false
		for _, cn := range snap.Conns {
			if cn.Listen && int(cn.Local.Port()) == s.Port {
				ownListen = true
			}
		}
		for p := range ports {
			a.ExtraPorts = append(a.ExtraPorts, p)
		}
		sort.Strings(a.ExtraPorts)
		if !ownListen && len(a.ExtraPorts) > 0 {
			// Not a backdoor: the app picked its own port.
			a.WrongPort, a.ExtraPorts, a.ConfigPort = a.ExtraPorts, nil, s.Port
		}
		for x := range mining {
			a.Mining = append(a.Mining, x)
		}
		sort.Strings(a.Mining)
		a.OutboundIPs = len(remotes)

		// CPU over ten minutes, against what the project may use.
		if n, ok := sumStates(states, units, "CPUUsageNSec"); ok {
			hist := keep(append(m.cpu[unit], tick{now, n}), tickAt, now.Add(-10*time.Minute))
			m.cpu[unit] = hist
			if len(hist) > 1 {
				span := hist[len(hist)-1].t.Sub(hist[0].t)
				used := hist[len(hist)-1].n - hist[0].n
				allowed := float64(max(cores, 1))
				if s.CPUQuotaPct > 0 {
					allowed = min(allowed, float64(s.CPUQuotaPct*len(units))/100)
				}
				if span >= 9*time.Minute && used >= 0 {
					a.CPUPct = 100 * float64(used) / float64(span.Nanoseconds()) / allowed
				}
			}
		}
		res := appRes{cpuPct: -1}
		if h := m.cpu[unit]; len(h) > 1 {
			a, b := h[len(h)-2], h[len(h)-1]
			if d := b.t.Sub(a.t); d > 0 && b.n >= a.n {
				res.cpuPct = 100 * float64(b.n-a.n) / float64(d.Nanoseconds())
			}
		}
		if n, ok := sumStates(states, units, "MemoryCurrent"); ok {
			res.memMB = float64(n) / (1 << 20)
		}
		m.mu.Lock() // read by the traffic page
		m.appRes[s.Name] = res
		m.mu.Unlock()
		out = append(out, a)
	}
	m.mu.Lock()
	for k := range m.appRes {
		if !alive[goapp.UnitName(k)] {
			delete(m.appRes, k)
		}
	}
	m.mu.Unlock()
	for k := range m.cpu {
		if !alive[k] {
			delete(m.cpu, k)
		}
	}
	return out
}
