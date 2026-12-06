package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"

	"vpanel/internal/audit"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

const (
	failWindow     = 15 * time.Minute
	maxLoginFails  = 5 // wrong passwords / codes from one address before a ban
	maxCodeFails   = 5 // wrong 2FA codes before the session is destroyed
	probeWindow    = 10 * time.Minute
	maxProbes      = 30 // wrong entrance paths from one address before a ban
	maxEventDetail = 200
)

// banSteps is how long an address is banned on its 1st, 2nd, 3rd and later
// offence.
var banSteps = []time.Duration{15 * time.Minute, time.Hour, 6 * time.Hour, 24 * time.Hour}

var (
	errBanned        = rpc.NewError(http.StatusTooManyRequests, "banned", "Địa chỉ IP của bạn đang bị tạm khóa do thử sai quá nhiều lần")
	errInvalidCreds  = rpc.NewError(http.StatusUnauthorized, "invalid_credentials", "Sai tên đăng nhập hoặc mật khẩu")
	errInvalidCode   = rpc.NewError(http.StatusBadRequest, "invalid_code", "Mã xác thực không đúng")
	errWrongPassword = rpc.NewError(http.StatusBadRequest, "wrong_password", "Mật khẩu hiện tại không đúng")
	errBusy          = rpc.NewError(http.StatusServiceUnavailable, "busy", "Hệ thống đang bận xử lý đăng nhập, vui lòng thử lại sau vài giây")
)

func (c *Core) isBanned(ctx context.Context, ip string) bool {
	var one int
	err := c.db.QueryRowContext(ctx, "SELECT 1 FROM bans WHERE ip = ? AND until > ?", ip, c.now().Unix()).Scan(&one)
	return err == nil
}

// knownAdminWindow is how long a successful sign-in keeps an address known.
const knownAdminWindow = 30 * 24 * time.Hour

// knownAdminAddress reports whether ip belongs to the administrator: someone
// is signed in from it right now, or completed a full sign-in (password and
// 2FA) from it recently.
func (c *Core) knownAdminAddress(ctx context.Context, ip string) bool {
	now := c.now().Unix()
	var one int
	err := c.db.QueryRowContext(ctx,
		`SELECT 1 WHERE
		   EXISTS (SELECT 1 FROM sessions WHERE ip = ? AND stage = 'full' AND expires_at > ? AND last_seen >= ?)
		   OR EXISTS (SELECT 1 FROM login_attempts WHERE ip = ? AND ok = 1 AND ts > ?)`,
		ip, now, now-int64(c.idleTimeout().Seconds()),
		ip, now-int64(knownAdminWindow.Seconds())).Scan(&one)
	return err == nil
}

// softNote is appended to the reason of a ban that only locks sign-in.
const softNote = " (chỉ khóa đăng nhập: địa chỉ này là của quản trị viên)"

// ban blocks ip, for longer each time it reoffends.
//
// Normally the address is dropped at the firewall: every port, including
// SSH and connections already open. For an address the administrator uses
// (see knownAdminAddress) the ban is "soft" instead: new sign-ins from it
// are refused for the duration, but nothing is firewalled. Otherwise a
// mistyped password or entrance, a colleague behind the same NAT, or a
// compromised web tier misreporting addresses to the core could cut the
// administrator off from the panel and from SSH in one go, with the cloud
// provider's console as the only way back in.
func (c *Core) ban(ctx context.Context, ip, reason string) {
	addr, err := validate.IP(ip)
	if err != nil || addr.IsLoopback() || addr.IsUnspecified() {
		return
	}
	ip = addr.String()
	var count int
	err = c.db.QueryRowContext(ctx, "SELECT count FROM bans WHERE ip = ?", ip).Scan(&count)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		c.log.Error("ban lookup failed", "err", err)
		return
	}
	count++
	d := banSteps[min(count-1, len(banSteps)-1)]
	now := c.now()
	soft := 0
	if c.knownAdminAddress(ctx, ip) {
		soft = 1
		reason += softNote
	}
	if _, err := c.db.ExecContext(ctx,
		`INSERT INTO bans(ip, reason, until, count, created_at, soft) VALUES(?, ?, ?, ?, ?, ?)
		 ON CONFLICT(ip) DO UPDATE SET reason = excluded.reason, until = excluded.until,
		   count = excluded.count, soft = excluded.soft`,
		ip, reason, now.Add(d).Unix(), count, now.Unix(), soft); err != nil {
		c.log.Error("ban insert failed", "err", err)
		return
	}
	if soft == 0 {
		if err := c.fw.Ban(ctx, addr, d); err != nil {
			c.log.Warn("firewall ban failed", "ip", ip, "err", err)
		}
	}
	if err := c.audit.Append(ctx, audit.Entry{
		Actor: "system", IP: ip, Action: "firewall.ban", Target: ip,
		Detail: fmt.Sprintf("%s; khóa %s (lần %d)", reason, d, count), OK: true,
	}); err != nil {
		c.log.Error("audit append failed", "err", err)
	}
	c.log.Info("address banned", "ip", ip, "reason", reason, "for", d.String())
}

