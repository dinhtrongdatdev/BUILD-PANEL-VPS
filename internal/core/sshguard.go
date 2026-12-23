package core

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"vpanel/internal/firewall"
	"vpanel/internal/goapp"
	"vpanel/internal/health"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

// The SSH guard reads the SSH server's log every 20 seconds and records
// each failed connection in the event table. An address whose failures
// reach one of the SSH rules (guardrules.go: by default 10 within 10
// minutes, or 5 within a day) is dropped by the firewall on every port (the
// core saw the evidence itself, so the narrow panel-only scope does not
// apply), for longer each time it comes back. Failures are counted from the
// table, so a slow scanner is still caught across a restart of the panel;
// they count since the address's last ban (or last spared ban) and the last
// time it was unbanned. Addresses the administrator signed in from, over
// SSH or into the panel, in the last 30 days are never banned this way.

// keySSHCursor keeps the journal position across restarts, so the same
// failures are not read (and counted) twice.
const keySSHCursor = "ssh.cursor"

// sshSeenFor: how long a connection is remembered to count it once.
const sshSeenFor = 20 * time.Minute

// sshIdentifiers are the names sshd logs under: sshd on 24.04, and the
// per-connection sshd-session / sshd-auth of OpenSSH 9.8 and later.
var sshIdentifiers = []string{"sshd", "sshd-session", "sshd-auth"}

func (c *Core) sshScan(ctx context.Context) {
	m := c.mon
	m.mu.Lock()
	cursor, loaded := m.sshCursor, m.sshCursorLoaded
	m.mu.Unlock()
	if !loaded {
		cursor, _, _ = c.db.Setting(ctx, keySSHCursor)
		m.mu.Lock()
		m.sshCursor, m.sshCursorLoaded = cursor, true
		m.mu.Unlock()
	}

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
			_ = c.db.SetSetting(ctx, keySSHCursor, "")
		}
		return
	}
	entries, next := goapp.ParseJournal(res.Stdout)
	now := c.now()

	fails := map[string]*sshBatch{}
	var logins []health.SSHEvent

	m.mu.Lock()
	moved := next != "" && next != m.sshCursor
	if moved {
		m.sshCursor = next
	}
	for _, e := range entries {
		ev, ok := health.ParseSSH(e.Message)
		if !ok {
			continue
		}
		t := now
		if e.Time > 0 && time.UnixMilli(e.Time).Before(now) {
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
		b := fails[key]
		if b == nil {
			b = &sshBatch{addr: ev.Addr.String()}
			fails[key] = b
		}
		b.n++
		if t.After(b.last) {
			b.last = t
		}
		if ev.User != "" && len(b.users) < 5 && !contains(b.users, ev.User) {
			b.users = append(b.users, ev.User)
		}
	}
	// Forget what is too old to matter.
	for k, t := range m.sshSeen {
		if now.Sub(t) > sshSeenFor {
			delete(m.sshSeen, k)
		}
	}
	m.mu.Unlock()
	if moved {
		_ = c.db.SetSetting(ctx, keySSHCursor, next)
	}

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
		c.recordEventAt(ctx, b.last, b.addr, "ssh_fail", detail, b.n)
	}
	c.sshJudge(ctx, fails)
}

// sshBatch: one address's failed connections in one read of the log.
type sshBatch struct {
	addr  string
	n     int
	last  time.Time
	users []string
}

// sshJudge bans the addresses among fails (keyed by validate.AddrKey) whose
// recorded failures reach an SSH rule.
func (c *Core) sshJudge(ctx context.Context, fails map[string]*sshBatch) {
	if len(fails) == 0 {
		return
	}
	rules := c.guardSettings(ctx).SSH
	now := c.now().Unix()
	keys := make([]string, 0, len(fails))
	for k := range fails {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		rule, n, hit, err := guardMatch(rules, func(r rpc.GuardRule) (int64, error) {
			var total sql.NullInt64
			err := c.db.QueryRowContext(ctx,
				`SELECT SUM(count) FROM security_events WHERE ipkey = ?1 AND kind = 'ssh_fail' AND ts > ?2
				   AND id > COALESCE((SELECT cleared_event_id FROM bans WHERE ip = ?1), 0)
				   AND id > COALESCE((SELECT MAX(id) FROM security_events WHERE ipkey = ?1 AND kind IN ('ssh_spared', 'ban_spared')), 0)`,
				key, now-int64(r.Window)*60).Scan(&total)
			return total.Int64, err
		})
		if err != nil {
			c.log.Error("count ssh failures", "err", err)
			return
		}
		if !hit {
			continue
		}
		reason := fmt.Sprintf("dò mật khẩu SSH (%d kết nối thất bại trong %s)", n, viMinutes(rule.Window))
		c.banScope(ctx, fails[key].addr, reason, firewall.ScopeAll, time.Duration(rule.Ban)*time.Minute)
	}
}

func (c *Core) recordEvent(ctx context.Context, ip, kind, detail string, count int) {
	c.recordEventAt(ctx, c.now(), ip, kind, detail, count)
}

// recordEventAt is recordEvent for something that happened at t.
func (c *Core) recordEventAt(ctx context.Context, t time.Time, ip, kind, detail string, count int) {
	if _, err := c.db.ExecContext(ctx,
		"INSERT INTO security_events(ts, ip, ipkey, kind, detail, count) VALUES(?, ?, ?, ?, ?, ?)",
		t.Unix(), ip, validate.KeyOf(ip), kind, validate.Clip(detail, maxEventDetail), count); err != nil {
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
