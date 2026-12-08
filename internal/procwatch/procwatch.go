// Package procwatch looks at what a systemd service is doing right now:
// which programs run in its cgroup, which ports they listen on, and where
// they are connected. The health monitor uses it to spot a Go project that
// has been taken over (a shell or a miner started from it, a backdoor port,
// a burst of outgoing connections).
package procwatch

import (
	"bufio"
	"encoding/hex"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Proc is one process of the service.
type Proc struct {
	PID  int
	Exe  string // the program file ("(deleted)" suffix when replaced)
	Comm string
}

// Conn is one TCP socket.
type Conn struct {
	Local  netip.AddrPort
	Remote netip.AddrPort
	Listen bool
}

// Snapshot is a service's processes and their sockets.
type Snapshot struct {
	Procs []Proc
	Conns []Conn
}

// cgroupDir is where systemd puts a system service's processes (cgroup v2).
func cgroupDir(unit string) string { return filepath.Join(systemSlice(), unit) }

// systemSlice is the system.slice directory the panel's own service runs
// in. It is /sys/fs/cgroup/system.slice on a plain machine, but deeper when
// the machine is itself a container sharing its host's cgroup tree (some
// LXC-based VPS, a test container).
var systemSlice = sync.OnceValue(func() string {
	if b, err := os.ReadFile("/proc/self/cgroup"); err == nil {
		return sliceFrom(string(b))
	}
	return "/sys/fs/cgroup/system.slice"
})

// sliceFrom reads the system.slice directory out of /proc/self/cgroup.
func sliceFrom(selfCgroup string) string {
	for _, l := range strings.Split(strings.TrimSpace(selfCgroup), "\n") {
		if v, ok := strings.CutPrefix(l, "0::"); ok {
			if i := strings.LastIndex(v, "/system.slice/"); i >= 0 {
				return filepath.Join("/sys/fs/cgroup", v[:i], "system.slice")
			}
		}
	}
	return "/sys/fs/cgroup/system.slice"
}

// Unit reads a service's processes and sockets. A service that is not
// running gives an empty snapshot.
func Unit(unit string, socks map[uint64]Conn) Snapshot {
	var s Snapshot
	b, err := os.ReadFile(filepath.Join(cgroupDir(unit), "cgroup.procs"))
	if err != nil {
		return s
	}
	seen := map[uint64]bool{}
	for _, f := range strings.Fields(string(b)) {
		pid, err := strconv.Atoi(f)
		if err != nil {
			continue
		}
		p := Proc{PID: pid}
		p.Exe, _ = os.Readlink("/proc/" + f + "/exe")
		if c, err := os.ReadFile("/proc/" + f + "/comm"); err == nil {
			p.Comm = strings.TrimSpace(string(c))
		}
		s.Procs = append(s.Procs, p)
		fds, err := os.ReadDir("/proc/" + f + "/fd")
		if err != nil {
			continue
		}
		for _, fd := range fds {
			l, err := os.Readlink("/proc/" + f + "/fd/" + fd.Name())
			if err != nil || !strings.HasPrefix(l, "socket:[") {
				continue
			}
			ino, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(l, "socket:["), "]"), 10, 64)
			if err != nil || seen[ino] {
				continue
			}
			seen[ino] = true
			if c, ok := socks[ino]; ok {
				s.Conns = append(s.Conns, c)
			}
		}
	}
	return s
}

// Sockets reads every TCP socket of the machine, by inode.
func Sockets() map[uint64]Conn {
	out := map[uint64]Conn{}
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		fh, err := os.Open(f)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(fh)
		sc.Scan() // header
		for sc.Scan() {
			if c, ino, ok := parseLine(sc.Text()); ok {
				out[ino] = c
			}
		}
		fh.Close()
	}
	return out
}

