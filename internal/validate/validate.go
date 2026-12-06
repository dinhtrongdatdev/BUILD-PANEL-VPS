// Package validate holds the strict input checks that every value must pass
// before it is written into a config template or handed to a system command.
package validate

import (
	"errors"
	"net/netip"
	"path"
	"regexp"
	"strings"
)

var (
	reLabel    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	reUsername = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,30}$`)
	reName     = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}[a-z0-9]$`)
	reEntrance = regexp.MustCompile(`^[A-Za-z0-9]{8,32}$`)
)

// Domain accepts a lower-case fully qualified host name (punycode for IDN),
// at least two labels, no wildcard, no trailing dot.
func Domain(s string) error {
	if len(s) == 0 || len(s) > 253 {
		return errors.New("tên miền không hợp lệ")
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return errors.New("tên miền phải có ít nhất hai phần")
	}
	for _, l := range labels {
		if !reLabel.MatchString(l) {
			return errors.New("tên miền không hợp lệ")
		}
	}
	tld := labels[len(labels)-1]
	if strings.Trim(tld, "0123456789") == "" {
		return errors.New("tên miền không hợp lệ")
	}
	return nil
}

// Username accepts a POSIX account name.
func Username(s string) error {
	if !reUsername.MatchString(s) {
		return errors.New("tên user không hợp lệ")
	}
	return nil
}

// Name accepts a project identifier: lower-case letters, digits and dashes,
// 3-32 characters, starting with a letter. It is safe inside file names and
// systemd unit names.
func Name(s string) error {
	if !reName.MatchString(s) || strings.Contains(s, "--") {
		return errors.New("tên chỉ gồm chữ thường, số, dấu gạch ngang (3-32 ký tự)")
	}
	return nil
}

// Entrance accepts the secret path segment of the panel URL.
func Entrance(s string) error {
	if !reEntrance.MatchString(s) {
		return errors.New("đường dẫn bí mật phải gồm 8-32 chữ cái hoặc số")
	}
	return nil
}

// Port accepts 1-65535.
func Port(p int) error {
	if p < 1 || p > 65535 {
		return errors.New("port không hợp lệ")
	}
	return nil
}

// UnprivilegedPort accepts 1024-65535.
func UnprivilegedPort(p int) error {
	if p < 1024 || p > 65535 {
		return errors.New("port phải nằm trong khoảng 1024-65535")
	}
	return nil
}

// IP parses a single address and returns its canonical form.
func IP(s string) (netip.Addr, error) {
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" {
		return netip.Addr{}, errors.New("địa chỉ IP không hợp lệ")
	}
	return a.Unmap(), nil
}

// Prefix parses an address or CIDR block and returns the masked prefix.
func Prefix(s string) (netip.Prefix, error) {
	if !strings.Contains(s, "/") {
		a, err := IP(s)
		if err != nil {
			return netip.Prefix{}, err
		}
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, errors.New("dải IP không hợp lệ")
	}
	return p.Masked(), nil
}

// AbsPath accepts a clean absolute POSIX path with no control characters.
// It returns the cleaned path.
func AbsPath(s string) (string, error) {
	if s == "" || len(s) > 4096 || !strings.HasPrefix(s, "/") {
		return "", errors.New("đường dẫn không hợp lệ")
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("đường dẫn chứa ký tự không hợp lệ")
		}
	}
	c := path.Clean(s)
	if c != s && c+"/" != s {
		return "", errors.New("đường dẫn không hợp lệ")
	}
	return c, nil
}

// Printable reports whether s is free of control characters and within max
// bytes. Use it for free-text values that end up in logs.
func Printable(s string, max int) bool {
	if len(s) > max {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// Clip returns s cut to at most max bytes with control characters replaced,
// for storing untrusted strings (user agents, log excerpts).
func Clip(s string, max int) string {
	if len(s) > max {
		s = s[:max]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == 0xfffd {
			return ' '
		}
		return r
	}, s)
}
