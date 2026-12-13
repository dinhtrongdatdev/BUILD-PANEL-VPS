package core

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"vpanel/internal/mariadb"
	"vpanel/internal/rpc"
)

// The passwords of MariaDB accounts the panel created or last set, sealed
// (see secretkey.go), so the database page can show them again.

func mariaLabel(user string) string { return "mariadb:" + user }

// saveMariaPassword keeps user's password. A failure is logged, not
// returned: the account itself was made, and the page then says the
// password is not saved.
func (c *Core) saveMariaPassword(ctx context.Context, user, pw string) {
	sealed, err := c.sealSecret(mariaLabel(user), pw)
	if err == nil {
		_, err = c.db.ExecContext(context.WithoutCancel(ctx),
			"INSERT INTO mariadb_passwords(user, sealed, updated) VALUES(?, ?, ?) ON CONFLICT(user) DO UPDATE SET sealed = excluded.sealed, updated = excluded.updated",
			user, sealed, c.now().Unix())
	}
	if err != nil {
		c.log.Error("saving the MariaDB password failed", "user", user, "err", err)
	}
}

// forgetMariaPasswords deletes the stored passwords of users.
func (c *Core) forgetMariaPasswords(ctx context.Context, users ...string) {
	for _, u := range users {
		if _, err := c.db.ExecContext(context.WithoutCancel(ctx), "DELETE FROM mariadb_passwords WHERE user = ?", u); err != nil {
			c.log.Error("deleting a stored MariaDB password failed", "user", u, "err", err)
		}
	}
}

// mariaSavedUsers is the set of accounts with a stored password.
func (c *Core) mariaSavedUsers(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	rows, err := c.db.QueryContext(ctx, "SELECT user FROM mariadb_passwords")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var u string
		if rows.Scan(&u) == nil {
			out[u] = true
		}
	}
	return out
}

// markSavedPasswords fills PasswordSaved, and drops stored passwords of
// accounts that no longer exist (deleted outside the panel): a new account
// of the same name must not show the old one's password.
func (c *Core) markSavedPasswords(ctx context.Context, st *rpc.MariaDBStatus) {
	if st == nil || !st.Running {
		return
	}
	saved := c.mariaSavedUsers(ctx)
	for i := range st.Users {
		if saved[st.Users[i].Name] {
			st.Users[i].PasswordSaved = true
			delete(saved, st.Users[i].Name)
		}
	}
	for u := range saved {
		c.forgetMariaPasswords(ctx, u)
	}
}

var errNoSavedPassword = rpc.NewError(http.StatusNotFound, "not_saved", "Chưa lưu mật khẩu, hãy đổi mật khẩu để panel lưu lại")

// mariaPasswordShow reads back an account's stored password. Every look is
// in the audit log.
func (c *Core) mariaPasswordShow(ctx context.Context, call *rpc.Call, req *rpc.MariaDBUserReq) (*rpc.MariaDBPasswordResp, error) {
	if err := mariadb.ValidUser(req.User); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	var sealed string
	err := c.db.QueryRowContext(ctx, "SELECT sealed FROM mariadb_passwords WHERE user = ?", req.User).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		c.record(ctx, call, "mariadb.password_view", req.User, "chưa lưu mật khẩu", false)
		return nil, errNoSavedPassword
	}
	if err != nil {
		return nil, err
	}
	pw, err := c.openSecret(mariaLabel(req.User), sealed)
	if err != nil {
		c.record(ctx, call, "mariadb.password_view", req.User, err.Error(), false)
		return nil, rpc.NewError(http.StatusConflict, "unreadable", "Không giải mã được mật khẩu đã lưu (khoá của panel đã đổi?), hãy đổi mật khẩu để panel lưu lại")
	}
	c.record(ctx, call, "mariadb.password_view", req.User, "", true)
	return &rpc.MariaDBPasswordResp{User: req.User, Password: pw}, nil
}
