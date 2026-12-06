package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"vpanel/internal/auth"
	"vpanel/internal/rpc"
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
	if ip != m.ClientIP {
		return nil, rpc.ErrUnauthorized
	}
	if now-lastSeen >= 30 {
		_, _ = c.db.ExecContext(ctx, "UPDATE sessions SET last_seen = ? WHERE hash = ?", now, hash)
	}
	s.Hash = hash
	s.Elevated = s.Stage == rpc.StageFull && s.ElevatedUntil > now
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
		verr = auth.VerifyDummy(req.Password, c.argonParams()) // same cost as a real check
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

// secondFactor checks code for the user inside one transaction, so the same
// code cannot be accepted twice by concurrent requests.
func (c *Core) secondFactor(ctx context.Context, userID int64, code string, allowRecovery bool) (bool, error) {
	ok := false
	err := c.db.Tx(ctx, func(tx *sql.Tx) error {
		var (
			secret, recJSON string
			last            int64
		)
		if err := tx.QueryRowContext(ctx,
			"SELECT totp_secret, totp_last_counter, recovery FROM users WHERE id = ? AND totp_enabled = 1", userID).
			Scan(&secret, &last, &recJSON); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		if step, good := auth.VerifyTOTP(secret, code, c.now(), last); good {
			ok = true
			_, err := tx.ExecContext(ctx, "UPDATE users SET totp_last_counter = ? WHERE id = ?", step, userID)
			return err
		}
		if !allowRecovery {
			return nil
		}
		var hashes []string
		if err := json.Unmarshal([]byte(recJSON), &hashes); err != nil {
			return nil
		}
		i := auth.MatchRecovery(code, hashes)
		if i < 0 {
			return nil
		}
		hashes = append(hashes[:i], hashes[i+1:]...) // each recovery code works once
		b, _ := json.Marshal(hashes)
		ok = true
		_, err := tx.ExecContext(ctx, "UPDATE users SET recovery = ? WHERE id = ?", string(b), userID)
		return err
	})
	return ok, err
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
	return out, nil
}

func (c *Core) logout(ctx context.Context, call *rpc.Call, _ *rpc.Empty) (*rpc.Empty, error) {
	s := call.Session
	if _, err := c.db.ExecContext(ctx, "DELETE FROM sessions WHERE hash = ?", s.Hash); err != nil {
		return nil, err
	}
	if s.Stage == rpc.StageFull {
		c.record(ctx, call, "auth.logout", "panel", "", true)
	}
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
	return &rpc.Empty{}, nil
}
