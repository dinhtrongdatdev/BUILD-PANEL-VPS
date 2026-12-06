package audit

import (
	"context"
	"path/filepath"
	"testing"

	"vpanel/internal/store"
)

func newLog(t *testing.T) (*Log, *store.DB) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return New(db.DB), db
}

func TestChainDetectsTampering(t *testing.T) {
	ctx := context.Background()
	l, db := newLog(t)
	for i := 0; i < 5; i++ {
		if err := l.Append(ctx, Entry{Actor: "admin", IP: "1.2.3.4", Action: "auth.login", Target: "panel", OK: i%2 == 0}); err != nil {
			t.Fatal(err)
		}
	}
	ok, n, broken, err := l.Verify(ctx)
	if err != nil || !ok || n != 5 || broken != 0 {
		t.Fatalf("clean chain: ok=%v n=%d broken=%d err=%v", ok, n, broken, err)
	}

	if _, err := db.Exec("UPDATE audit SET detail = 'edited' WHERE id = 3"); err != nil {
		t.Fatal(err)
	}
	if ok, _, broken, _ := l.Verify(ctx); ok || broken != 3 {
		t.Fatalf("edit not detected: ok=%v broken=%d", ok, broken)
	}
	db.Exec("UPDATE audit SET detail = '' WHERE id = 3")
	if ok, _, _, _ := l.Verify(ctx); !ok {
		t.Fatal("chain should be intact again after restoring the row")
	}

	if _, err := db.Exec("DELETE FROM audit WHERE id = 2"); err != nil {
		t.Fatal(err)
	}
	if ok, _, broken, _ := l.Verify(ctx); ok || broken != 3 {
		t.Fatalf("deletion not detected: ok=%v broken=%d", ok, broken)
	}
}

func TestListFilterAndPaging(t *testing.T) {
	ctx := context.Background()
	l, _ := newLog(t)
	l.Append(ctx, Entry{Actor: "admin", Action: "site.create", Target: "example.com", OK: true})
	l.Append(ctx, Entry{Actor: "admin", Action: "db.create", Target: "shop_100%", OK: true})
	l.Append(ctx, Entry{Actor: "system", Action: "firewall.ban", Target: "9.9.9.9", OK: true})

	all, err := l.List(ctx, 0, 10, "")
	if err != nil || len(all) != 3 || all[0].Action != "firewall.ban" {
		t.Fatalf("list all: %v %v", all, err)
	}
	older, _ := l.List(ctx, all[0].ID, 10, "")
	if len(older) != 2 {
		t.Fatalf("paging: %d", len(older))
	}
	hit, _ := l.List(ctx, 0, 10, "example")
	if len(hit) != 1 || hit[0].Target != "example.com" {
		t.Fatalf("search: %v", hit)
	}
	// % and _ in the query are literals, not wildcards.
	if hit, _ := l.List(ctx, 0, 10, "100%"); len(hit) != 1 {
		t.Fatalf("literal %%: %v", hit)
	}
	if hit, _ := l.List(ctx, 0, 10, "%"); len(hit) != 1 {
		t.Fatalf("lone %% should only match the row containing it: %v", hit)
	}
}

func TestAppendSanitises(t *testing.T) {
	ctx := context.Background()
	l, _ := newLog(t)
	if err := l.Append(ctx, Entry{Actor: "a\nb", Action: "x", Detail: "line1\r\nline2\x00"}); err != nil {
		t.Fatal(err)
	}
	rows, _ := l.List(ctx, 0, 1, "")
	if rows[0].Actor != "a b" || rows[0].Detail != "line1  line2 " {
		t.Fatalf("not sanitised: %q %q", rows[0].Actor, rows[0].Detail)
	}
	if ok, _, _, _ := l.Verify(ctx); !ok {
		t.Fatal("chain broken by sanitised row")
	}
}