// restoreBans re-installs unexpired bans after a reboot or firewall reload.
func (c *Core) restoreBans(ctx context.Context) {
	rows, err := c.db.QueryContext(ctx, "SELECT ip, until FROM bans WHERE until > ? AND soft = 0", c.now().Unix())
	if err != nil {
		c.log.Warn("restore bans failed", "err", err)
		return
	}
	type item struct {
		ip    string
		until int64
	}
	var items []item
	for rows.Next() {
		var it item
		if rows.Scan(&it.ip, &it.until) == nil {
			items = append(items, it)
		}
	}
	rows.Close()
	for _, it := range items {
		addr, err := validate.IP(it.ip)
		if err != nil {
			continue
		}
		if err := c.fw.Ban(ctx, addr, time.Until(time.Unix(it.until, 0))); err != nil {
			c.log.Warn("restore ban failed", "ip", it.ip, "err", err)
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
		"INSERT INTO login_attempts(ts, ip, username, ok, reason, ua) VALUES(?, ?, ?, ?, ?, ?)",
		c.now().Unix(), validate.Clip(m.ClientIP, 64), validate.Clip(username, 64), okInt, reason,
		validate.Clip(m.UserAgent, 256)); err != nil {
		c.log.Error("record login attempt failed", "err", err)
	}
}

// failedAttempt records a failure and bans the address once it has failed
// too often since its last success. It returns the error to hand back.
func (c *Core) failedAttempt(ctx context.Context, m rpc.Meta, username, reason string, fallback *rpc.Error) error {
	c.recordAttempt(ctx, m, username, false, reason)
	now := c.now().Unix()
	var fails int
	err := c.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM login_attempts
		 WHERE ip = ? AND ok = 0 AND ts > ?
		   AND ts > COALESCE((SELECT MAX(ts) FROM login_attempts WHERE ip = ? AND ok = 1), 0)`,
		m.ClientIP, now-int64(failWindow.Seconds()), m.ClientIP).Scan(&fails)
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
	ip := addr.String()
	count := min(max(req.Count, 1), 10000)
	now := c.now().Unix()
	if _, err := c.db.ExecContext(ctx,
		"INSERT INTO security_events(ts, ip, kind, detail, count) VALUES(?, ?, ?, ?, ?)",
		now, ip, req.Kind, validate.Clip(req.Detail, maxEventDetail), count); err != nil {
		return nil, err
	}
	if req.Kind == "entrance_probe" && !c.isBanned(ctx, ip) {
		var total sql.NullInt64
		if err := c.db.QueryRowContext(ctx,
			"SELECT SUM(count) FROM security_events WHERE ip = ? AND kind = 'entrance_probe' AND ts > ?",
			ip, now-int64(probeWindow.Seconds())).Scan(&total); err != nil {
			return nil, err
		}
		if total.Int64 >= maxProbes {
			c.ban(ctx, ip, "dò đường dẫn panel")
		}
	}
	return &rpc.Empty{}, nil
}