// parseLine reads one line of /proc/net/tcp(6):
// "sl local_address rem_address st tx_queue:rx_queue tr:tm->when retrnsmt uid timeout inode".
func parseLine(l string) (Conn, uint64, bool) {
	f := strings.Fields(l)
	if len(f) < 10 {
		return Conn{}, 0, false
	}
	local, ok1 := parseAddr(f[1])
	remote, ok2 := parseAddr(f[2])
	st, err := strconv.ParseUint(f[3], 16, 8)
	ino, err2 := strconv.ParseUint(f[9], 10, 64)
	if !ok1 || !ok2 || err != nil || err2 != nil || ino == 0 {
		return Conn{}, 0, false
	}
	switch st {
	case 0x0A: // LISTEN
		return Conn{Local: local, Remote: remote, Listen: true}, ino, true
	case 0x01: // ESTABLISHED
		return Conn{Local: local, Remote: remote}, ino, true
	}
	return Conn{}, 0, false
}

// parseAddr reads "0100007F:1F90" (IPv4) or a 32-hex-digit IPv6 address,
// both in the kernel's byte order (32-bit words, little endian here).
func parseAddr(s string) (netip.AddrPort, bool) {
	a, p, ok := strings.Cut(s, ":")
	if !ok {
		return netip.AddrPort{}, false
	}
	port, err := strconv.ParseUint(p, 16, 16)
	if err != nil {
		return netip.AddrPort{}, false
	}
	raw, err := hex.DecodeString(a)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return netip.AddrPort{}, false
	}
	for i := 0; i+4 <= len(raw); i += 4 {
		raw[i], raw[i+1], raw[i+2], raw[i+3] = raw[i+3], raw[i+2], raw[i+1], raw[i]
	}
	var ip netip.Addr
	if len(raw) == 4 {
		ip = netip.AddrFrom4([4]byte(raw))
	} else {
		ip = netip.AddrFrom16([16]byte(raw)).Unmap()
	}
	return netip.AddrPortFrom(ip, uint16(port)), true
}

// MiningPorts are ports mining pools commonly use (stratum).
var MiningPorts = map[uint16]bool{3333: true, 4444: true, 5555: true, 7777: true, 8888: true, 9999: true, 14433: true, 14444: true, 45700: true}

// Holder is a process listening on a port.
type Holder struct {
	PID  int
	Exe  string
	Comm string
	UID  int
	// Unit is the systemd unit or scope it runs in ("ssh.service",
	// "session-4.scope" for a program started from an SSH login).
	Unit string
	// Cwd is its working directory.
	Cwd string
}

// Holders lists the processes listening on a TCP port.
func Holders(port uint16, socks map[uint64]Conn) []Holder {
	want := map[uint64]bool{}
	for ino, c := range socks {
		if c.Listen && c.Local.Port() == port {
			want[ino] = true
		}
	}
	if len(want) == 0 {
		return nil
	}
	var out []Holder
	procs, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	for _, p := range procs {
		pid, err := strconv.Atoi(p.Name())
		if err != nil {
			continue
		}
		fds, err := os.ReadDir("/proc/" + p.Name() + "/fd")
		if err != nil {
			continue
		}
		for _, fd := range fds {
			l, err := os.Readlink("/proc/" + p.Name() + "/fd/" + fd.Name())
			if err != nil || !strings.HasPrefix(l, "socket:[") {
				continue
			}
			ino, _ := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(l, "socket:["), "]"), 10, 64)
			if !want[ino] {
				continue
			}
			h := Holder{PID: pid, UID: -1}
			h.Exe, _ = os.Readlink("/proc/" + p.Name() + "/exe")
			if c, err := os.ReadFile("/proc/" + p.Name() + "/comm"); err == nil {
				h.Comm = strings.TrimSpace(string(c))
			}
			h.UID = procUID(p.Name())
			h.Unit = procUnit(p.Name())
			h.Cwd, _ = os.Readlink("/proc/" + p.Name() + "/cwd")
			out = append(out, h)
			break
		}
	}
	return out
}

func procUID(pid string) int {
	b, err := os.ReadFile("/proc/" + pid + "/status")
	if err != nil {
		return -1
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "Uid:"); ok {
			if f := strings.Fields(v); len(f) > 0 {
				n, err := strconv.Atoi(f[0])
				if err == nil {
					return n
				}
			}
		}
	}
	return -1
}

// procUnit is the last element of the process's cgroup path.
func procUnit(pid string) string {
	b, err := os.ReadFile("/proc/" + pid + "/cgroup")
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if v, ok := strings.CutPrefix(l, "0::"); ok {
			return filepath.Base(v)
		}
	}
	return ""
}
