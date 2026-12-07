package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"vpanel/internal/firewall"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

const (
	failWindow     = 15 * time.Minute
	maxLoginFails  = 5 // wrong passwords / codes from one key before a ban
	maxCodeFails   = 5 // wrong 2FA codes before the session is destroyed
	probeWindow    = 10 * time.Minute
	maxProbes      = 30 // wrong entrance paths from one key before a ban
	maxEventDetail = 200
	// maxEventRows caps the tables that grow with attacker activity.
	maxEventRows = 200_000
)

// banSteps is how long a key is banned on its 1st, 2nd, 3rd and later
// offence.
var banSteps = []time.Duration{15 * time.Minute, time.Hour, 6 * time.Hour, 24 * time.Hour}

var (
	errBanned        = rpc.NewError(http.StatusTooManyRequests, "banned", "Địa chỉ IP của bạn đang bị tạm khóa do thử sai quá nhiều lần")
	errInvalidCreds  = rpc.NewError(http.StatusUnauthorized, "invalid_credentials", "Sai tên đăng nhập hoặc mật khẩu")
	errInvalidCode   = rpc.NewError(http.StatusBadRequest, "invalid_code", "Mã xác thực không đúng")
	errWrongPassword = rpc.NewError(http.StatusBadRequest, "wrong_password", "Mật khẩu hiện tại không đúng")
	errBusy          = rpc.NewError(http.StatusServiceUnavailable, "busy", "Hệ thống đang bận xử lý đăng nhập, vui lòng thử lại sau vài giây")
)

// Everything in this file counts and bans by key, not by raw address: an
// IPv4 address, an IPv6 /64, or "loopback" (see validate.AddrKey). The raw
// address is still stored next to it for the record.

// rateCap is a small token bucket.
type rateCap struct {
	mu          sync.Mutex
	rate, burst float64
	tokens      float64
	last        time.Time
}

func (r *rateCap) allow(now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.last.IsZero() {
		r.tokens = r.burst
	} else if dt := now.Sub(r.last).Seconds(); dt > 0 {
		r.tokens = min(r.burst, r.tokens+dt*r.rate)
	}
	r.last = now
	if r.tokens < 1 {
		return false
	}
	r.tokens--
	return true
}

func (c *Core) isBanned(ctx context.Context, ip string) bool {
	var one int
	err := c.db.QueryRowContext(ctx, "SELECT 1 FROM bans WHERE ip = ? AND until > ?",
		validate.KeyOf(ip), c.now().Unix()).Scan(&one)
	return err == nil
}

// knownAdminWindow is how long a successful sign-in keeps a key known.
const knownAdminWindow = 30 * 24 * time.Hour

// knownAdminKey reports whether the administrator completed a full sign-in
// (password and 2FA) from this key recently. A live session implies it.
// A successful SSH sign-in (seen by the SSH guard) counts too.
func (c *Core) knownAdminKey(ctx context.Context, key string) bool {
	var one int
	since := c.now().Unix() - int64(knownAdminWindow.Seconds())
	err := c.db.QueryRowContext(ctx,
		`SELECT 1 WHERE EXISTS (SELECT 1 FROM login_attempts WHERE ipkey = ?1 AND ok = 1 AND ts > ?2)
		    OR EXISTS (SELECT 1 FROM security_events WHERE ipkey = ?1 AND kind = 'ssh_login' AND ts > ?2)`,
		key, since).Scan(&one)
	return err == nil
}

// softNote is appended to the reason of a ban that only locks sign-in.
const softNote = " (chỉ khóa đăng nhập: địa chỉ này là của quản trị viên)"

