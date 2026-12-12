package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"vpanel/internal/auth"
	"vpanel/internal/rpc"
	"vpanel/internal/store"
	"vpanel/internal/validate"
	"vpanel/internal/version"
)

const issuer = "VPanel"

// Authenticate resolves a ticket to a live session. It is the single place
// that decides whether a caller is signed in.
func (c *Core) Authenticate(ctx context.Context, m rpc.Meta) (*rpc.Session, error) {
	if m.Ticket == "" || len(m.Ticket) > 128 {
		return nil, rpc.ErrUnauthorized
	}
	hash := auth.HashToken(m.Ticket)
	var (
		s                 rpc.Session
		ip                string
		lastSeen, expires int64
	)
	// Runs on every authenticated request, so it uses a prepared statement.
	err := c.stmtSession.QueryRowContext(ctx, hash).
		Scan(&s.PubID, &s.UserID, &s.Username, &s.Stage, &ip, &lastSeen, &expires, &s.ElevatedUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, rpc.ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}
	now := c.now().Unix()
	idle := int64(c.idleTimeout().Seconds())
	if now >= expires || (s.Stage == rpc.StageFull && now-lastSeen > idle) {
		_, _ = c.db.ExecContext(ctx, "DELETE FROM sessions WHERE hash = ?", hash)
		return nil, rpc.ErrUnauthorized
	}
	// A session only works from the address it was created on, so a stolen
	// cookie is useless elsewhere. The row is kept: someone replaying the
	// cookie must not be able to sign the real user out.
	if validate.KeyOf(ip) != validate.KeyOf(m.ClientIP) {
		return nil, rpc.ErrUnauthorized
	}
	if now-lastSeen >= 30 {
		_, _ = c.db.ExecContext(ctx, "UPDATE sessions SET last_seen = ? WHERE hash = ?", now, hash)
	}
	s.Hash = hash
	// Signing in always takes the 2FA code. Asking for it again before
	// sensitive actions is the administrator's choice (off by default): with
	// it off, a full session counts as elevated.
	s.Elevated = s.Stage == rpc.StageFull && (s.ElevatedUntil > now || !c.stepUpOn())
	return &s, nil
}

