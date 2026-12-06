package setup

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	rePortDirective = regexp.MustCompile(`(?mi)^[ \t]*Port[ \t]+(\d{1,5})\b`)
	reSocketListen  = regexp.MustCompile(`:(\d{1,5}) \(Stream\)`)
)

// portsFromSSHDConfig extracts Port directives from sshd_config text.
func portsFromSSHDConfig(content string) []int {
	var out []int
	for _, m := range rePortDirective.FindAllStringSubmatch(content, -1) {
		if p, err := strconv.Atoi(m[1]); err == nil && p >= 1 && p <= 65535 {
			out = append(out, p)
		}
	}
	return out
}

// portsFromSocketUnit extracts ports from `systemctl show ssh.socket -p Listen`.
func portsFromSocketUnit(content string) []int {
	var out []int
	for _, m := range reSocketListen.FindAllStringSubmatch(content, -1) {
		if p, err := strconv.Atoi(m[1]); err == nil && p >= 1 && p <= 65535 {
			out = append(out, p)
		}
	}
	return out
}

// portsFromSS extracts the local port of every TCP socket owned by sshd from
// `ss -tnpH` output (listening or established). These are ports SSH is
// provably using right now.
func portsFromSS(content string) []int {
	var out []int
	for _, line := range strings.Split(content, "\n") {
		if !strings.Contains(line, `"sshd"`) && !strings.Contains(line, `"sshd-session"`) {
			continue
		}
		f := strings.Fields(line)
		// State Recv-Q Send-Q Local:Port Peer:Port users:(...)
		// (the State column is absent with some filters, so find the first
		// address-looking field instead of assuming an index)
		for _, tok := range f {
			i := strings.LastIndexByte(tok, ':')
			if i <= 0 || i == len(tok)-1 {
				continue
			}
			if p, err := strconv.Atoi(tok[i+1:]); err == nil && p >= 1 && p <= 65535 {
				out = append(out, p)
				break // first address is the local one
			}
		}
	}
	return out
}

// portFromSSHConnection reads the server port out of $SSH_CONNECTION
// ("client_ip client_port server_ip server_port").
func portFromSSHConnection(v string) int {
	f := strings.Fields(v)
	if len(f) != 4 {
		return 0
	}
	p, err := strconv.Atoi(f[3])
	if err != nil || p < 1 || p > 65535 {
		return 0
	}
	return p
}

func uniqPorts(lists ...[]int) []int {
	seen := map[int]bool{}
	var out []int
	for _, l := range lists {
		for _, p := range l {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	sort.Ints(out)
	return out
}