// ban blocks the key ip belongs to, for longer each time it reoffends.
//
// What a ban does is deliberately narrow. Every ban here is decided from
// what the web tier reports (failed logins, probes), and the web tier is the
// part of the panel most exposed to compromise, so a ban must not reach
// further than the panel that tier already controls:
//
//   - A normal ban drops the offending address on the panel port only. It
//     never touches SSH, the hosted sites or replies from a DNS resolver.
//   - For a key the administrator uses (see knownAdminKey) the ban is "soft":
//     new sign-ins from it are refused, but nothing is firewalled, so a
//     mistyped password in a second tab does not cut a working session.
//   - Bans are rate-capped, so a flood of fabricated reports cannot fill the
//     firewall set or the database.
func (c *Core) ban(ctx context.Context, ip, reason string) {
	c.banScope(ctx, ip, reason, firewall.ScopePanel)
}

// banScope is ban with a scope. ScopeAll is only for evidence the core saw
// itself (the SSH log); an administrator's key is then not banned at all.
func (c *Core) banScope(ctx context.Context, ip, reason string, scope firewall.Scope) {
	addr, err := validate.IP(ip)
	if err != nil || addr.IsUnspecified() {
		return
	}
	key := validate.AddrKey(addr)
	if key == validate.LoopbackKey {
		return
	}
	if !c.banCap.allow(c.now()) {
		c.log.Warn("ban skipped: too many bans per minute", "ip", addr.String())
		return
	}
	var count int
	err = c.db.QueryRowContext(ctx, "SELECT count FROM bans WHERE ip = ?", key).Scan(&count)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		c.log.Error("ban lookup failed", "err", err)
		return
	}
	count++
	d := banSteps[min(count-1, len(banSteps)-1)]
	now := c.now()
	soft := 0
	if c.knownAdminKey(ctx, key) {
		if scope == firewall.ScopeAll {
			c.recordEvent(ctx, addr.String(), "ssh_spared", "không chặn: địa chỉ của quản trị viên; "+reason, 1)
			c.log.Warn("not banning an administrator's address", "ip", addr.String(), "reason", reason)
			return
		}
		soft = 1
		reason += softNote
	}
	if _, err := c.db.ExecContext(ctx,
		`INSERT INTO bans(ip, reason, until, count, created_at, soft, addr, scope) VALUES(?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(ip) DO UPDATE SET reason = excluded.reason, until = excluded.until,
		   count = excluded.count, soft = excluded.soft, addr = excluded.addr,
		   scope = MAX(bans.scope, excluded.scope)`,
		key, reason, now.Add(d).Unix(), count, now.Unix(), soft, addr.String(), int(scope)); err != nil {
		c.log.Error("ban insert failed", "err", err)
		return
	}
	if soft == 0 {
		if err := c.fw.Ban(ctx, addr, d, scope); err != nil {
			c.log.Warn("firewall ban failed", "ip", addr.String(), "err", err)
		}
	}
	// Bans are events, not administrator actions: they go to the event table
	// (which is pruned) rather than the audit chain (which is kept forever
	// and must not be something an attacker can make grow).
	if _, err := c.db.ExecContext(ctx,
		"INSERT INTO security_events(ts, ip, ipkey, kind, detail, count) VALUES(?, ?, ?, 'ban', ?, 1)",
		now.Unix(), addr.String(), key,
		validate.Clip(fmt.Sprintf("%s; khóa %s (lần %d)", reason, d, count), maxEventDetail)); err != nil {
		c.log.Error("record ban event failed", "err", err)
	}
	c.log.Info("address banned", "key", key, "ip", addr.String(), "reason", reason, "for", d.String(), "soft", soft == 1)
}

// restoreBans re-installs unexpired firewall bans after a reboot.
func (c *Core) restoreBans(ctx context.Context) {
	rows, err := c.db.QueryContext(ctx,
		"SELECT addr, until, scope FROM bans WHERE until > ? AND soft = 0 AND addr <> ''", c.now().Unix())
	if err != nil {
		c.log.Warn("restore bans failed", "err", err)
		return
	}
	type item struct {
		addr  string
		until int64
		scope int
	}
	var items []item
	for rows.Next() {
		var it item
		if rows.Scan(&it.addr, &it.until, &it.scope) == nil {
			items = append(items, it)
		}
	}
	rows.Close()
	for _, it := range items {
		addr, err := validate.IP(it.addr)
		if err != nil {
			continue
		}
		if err := c.fw.Ban(ctx, addr, time.Until(time.Unix(it.until, 0)), firewall.Scope(it.scope)); err != nil {
			c.log.Warn("restore ban failed", "ip", it.addr, "err", err)
		}
	}
}

