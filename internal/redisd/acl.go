package redisd

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"
)

// User is a Redis ACL user for one project. It sees only keys and pub/sub
// channels that start with Prefix, and cannot run administration or
// dangerous commands (FLUSHALL, KEYS, CONFIG, DEBUG, MONITOR, SHUTDOWN…),
// so a project that is broken into cannot read or wipe the others' data.
type User struct {
	Name     string `json:"name"`
	Prefix   string `json:"prefix"`
	Password string `json:"password"`
	Created  int64  `json:"created"`
}

var (
	reUserName     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	rePrefix       = regexp.MustCompile(`^[A-Za-z0-9:_.\-]{1,64}$`)
	reUserPassword = regexp.MustCompile(`^[A-Za-z0-9]{24,128}$`)
)

// Validate checks a user before it reaches Redis's configuration.
func (u User) Validate() error {
	switch {
	case !reUserName.MatchString(u.Name) || u.Name == "default":
		return errors.New("tên user Redis không hợp lệ")
	case !rePrefix.MatchString(u.Prefix):
		return errors.New("tiền tố khóa chỉ gồm chữ, số và : _ . - (tối đa 64 ký tự)")
	case !reUserPassword.MatchString(u.Password):
		return errors.New("mật khẩu user Redis không hợp lệ")
	}
	return nil
}

func passwordHash(pw string) string {
	h := sha256.Sum256([]byte(pw))
	return hex.EncodeToString(h[:])
}

// aclRules are the user's permissions, as ACL SETUSER takes them (and as a
// `user` line in the configuration). The password is given as its SHA-256,
// so the configuration file never holds it.
func (u User) aclRules() []string {
	return []string{"on", "#" + passwordHash(u.Password), "~" + u.Prefix + "*", "&" + u.Prefix + "*",
		"+@all", "-@admin", "-@dangerous", "+info"}
}

func renderUsers(users []User) string {
	var b strings.Builder
	for _, u := range users {
		if u.Validate() != nil {
			continue
		}
		fmt.Fprintf(&b, "user %s %s\n", u.Name, strings.Join(u.aclRules(), " "))
	}
	return b.String()
}

// do sends one command as the default user and returns the first line of
// the reply.
func (m *Manager) do(s Settings, args ...string) (string, error) {
	c, err := net.DialTimeout("tcp", Addr, 2*time.Second)
	if err != nil {
		return "", err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	r := bufio.NewReader(c)
	send := func(a ...string) (string, error) {
		var b strings.Builder
		fmt.Fprintf(&b, "*%d\r\n", len(a))
		for _, x := range a {
			fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(x), x)
		}
		if _, err := c.Write([]byte(b.String())); err != nil {
			return "", err
		}
		line, err := r.ReadString('\n')
		return strings.TrimSpace(line), err
	}
	if s.PasswordEnabled {
		if line, err := send("AUTH", s.Password); err != nil || !strings.HasPrefix(line, "+OK") {
			return "", errors.New("Redis từ chối mật khẩu của panel")
		}
	}
	line, err := send(args...)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(line, "-") {
		return "", errors.New(strings.TrimPrefix(line, "-"))
	}
	return line, nil
}

// ApplyUsers writes the users into the panel's configuration file (so they
// survive a restart) and sets them in the running Redis without
// restarting it. Users no longer in s are deleted.
func (m *Manager) ApplyUsers(ctx context.Context, s Settings, removed []string) error {
	f, _, ok := m.detect(ctx)
	if !ok {
		return errors.New("Redis chưa được cài")
	}
	if err := m.writeSecret(ctx, f, f.panelFile(), Render(s)); err != nil {
		return err
	}
	for _, u := range s.Users {
		if err := u.Validate(); err != nil {
			return err
		}
		if _, err := m.do(s, append([]string{"ACL", "SETUSER", u.Name, "reset"}, u.aclRules()...)...); err != nil {
			return fmt.Errorf("Redis không nhận user %s: %w", u.Name, err)
		}
	}
	for _, name := range removed {
		if reUserName.MatchString(name) && name != "default" {
			_, _ = m.do(s, "ACL", "DELUSER", name)
		}
	}
	return nil
}

// URL is how a project connects as u.
func (u User) URL() string {
	return "redis://" + u.Name + ":" + u.Password + "@" + Addr + "/0"
}
