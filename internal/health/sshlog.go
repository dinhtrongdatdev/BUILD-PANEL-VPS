package health

import (
	"net/netip"
	"regexp"
)

// SSHEvent is one line of the SSH server's log that says how a connection
// went. Port is the client's source port: together with the address it
// identifies one connection, so a connection is counted once however many
// lines it logs.
type SSHEvent struct {
	Addr netip.Addr
	Port string
	User string
	OK   bool
}

const ipPat = `([0-9A-Fa-f.:]{3,45})`

var (
	reSSHOK = regexp.MustCompile(`^Accepted (?:password|publickey|keyboard-interactive/pam|hostbased|gssapi-with-mic) for (\S{1,64}) from ` + ipPat + ` port ([0-9]{1,5})`)
	// Each pattern captures user (possibly empty), address, port.
	reSSHFail = []*regexp.Regexp{
		regexp.MustCompile(`^Failed (?:password|publickey|keyboard-interactive/pam|none) for (?:invalid user )?(\S{0,64}) from ` + ipPat + ` port ([0-9]{1,5})`),
		regexp.MustCompile(`^Invalid user (\S{0,64}) from ` + ipPat + ` port ([0-9]{1,5})`),
		regexp.MustCompile(`^(?:Connection closed|Disconnected) by (?:authenticating|invalid) user (\S{0,64}) ` + ipPat + ` port ([0-9]{1,5}) \[preauth\]`),
		regexp.MustCompile(`^(?:error: )?maximum authentication attempts exceeded for (?:invalid user )?(\S{0,64}) from ` + ipPat + ` port ([0-9]{1,5})`),
		regexp.MustCompile(`^User (\S{0,64}) from ` + ipPat + ` not allowed because`),
	}
)

// ParseSSH reads one message of sshd (or sshd-session, sshd-auth).
func ParseSSH(msg string) (SSHEvent, bool) {
	if m := reSSHOK.FindStringSubmatch(msg); m != nil {
		if a, err := netip.ParseAddr(m[2]); err == nil {
			return SSHEvent{Addr: a.Unmap(), Port: m[3], User: m[1], OK: true}, true
		}
		return SSHEvent{}, false
	}
	for _, re := range reSSHFail {
		m := re.FindStringSubmatch(msg)
		if m == nil {
			continue
		}
		a, err := netip.ParseAddr(m[2])
		if err != nil {
			return SSHEvent{}, false
		}
		port := ""
		if len(m) > 3 {
			port = m[3]
		}
		return SSHEvent{Addr: a.Unmap(), Port: port, User: m[1]}, true
	}
	return SSHEvent{}, false
}