func (c *Core) newSession(ctx context.Context, userID int64, stage string, m rpc.Meta) (string, error) {
	token, hash, err := auth.NewToken()
	if err != nil {
		return "", err
	}
	pub, err := auth.RandomString(16, auth.AlphaNum)
	if err != nil {
		return "", err
	}
	now := c.now()
	_, err = c.db.ExecContext(ctx,
		`INSERT INTO sessions(hash, pub_id, user_id, stage, ip, ua, created_at, last_seen, expires_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		hash, pub, userID, stage, m.ClientIP, validate.Clip(m.UserAgent, 256),
		now.Unix(), now.Unix(), now.Add(pendingTTL).Unix())
	return token, err
}

// promote turns a pending session into a full one and rotates its token, so
// whatever was known before 2FA finished stops being valid.
func (c *Core) promote(ctx context.Context, s *rpc.Session) (string, error) {
	token, hash, err := auth.NewToken()
	if err != nil {
		return "", err
	}
	now := c.now()
	res, err := c.db.ExecContext(ctx,
		"UPDATE sessions SET hash = ?, stage = ?, last_seen = ?, expires_at = ?, fails = 0 WHERE hash = ?",
		hash, rpc.StageFull, now.Unix(), now.Add(sessionTTL).Unix(), s.Hash)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", rpc.ErrUnauthorized
	}
	return token, nil
}

func (c *Core) login(ctx context.Context, call *rpc.Call, req *rpc.LoginReq) (*rpc.LoginResp, error) {
	if c.isBanned(ctx, call.ClientIP) {
		return nil, errBanned
	}
	username := strings.TrimSpace(req.Username)
	if username == "" || len(username) > 64 || req.Password == "" || len(req.Password) > auth.MaxPasswordLen {
		return nil, c.failedAttempt(ctx, call.Meta, username, "thiếu hoặc sai định dạng", errInvalidCreds)
	}
	var (
		id          int64
		hash        string
		totpEnabled int
	)
	err := c.db.QueryRowContext(ctx,
		"SELECT id, pass_hash, totp_enabled FROM users WHERE username = ?", username).Scan(&id, &hash, &totpEnabled)
	ok := false
	var verr error
	switch {
	case err == nil:
		ok, verr = auth.Verify(req.Password, hash)
	case errors.Is(err, sql.ErrNoRows):
		verr = auth.VerifyDummy(req.Password, c.decoyParams()) // same cost as a real check
	default:
		return nil, err
	}
	if errors.Is(verr, auth.ErrBusy) {
		// The check never ran, so this is not a wrong password and must not
		// count against the address.
		return nil, errBusy
	}
	if !ok {
		return nil, c.failedAttempt(ctx, call.Meta, username, "sai mật khẩu", errInvalidCreds)
	}
	// The password is right and we hold it in clear for this one moment: if
	// the VPS was resized since the hash was made, bring the hash up to the
	// current cost. Stored hash and decoy then always cost the same, so
	// response time cannot tell a real username from an unknown one.
	if p, perr := auth.ParamsOf(hash); perr == nil && p != c.argonParams() {
		if nh, herr := auth.Hash(req.Password, c.argonParams()); herr == nil {
			if _, uerr := c.db.ExecContext(ctx, "UPDATE users SET pass_hash = ? WHERE id = ?", nh, id); uerr == nil {
				c.refreshDecoy(ctx)
			}
		}
	}
	stage := rpc.StageEnroll
	if totpEnabled == 1 {
		stage = rpc.StageTOTP
	}
	ticket, err := c.newSession(ctx, id, stage, call.Meta)
	if err != nil {
		return nil, err
	}
	return &rpc.LoginResp{Ticket: ticket, Stage: stage}, nil
}

// Second-factor lockout for the account as a whole.
//
// Per-session and per-address limits alone are not enough here: someone who
// has the password and many addresses (a botnet, an IPv6 block) could keep
// opening fresh sessions and guessing codes. So wrong codes are also counted
// against the account, whatever address they come from, and the second
// factor is locked for a growing time once there are too many. Only someone
// who already knows the password can reach this step, so a stranger cannot
// use the lock to shut the administrator out.
const (
	mfaWindow   = time.Hour
	mfaMaxFails = 10
	mfaLockBase = 15 * time.Minute
	mfaLockMax  = 24 * time.Hour
)

func mfaLockFor(locks int) time.Duration {
	d := mfaLockBase
	for i := 1; i < locks && d < mfaLockMax; i++ {
		d *= 2
	}
	return min(d, mfaLockMax)
}

func errAccountLocked(until, now int64) *rpc.Error {
	mins := (until - now + 59) / 60
	return rpc.NewError(http.StatusTooManyRequests, "account_locked", fmt.Sprintf(
		"Bước xác thực 2FA của tài khoản tạm khóa %d phút do nhập sai quá nhiều lần. "+
			"Nếu không phải bạn nhập thì mật khẩu đã lộ: hãy chạy `vpanel reset-password` trên VPS.", mins))
}

// secondFactor checks code for the user inside one transaction, so the same
// code cannot be accepted twice by concurrent requests. While the account's
// second factor is locked it returns the lock error without looking at code.
func (c *Core) secondFactor(ctx context.Context, userID int64, code string, allowRecovery bool) (bool, error) {
	ok := false
	var locked *rpc.Error
	err := c.db.Tx(ctx, func(tx *sql.Tx) error {
		var (
			secret, recJSON                       string
			last, fails, windowStart, lockedUntil int64
			locks                                 int
		)
		if err := tx.QueryRowContext(ctx,
			`SELECT totp_secret, totp_last_counter, recovery, mfa_fails, mfa_window_start, mfa_locked_until, mfa_locks
			 FROM users WHERE id = ? AND totp_enabled = 1`, userID).
			Scan(&secret, &last, &recJSON, &fails, &windowStart, &lockedUntil, &locks); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		now := c.now().Unix()
		if lockedUntil > now {
			locked = errAccountLocked(lockedUntil, now)
			return nil
		}
		if step, good := auth.VerifyTOTP(secret, code, c.now(), last); good {
			ok = true
			_, err := tx.ExecContext(ctx,
				"UPDATE users SET totp_last_counter = ?, mfa_fails = 0, mfa_locks = 0 WHERE id = ?", step, userID)
			return err
		}
		if allowRecovery {
			var hashes []string
			if json.Unmarshal([]byte(recJSON), &hashes) == nil {
				if i := auth.MatchRecovery(code, hashes); i >= 0 {
					hashes = append(hashes[:i], hashes[i+1:]...) // each recovery code works once
					b, _ := json.Marshal(hashes)
					ok = true
					_, err := tx.ExecContext(ctx,
						"UPDATE users SET recovery = ?, mfa_fails = 0, mfa_locks = 0 WHERE id = ?", string(b), userID)
					return err
				}
			}
		}
		// Wrong: count it against the account.
		if now-windowStart > int64(mfaWindow.Seconds()) {
			fails, windowStart = 0, now
		}
		fails++
		if fails >= mfaMaxFails {
			locks++
			lockedUntil = now + int64(mfaLockFor(locks).Seconds())
			fails = 0
			locked = errAccountLocked(lockedUntil, now)
		}
		_, err := tx.ExecContext(ctx,
			"UPDATE users SET mfa_fails = ?, mfa_window_start = ?, mfa_locked_until = ?, mfa_locks = ? WHERE id = ?",
			fails, windowStart, lockedUntil, locks, userID)
		return err
	})
	if err != nil {
		return false, err
	}
	if locked != nil {
		return false, locked
	}
	return ok, nil
}

// sessionFail counts a wrong code or password against the session (which is
// destroyed after too many) and against the address (which gets banned).
// It returns the error to hand back: fallback, or the ban notice.
func (c *Core) sessionFail(ctx context.Context, call *rpc.Call, reason string, fallback *rpc.Error) error {
	s := call.Session
	var fails int
	_ = c.db.QueryRowContext(ctx, "UPDATE sessions SET fails = fails + 1 WHERE hash = ? RETURNING fails", s.Hash).Scan(&fails)
	if fails >= maxCodeFails {
		_, _ = c.db.ExecContext(ctx, "DELETE FROM sessions WHERE hash = ?", s.Hash)
	}
	return c.failedAttempt(ctx, call.Meta, s.Username, reason, fallback)
}

func (c *Core) totp(ctx context.Context, call *rpc.Call, req *rpc.CodeReq) (*rpc.StageResp, error) {
	s := call.Session
	if s.Stage != rpc.StageTOTP {
		return nil, rpc.Invalid("Phiên này không ở bước xác thực 2FA")
	}
	if c.isBanned(ctx, call.ClientIP) {
		return nil, errBanned
	}
	ok, err := c.secondFactor(ctx, s.UserID, req.Code, true)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, c.sessionFail(ctx, call, "sai mã 2FA", errInvalidCode)
	}
	ticket, err := c.promote(ctx, s)
	if err != nil {
		return nil, err
	}
	c.recordAttempt(ctx, call.Meta, s.Username, true, "")
	c.record(ctx, call, "auth.login", "panel", "", true)
	return &rpc.StageResp{Ticket: ticket, Stage: rpc.StageFull}, nil
}

func (c *Core) account(username string) string {
	if c.hostname == "" {
		return username
	}
	return username + "@" + c.hostname
}

func (c *Core) enrollStart(ctx context.Context, call *rpc.Call, _ *rpc.Empty) (*rpc.EnrollStartResp, error) {
	s := call.Session
	if s.Stage != rpc.StageEnroll {
		return nil, rpc.Invalid("Tài khoản đã bật 2FA")
	}
	secret, err := auth.NewTOTPSecret()
	if err != nil {
		return nil, err
	}
	if _, err := c.db.ExecContext(ctx,
		"UPDATE users SET totp_pending = ? WHERE id = ? AND totp_enabled = 0", secret, s.UserID); err != nil {
		return nil, err
	}
	acct := c.account(s.Username)
	return &rpc.EnrollStartResp{
		Secret:     secret,
		OTPAuthURL: auth.OTPAuthURL(issuer, acct, secret),
		Issuer:     issuer,
		Account:    acct,
	}, nil
}

func (c *Core) enrollConfirm(ctx context.Context, call *rpc.Call, req *rpc.CodeReq) (*rpc.EnrollConfirmResp, error) {
	s := call.Session
	if s.Stage != rpc.StageEnroll {
		return nil, rpc.Invalid("Tài khoản đã bật 2FA")
	}
	var pending string
	if err := c.db.QueryRowContext(ctx,
		"SELECT totp_pending FROM users WHERE id = ? AND totp_enabled = 0", s.UserID).Scan(&pending); err != nil || pending == "" {
		return nil, rpc.Invalid("Chưa bắt đầu thiết lập 2FA")
	}
	step, ok := auth.VerifyTOTP(pending, req.Code, c.now(), 0)
	if !ok {
		return nil, c.sessionFail(ctx, call, "sai mã khi thiết lập 2FA", errInvalidCode)
	}
	plain, hashes, err := auth.NewRecoveryCodes(10)
	if err != nil {
		return nil, err
	}
	rec, _ := json.Marshal(hashes)
	res, err := c.db.ExecContext(ctx,
		`UPDATE users SET totp_secret = ?, totp_pending = '', totp_enabled = 1, totp_last_counter = ?,
		 recovery = ?, updated_at = ? WHERE id = ? AND totp_enabled = 0`,
		pending, step, string(rec), c.now().Unix(), s.UserID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, rpc.Invalid("Tài khoản đã bật 2FA")
	}
	ticket, err := c.promote(ctx, s)
	if err != nil {
		return nil, err
	}
	c.recordAttempt(ctx, call.Meta, s.Username, true, "")
	c.record(ctx, call, "auth.2fa_enable", s.Username, "", true)
	c.record(ctx, call, "auth.login", "panel", "", true)
	return &rpc.EnrollConfirmResp{Ticket: ticket, Stage: rpc.StageFull, RecoveryCodes: plain}, nil
}

func (c *Core) me(ctx context.Context, call *rpc.Call, _ *rpc.Empty) (*rpc.MeResp, error) {
	s := call.Session
	out := &rpc.MeResp{Username: s.Username, Stage: s.Stage, Version: version.Version}
	if s.Stage != rpc.StageFull {
		return out, nil
	}
	var (
		enabled int
		recJSON string
	)
	if err := c.db.QueryRowContext(ctx,
		"SELECT totp_enabled, recovery FROM users WHERE id = ?", s.UserID).Scan(&enabled, &recJSON); err != nil {
		return nil, err
	}
	var hashes []string
	_ = json.Unmarshal([]byte(recJSON), &hashes)
	out.TOTPEnabled = enabled == 1
	out.RecoveryLeft = len(hashes)
	out.ElevatedUntil = s.ElevatedUntil
	out.Hostname = c.hostname
	out.StepUp = c.stepUpOn()
	return out, nil
}

// setStepUp turns the 2FA re-check of sensitive actions on or off. Both ways
// take the current 2FA code, so a session left open on someone's screen
// cannot quietly drop the protection.
func (c *Core) setStepUp(ctx context.Context, call *rpc.Call, req *rpc.StepUpReq) (*rpc.StepUpResp, error) {
	s := call.Session
	ok, err := c.secondFactor(ctx, s.UserID, req.Code, false)
	if err != nil {
		return nil, err
	}
	what := "tắt"
	if req.Enabled {
		what = "bật"
	}
	if !ok {
		c.record(ctx, call, "auth.step_up", "panel", what+": sai mã 2FA", false)
		return nil, c.sessionFail(ctx, call, "sai mã 2FA khi đổi chế độ xác nhận 2FA", errInvalidCode)
	}
	v := "0"
	if req.Enabled {
		v = "1"
	}
	if err := c.db.SetSetting(ctx, store.KeyStepUp, v); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.stepUp = req.Enabled
	c.mu.Unlock()
	if _, err := c.db.ExecContext(ctx, "UPDATE sessions SET fails = 0 WHERE hash = ?", s.Hash); err != nil {
		return nil, err
	}
	c.record(ctx, call, "auth.step_up", "panel", what, true)
	return &rpc.StepUpResp{StepUp: req.Enabled}, nil
}

func (c *Core) logout(ctx context.Context, call *rpc.Call, _ *rpc.Empty) (*rpc.Empty, error) {
	s := call.Session
	if _, err := c.db.ExecContext(ctx, "DELETE FROM sessions WHERE hash = ?", s.Hash); err != nil {
		return nil, err
	}
	if s.Stage == rpc.StageFull {
		c.record(ctx, call, "auth.logout", "panel", "", true)
	}
	// Its terminals end with it.
	c.term.poke()
	return &rpc.Empty{}, nil
}

func (c *Core) elevate(ctx context.Context, call *rpc.Call, req *rpc.CodeReq) (*rpc.ElevateResp, error) {
	s := call.Session
	ok, err := c.secondFactor(ctx, s.UserID, req.Code, false)
	if err != nil {
		return nil, err
	}
	if !ok {
		c.record(ctx, call, "auth.elevate", "panel", "sai mã 2FA", false)
		return nil, c.sessionFail(ctx, call, "sai mã 2FA khi mở chế độ root", errInvalidCode)
	}
	until := c.now().Add(elevateTTL).Unix()
	if _, err := c.db.ExecContext(ctx,
		"UPDATE sessions SET elevated_until = ?, fails = 0 WHERE hash = ?", until, s.Hash); err != nil {
		return nil, err
	}
	c.record(ctx, call, "auth.elevate", "panel", "", true)
	return &rpc.ElevateResp{ElevatedUntil: until}, nil
}

func (c *Core) changePassword(ctx context.Context, call *rpc.Call, req *rpc.ChangePasswordReq) (*rpc.Empty, error) {
	s := call.Session
	if len(req.Old) > auth.MaxPasswordLen {
		return nil, errInvalidCreds
	}
	if err := auth.CheckPolicy(req.New); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	if req.New == req.Old {
		return nil, rpc.Invalid("Mật khẩu mới phải khác mật khẩu cũ")
	}
	var hash string
	if err := c.db.QueryRowContext(ctx, "SELECT pass_hash FROM users WHERE id = ?", s.UserID).Scan(&hash); err != nil {
		return nil, err
	}
	ok, verr := auth.Verify(req.Old, hash)
	if errors.Is(verr, auth.ErrBusy) {
		return nil, errBusy
	}
	if !ok {
		c.record(ctx, call, "auth.password_change", s.Username, "sai mật khẩu cũ", false)
		return nil, c.sessionFail(ctx, call, "sai mật khẩu cũ khi đổi mật khẩu", errWrongPassword)
	}
	ok, err := c.secondFactor(ctx, s.UserID, req.Code, false)
	if err != nil {
		return nil, err
	}
	if !ok {
		c.record(ctx, call, "auth.password_change", s.Username, "sai mã 2FA", false)
		return nil, c.sessionFail(ctx, call, "sai mã 2FA khi đổi mật khẩu", errInvalidCode)
	}
	newHash, err := auth.Hash(req.New, c.argonParams())
	if err != nil {
		return nil, err
	}
	if _, err := c.db.ExecContext(ctx,
		"UPDATE users SET pass_hash = ?, updated_at = ? WHERE id = ?", newHash, c.now().Unix(), s.UserID); err != nil {
		return nil, err
	}
	// Every other session of this account ends now.
	if _, err := c.db.ExecContext(ctx,
		"DELETE FROM sessions WHERE user_id = ? AND hash <> ?", s.UserID, s.Hash); err != nil {
		return nil, err
	}
	c.record(ctx, call, "auth.password_change", s.Username, "", true)
	c.term.poke()
	return &rpc.Empty{}, nil
}

func (c *Core) recoveryRegenerate(ctx context.Context, call *rpc.Call, req *rpc.CodeReq) (*rpc.RecoveryCodesResp, error) {
	s := call.Session
	ok, err := c.secondFactor(ctx, s.UserID, req.Code, false)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, c.sessionFail(ctx, call, "sai mã 2FA khi tạo lại mã khôi phục", errInvalidCode)
	}
	plain, hashes, err := auth.NewRecoveryCodes(10)
	if err != nil {
		return nil, err
	}
	rec, _ := json.Marshal(hashes)
	if _, err := c.db.ExecContext(ctx,
		"UPDATE users SET recovery = ?, updated_at = ? WHERE id = ?", string(rec), c.now().Unix(), s.UserID); err != nil {
		return nil, err
	}
	c.record(ctx, call, "auth.recovery_regenerate", s.Username, "", true)
	return &rpc.RecoveryCodesResp{RecoveryCodes: plain}, nil
}

func (c *Core) sessions(ctx context.Context, call *rpc.Call, _ *rpc.Empty) (*rpc.SessionsResp, error) {
	s := call.Session
	rows, err := c.db.QueryContext(ctx,
		`SELECT pub_id, ip, ua, created_at, last_seen FROM sessions
		 WHERE user_id = ? AND stage = 'full' AND expires_at > ? ORDER BY last_seen DESC`,
		s.UserID, c.now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &rpc.SessionsResp{Sessions: []rpc.SessionInfo{}}
	for rows.Next() {
		var si rpc.SessionInfo
		if err := rows.Scan(&si.ID, &si.IP, &si.UserAgent, &si.CreatedAt, &si.LastSeen); err != nil {
			return nil, err
		}
		si.Current = si.ID == s.PubID
		out.Sessions = append(out.Sessions, si)
	}
	return out, rows.Err()
}

func (c *Core) sessionRevoke(ctx context.Context, call *rpc.Call, req *rpc.SessionRevokeReq) (*rpc.Empty, error) {
	s := call.Session
	if req.ID == "" || len(req.ID) > 64 {
		return nil, rpc.Invalid("Mã phiên không hợp lệ")
	}
	res, err := c.db.ExecContext(ctx, "DELETE FROM sessions WHERE pub_id = ? AND user_id = ?", req.ID, s.UserID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, rpc.ErrNotFound
	}
	c.record(ctx, call, "auth.session_revoke", req.ID, "", true)
	c.term.poke()
	return &rpc.Empty{}, nil
}
