package core

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"vpanel/internal/firewall"
	"vpanel/internal/goapp"
	"vpanel/internal/health"
	"vpanel/internal/validate"
)

// The SSH guard reads the SSH server's log every 20 seconds. An address
// whose connections fail sshMaxFails times within sshWindow is dropped by
// the firewall on every port (the core saw the evidence itself, so the
// narrow panel-only scope does not apply), for longer each time it comes
// back. Addresses the administrator signed in from, over SSH or into the
// panel, in the last 30 days are never banned this way.

const (
	sshWindow   = 10 * time.Minute
	sshMaxFails = 10
)

// sshIdentifiers are the names sshd logs under: sshd on 24.04, and the
// per-connection sshd-session / sshd-auth of OpenSSH 9.8 and later.
var sshIdentifiers = []string{"sshd", "sshd-session", "sshd-auth"}

func (c *Core) sshScan(ctx context.Context) {
	m := c.mon
	m.mu.Lock()
	cursor := m.sshCursor
	m.mu.Unlock()

	// The identifier is a name the writer of a line gives itself: any
	// program on the machine, a hosted project included, can log as "sshd".
	// _UID is filled in by the journal from the writer's credentials and
	// cannot be forged, and sshd logs every line of a connection from its
	// root process (what the unprivileged part has to say is relayed through
	// it, marked [preauth]). So only lines written by root are evidence.
	args := []string{"-o", "json", "--no-pager", "-n", "5000", "_UID=0"}
	for _, id := range sshIdentifiers {
		args = append(args, "-t", id)
	}
	if cursor != "" && goapp.ValidCursor(cursor) {
		args = append(args, "--after-cursor="+cursor)
	} else {
		args = append(args, "--since=-10min")
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := c.run.Run(cctx, "journalctl", args...)
	if err != nil {
		if cursor != "" {
			// The journal was rotated or vacuumed past the cursor.
			m.mu.Lock()
			m.sshCursor = ""
			m.mu.Unlock()
		}
		return
	}
	entries, next := goapp.ParseJournal(res.Stdout)
	now := c.now()

	type batch struct {
		addr  string
		n     int
		users []string
	}
	fails := map[string]*batch{}
	var logins []health.SSHEvent

	m.mu.Lock()
	if next != "" {
		m.sshCursor = next
	}
	for _, e := range entries {
		ev, ok := health.ParseSSH(e.Message)
		if !ok {
			continue
		}
		t := now
		if e.Time > 0 {
			t = time.UnixMilli(e.Time)
		}
		// One connection logs several lines; count it once.
		dk := ev.Addr.String() + "|" + ev.Port
		if ev.Port == "" {
			dk += "|" + strconv.FormatInt(e.Time, 10)
		}
		if ev.OK {
			dk += "|ok"
		}
		if _, dup := m.sshSeen[dk]; dup {
			continue
		}
		m.sshSeen[dk] = t
		if ev.OK {
			logins = append(logins, ev)
			continue
		}
		key := validate.AddrKey(ev.Addr)
		if key == validate.LoopbackKey {
			continue
		}
		m.sshFails[key] = append(m.sshFails[key], sshFail{t: t, addr: ev.Addr.String(), user: ev.User})
		b := fails[key]
		if b == nil {
			b = &batch{addr: ev.Addr.String()}
			fails[key] = b
		}
		b.n++
		if ev.User != "" && len(b.users) < 5 && !contains(b.users, ev.User) {
			b.users = append(b.users, ev.User)
		}
	}
	// Forget what is too old to matter.
	for k, t := range m.sshSeen {
		if now.Sub(t) > 2*sshWindow {
			delete(m.sshSeen, k)
		}
	}
	var toBan []string
	for key, fs := range m.sshFails {
		i := 0
		for i < len(fs) && now.Sub(fs[i].t) > sshWindow {
			i++
		}
		fs = fs[i:]
		if len(fs) == 0 {
			delete(m.sshFails, key)
			continue
		}
		m.sshFails[key] = fs
		if len(fs) >= sshMaxFails {
			toBan = append(toBan, key)
		}
	}
	banAddr := map[string]string{}
	banCount := map[string]int{}
	for _, key := range toBan {
		fs := m.sshFails[key]
		banAddr[key], banCount[key] = fs[len(fs)-1].addr, len(fs)
		// Start counting afresh: a banned address cannot reach SSH, and one
		// that was spared (an administrator's) should not be re-checked on
		// every scan.
		delete(m.sshFails, key)
	}
	m.mu.Unlock()

	for _, ev := range logins {
		c.recordEvent(ctx, ev.Addr.String(), "ssh_login", "đăng nhập SSH thành công: "+ev.User, 1)
		c.log.Info("ssh login", "ip", ev.Addr.String(), "user", ev.User)
	}
	keys := make([]string, 0, len(fails))
	for k := range fails {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b := fails[k]
		detail := "kết nối SSH thất bại"
		if len(b.users) > 0 {
			detail += "; thử user: " + strings.Join(b.users, ", ")
		}
		c.recordEvent(ctx, b.addr, "ssh_fail", detail, b.n)
	}
	sort.Strings(toBan)
	for _, key := range toBan {
		reason := fmt.Sprintf("dò mật khẩu SSH (%d kết nối thất bại trong %d phút)", banCount[key], int(sshWindow.Minutes()))
		c.banScope(ctx, banAddr[key], reason, firewall.ScopeAll)
	}
}

func (c *Core) recordEvent(ctx context.Context, ip, kind, detail string, count int) {
	if _, err := c.db.ExecContext(ctx,
		"INSERT INTO security_events(ts, ip, ipkey, kind, detail, count) VALUES(?, ?, ?, ?, ?, ?)",
		c.now().Unix(), ip, validate.KeyOf(ip), kind, validate.Clip(detail, maxEventDetail), count); err != nil {
		c.log.Error("record security event failed", "err", err)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