// recordAttempt stores one login attempt in the login history.
func (c *Core) recordAttempt(ctx context.Context, m rpc.Meta, username string, ok bool, reason string) {
	okInt := 0
	if ok {
		okInt = 1
	}
	if _, err := c.db.ExecContext(ctx,
		"INSERT INTO login_attempts(ts, ip, ipkey, username, ok, reason, ua) VALUES(?, ?, ?, ?, ?, ?, ?)",
		c.now().Unix(), validate.Clip(m.ClientIP, 64), validate.KeyOf(m.ClientIP), validate.Clip(username, 64),
		okInt, reason, validate.Clip(m.UserAgent, 256)); err != nil {
		c.log.Error("record login attempt failed", "err", err)
	}
}

// failedAttempt records a failure and bans the key once it has failed too
// often since its last success. It returns the error to hand back.
func (c *Core) failedAttempt(ctx context.Context, m rpc.Meta, username, reason string, fallback *rpc.Error) error {
	c.recordAttempt(ctx, m, username, false, reason)
	now := c.now().Unix()
	key := validate.KeyOf(m.ClientIP)
	var fails int
	err := c.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM login_attempts
		 WHERE ipkey = ? AND ok = 0 AND ts > ?
		   AND ts > COALESCE((SELECT MAX(ts) FROM login_attempts WHERE ipkey = ? AND ok = 1), 0)
		   AND id > COALESCE((SELECT cleared_login_id FROM bans WHERE ip = ?), 0)`,
		key, now-int64(failWindow.Seconds()), key, key).Scan(&fails)
	if err != nil {
		c.log.Error("count failures", "err", err)
		return fallback
	}
	if fails >= maxLoginFails {
		c.ban(ctx, m.ClientIP, "đăng nhập panel sai nhiều lần")
		if c.isBanned(ctx, m.ClientIP) {
			return errBanned
		}
	}
	return fallback
}

// guardReport receives probe reports from the web tier (requests that never
// got past the entrance or the rate limiter).
func (c *Core) guardReport(ctx context.Context, _ *rpc.Call, req *rpc.GuardReport) (*rpc.Empty, error) {
	addr, err := validate.IP(req.IP)
	if err != nil {
		return nil, rpc.Invalid("IP không hợp lệ")
	}
	if req.Kind != "entrance_probe" && req.Kind != "rate_limited" {
		return nil, rpc.Invalid("Loại sự kiện không hợp lệ")
	}
	ip, key := addr.String(), validate.AddrKey(addr)
	count := min(max(req.Count, 1), 10000)
	now := c.now().Unix()
	if _, err := c.db.ExecContext(ctx,
		"INSERT INTO security_events(ts, ip, ipkey, kind, detail, count) VALUES(?, ?, ?, ?, ?, ?)",
		now, ip, key, req.Kind, validate.Clip(req.Detail, maxEventDetail), count); err != nil {
		return nil, err
	}
	if req.Kind == "entrance_probe" && !c.isBanned(ctx, ip) {
		var total sql.NullInt64
		if err := c.db.QueryRowContext(ctx,
			`SELECT SUM(count) FROM security_events WHERE ipkey = ? AND kind = 'entrance_probe' AND ts > ?
			   AND id > COALESCE((SELECT cleared_event_id FROM bans WHERE ip = ?), 0)`,
			key, now-int64(probeWindow.Seconds()), key).Scan(&total); err != nil {
			return nil, err
		}
		if total.Int64 >= maxProbes {
			c.ban(ctx, ip, "dò đường dẫn panel")
		}
	}
	return &rpc.Empty{}, nil
}
