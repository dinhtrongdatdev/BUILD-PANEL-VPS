package core

import (
	"context"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"

	"vpanel/internal/rpc"
)

func TestMariaPasswords(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: adminIP}, Session: &rpc.Session{Username: "admin"}}

	// Nothing saved yet: a clear answer, and the look is audited.
	_, err := c.mariaPasswordShow(ctx, call, &rpc.MariaDBUserReq{User: "shop"})
	wantCode(t, err, http.StatusNotFound, "not_saved")
	if _, err := c.mariaPasswordShow(ctx, call, &rpc.MariaDBUserReq{User: "bad name"}); err == nil {
		t.Fatal("an invalid user name was accepted")
	}

	c.saveMariaPassword(ctx, "shop", "s3cret-Pass")
	c.saveMariaPassword(ctx, "blog", "blog-pass-1")

	// The key is root-only and the row holds no plain text.
	fi, err := os.Stat(c.secretKeyPath())
	if err != nil || fi.Size() != 32 {
		t.Fatalf("key file: %v %v", fi, err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode %v", fi.Mode().Perm())
	}
	var sealed string
	if err := h.db.QueryRowContext(ctx, "SELECT sealed FROM mariadb_passwords WHERE user = 'shop'").Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sealed, "s3cret") || !strings.HasPrefix(sealed, secretPrefix) {
		t.Fatalf("stored as %q", sealed)
	}
	// A sealed value moved to another account does not open.
	if _, err := c.openSecret(mariaLabel("blog"), sealed); err == nil {
		t.Fatal("a sealed password opened under another account's label")
	}

	got, err := c.mariaPasswordShow(ctx, call, &rpc.MariaDBUserReq{User: "shop"})
	if err != nil || got.Password != "s3cret-Pass" || got.User != "shop" {
		t.Fatalf("show: %+v %v", got, err)
	}
	// Changing the password replaces what is kept.
	c.saveMariaPassword(ctx, "shop", "new-Pass-2")
	if got, _ := c.mariaPasswordShow(ctx, call, &rpc.MariaDBUserReq{User: "shop"}); got == nil || got.Password != "new-Pass-2" {
		t.Fatalf("after change: %+v", got)
	}

	// A fresh Core on the same files (a panel restart) still reads it.
	c.secrets.aen = nil
	if got, err := c.mariaPasswordShow(ctx, call, &rpc.MariaDBUserReq{User: "shop"}); err != nil || got.Password != "new-Pass-2" {
		t.Fatalf("after reload: %+v %v", got, err)
	}

	// Every look is in the audit log.
	rows, err := c.audit.List(ctx, 0, 50, "mariadb.password_view")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 4 {
		t.Fatalf("audit rows: %d", len(rows))
	}

	// The status marks saved accounts and forgets accounts that are gone.
	st := &rpc.MariaDBStatus{Running: true, Users: []rpc.MariaDBUser{{Name: "shop"}, {Name: "legacy"}}}
	c.markSavedPasswords(ctx, st)
	if !st.Users[0].PasswordSaved || st.Users[1].PasswordSaved {
		t.Fatalf("marks: %+v", st.Users)
	}
	if saved := c.mariaSavedUsers(ctx); saved["blog"] || !saved["shop"] {
		t.Fatalf("a deleted account's password stayed: %v", saved)
	}

	// Dropping the account deletes its password.
	c.forgetMariaPasswords(ctx, "shop")
	_, err = c.mariaPasswordShow(ctx, call, &rpc.MariaDBUserReq{User: "shop"})
	wantCode(t, err, http.StatusNotFound, "not_saved")

	// A key that changed under the stored value: unreadable, not a crash.
	c.saveMariaPassword(ctx, "shop", "x-Pass-3")
	if err := os.WriteFile(c.secretKeyPath(), []byte(strings.Repeat("k", 32)), 0o600); err != nil {
		t.Fatal(err)
	}
	c.secrets.aen = nil
	_, err = c.mariaPasswordShow(ctx, call, &rpc.MariaDBUserReq{User: "shop"})
	wantCode(t, err, http.StatusConflict, "unreadable")
}

// The read-back is an elevated method: a plain session cannot reach it.
func TestMariaPasswordShowElevated(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()
	_, err := call[rpc.MariaDBUserReq, rpc.MariaDBPasswordResp](h, rpc.MMariaDBPasswordShow, m, &rpc.MariaDBUserReq{User: "shop"})
	wantCode(t, err, 403, "elevation_required")
}
