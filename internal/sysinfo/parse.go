package sysinfo

import (
	"regexp"
	"strconv"
	"strings"
)

// The parsers below take file contents, not paths, so they can be tested on
// any platform with captured /proc samples.

// parseCPUStat reads the aggregate "cpu" line of /proc/stat and returns total
// and idle jiffies (idle includes iowait).
func parseCPUStat(content string) (total, idle uint64, ok bool) {
	for _, line := range strings.Split(content, "\n") {
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		f := strings.Fields(line)[1:]
		if len(f) < 4 {
			return 0, 0, false
		}
		// user nice system idle iowait irq softirq steal [guest guest_nice]
		// guest time is already counted inside user, so stop at steal.
		for i, s := range f {
			if i >= 8 {
				break
			}
			v, err := strconv.ParseUint(s, 10, 64)
			if err != nil {
				return 0, 0, false
			}
			total += v
			if i == 3 || i == 4 {
				idle += v
			}
		}
		return total, idle, true
	}
	return 0, 0, false
}

// parseMeminfo returns /proc/meminfo as a map of kB values.
func parseMeminfo(content string) map[string]uint64 {
	m := map[string]uint64{}
	for _, line := range strings.Split(content, "\n") {
		k, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) == 0 {
			continue
		}
		if v, err := strconv.ParseUint(f[0], 10, 64); err == nil {
			m[k] = v
		}
	}
	return m
}

func parseLoadavg(content string) (l1, l5, l15 float64) {
	f := strings.Fields(content)
	if len(f) < 3 {
		return
	}
	l1, _ = strconv.ParseFloat(f[0], 64)
	l5, _ = strconv.ParseFloat(f[1], 64)
	l15, _ = strconv.ParseFloat(f[2], 64)
	return
}

func parseUptime(content string) float64 {
	f := strings.Fields(content)
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

// virtualIface reports interfaces that would double count traffic or are not
// the VPS's own uplink.
func virtualIface(name string) bool {
	if name == "lo" {
		return true
	}
	for _, p := range []string{"veth", "docker", "br-", "virbr", "cni", "flannel", "cali"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// parseNetDev sums received and transmitted bytes over real interfaces.
func parseNetDev(content string) (rx, tx uint64) {
	for _, line := range strings.Split(content, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if virtualIface(name) {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 16 {
			continue
		}
		r, err1 := strconv.ParseUint(f[0], 10, 64)
		t, err2 := strconv.ParseUint(f[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		rx += r
		tx += t
	}
	return
}

var reWholeDisk = regexp.MustCompile(`^(sd[a-z]+|vd[a-z]+|xvd[a-z]+|hd[a-z]+|nvme\d+n\d+|mmcblk\d+)$`)

// parseDiskstats sums bytes read and written over whole disks (partitions
// are skipped so nothing is counted twice).
func parseDiskstats(content string) (read, written uint64) {
	for _, line := range strings.Split(content, "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || !reWholeDisk.MatchString(f[2]) {
			continue
		}
		rs, err1 := strconv.ParseUint(f[5], 10, 64)
		ws, err2 := strconv.ParseUint(f[9], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		read += rs * 512
		written += ws * 512
	}
	return
}

// parseCPUInfo returns the CPU model string and the number of logical CPUs.
func parseCPUInfo(content string) (model string, cores int) {
	for _, line := range strings.Split(content, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "processor":
			cores++
		case "model name":
			if model == "" {
				model = v
			}
		case "Model", "Hardware":
			if model == "" {
				model = v
			}
		}
	}
	return
}

// parseOSRelease returns PRETTY_NAME from /etc/os-release.
func parseOSRelease(content string) string {
	for _, line := range strings.Split(content, "\n") {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}

// parseOSVersion returns ID and VERSION_ID from /etc/os-release.
func parseOSVersion(content string) (id, version string) {
	for _, line := range strings.Split(content, "\n") {
		if v, ok := strings.CutPrefix(line, "ID="); ok {
			id = strings.Trim(strings.TrimSpace(v), `"'`)
		}
		if v, ok := strings.CutPrefix(line, "VERSION_ID="); ok {
			version = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return
}

type mount struct{ device, point, fs string }

var realFS = map[string]bool{
	"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true,
	"zfs": true, "f2fs": true, "vfat": true,
}

// parseMounts lists mounted block filesystems, one entry per device.
func parseMounts(content string) []mount {
	var out []mount
	seen := map[string]bool{}
	for _, line := range strings.Split(content, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || !realFS[f[2]] || seen[f[0]] {
			continue
		}
		// Skip the EFI system partition and snap/loop noise.
		if strings.HasPrefix(f[1], "/boot/efi") || strings.HasPrefix(f[0], "/dev/loop") {
			continue
		}
		seen[f[0]] = true
		out = append(out, mount{device: f[0], point: unescapeMount(f[1]), fs: f[2]})
	}
	return out
}

// unescapeMount decodes the octal escapes /proc/mounts uses for spaces etc.
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// parsePidStat reads /proc/<pid>/stat. The command name is wrapped in
// parentheses and may itself contain spaces or parentheses, so split on the
// last ')'.
func parsePidStat(content string) (comm string, cpuTicks uint64, rssPages int64, ok bool) {
	open := strings.IndexByte(content, '(')
	end := strings.LastIndexByte(content, ')')
	if open < 0 || end < open {
		return "", 0, 0, false
	}
	comm = content[open+1 : end]
	f := strings.Fields(content[end+1:])
	// f[0] is field 3 (state); utime=14, stime=15, rss=24.
	if len(f) < 22 {
		return "", 0, 0, false
	}
	ut, err1 := strconv.ParseUint(f[11], 10, 64)
	st, err2 := strconv.ParseUint(f[12], 10, 64)
	rss, err3 := strconv.ParseInt(f[21], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return "", 0, 0, false
	}
	return comm, ut + st, rss, true
}
