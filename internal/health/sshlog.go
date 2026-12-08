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

// A login name is whatever the client sent: sshd prints it as it came, with
// spaces. So a client can ask to sign in as "x from 192.0.2.1 port 1", and
// sshd then logs "Invalid user x from 192.0.2.1 port 1 from <its address>
// port <its port>". Read loosely, that line blames 192.0.2.1, and ten of them
// would have the guard ban an address of the sender's choosing on every
// port.
//
// Hence every pattern below is anchored at both ends and takes the name
// greedily: the address and port it reads are the last ones on the line,
// which are the ones sshd appended itself. Only names of accounts that exist
// (Accepted, "User … not allowed") are matched without spaces.
const (
	// what follows the port on a line of the authentication log
	authTail = ` ssh2(?: \[preauth\]|: .*)?$`
	maxUser  = 64
)

var (
	reSSHOK = regexp.MustCompile(`^Accepted (?:password|publickey|keyboard-interactive/pam|hostbased|gssapi-with-mic) for (\S{1,64}) from ` + ipPat + ` port ([0-9]{1,5})` + authTail)
	// Each pattern captures user (possibly empty), address, port.
	reSSHFail = []*regexp.Regexp{
		regexp.MustCompile(`^Failed (?:password|publickey|keyboard-interactive/pam|none) for (?:invalid user )?(.*) from ` + ipPat + ` port ([0-9]{1,5})` + authTail),
		regexp.MustCompile(`^Invalid user (.*) from ` + ipPat + ` port ([0-9]{1,5})$`),
		regexp.MustCompile(`^(?:Connection closed|Disconnected) by (?:authenticating|invalid) user (.*) ` + ipPat + ` port ([0-9]{1,5}) \[preauth\]$`),
		regexp.MustCompile(`^(?:error: )?maximum authentication attempts exceeded for (?:invalid user )?(.*) from ` + ipPat + ` port ([0-9]{1,5})` + authTail),
		regexp.MustCompile(`^User (\S{1,64}) from ` + ipPat + ` not allowed because `),
	}
)

// clipUser bounds a login name taken from the log (it is only shown).
func clipUser(s string) string {
	if len(s) <= maxUser {
		return s
	}
	n := maxUser
	for n > 0 && s[n]&0xC0 == 0x80 { // not in the middle of a UTF-8 sequence
		n--
	}
	return s[:n]
}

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
		return SSHEvent{Addr: a.Unmap(), Port: port, User: clipUser(m[1])}, true
	}
	return SSHEvent{}, false
}
