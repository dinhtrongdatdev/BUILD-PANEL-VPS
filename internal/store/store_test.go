package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenRelativePathAndSettings(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	ctx := context.Background()

	db, err := Open(filepath.Join("nested", "state", "panel.db"))
	if err != nil {
		t.Fatalf("open with a relative path: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "nested", "state", "panel.db")); err != nil {
		t.Fatalf("database was not created under the working directory: %v", err)
	}
	if _, ok, err := db.Setting(ctx, "missing"); ok || err != nil {
		t.Fatalf("missing setting: %v %v", ok, err)
	}
	if err := db.SetSetting(ctx, "k", "v1"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(ctx, "k", "v2"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := db.Setting(ctx, "k"); !ok || v != "v2" {
		t.Fatalf("setting = %q %v", v, ok)
	}
	type cfg struct{ A int }
	if err := db.SetSettingJSON(ctx, "j", cfg{A: 7}); err != nil {
		t.Fatal(err)
	}
	var got cfg
	if found, err := db.SettingJSON(ctx, "j", &got); !found || err != nil || got.A != 7 {
		t.Fatalf("json setting: %+v %v %v", got, found, err)
	}
	db.Close()

	// Reopening must not re-run migrations or lose data.
	db, err = Open(filepath.Join("nested", "state", "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != len(migrations) {
		t.Fatalf("user_version = %d, want %d (%v)", version, len(migrations), err)
	}
	if v, _, _ := db.Setting(ctx, "k"); v != "v2" {
		t.Fatalf("setting lost across reopen: %q", v)
	}
	var mode string
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q (%v)", mode, err)
	}
}

func TestWALIsBoundedAndCheckpointed(t *testing.T) {
	db, err := Open(t.TempDir() + "/p.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var limit int64
	if err := db.QueryRow("PRAGMA journal_size_limit").Scan(&limit); err != nil || limit != 16<<20 {
		t.Fatalf("journal_size_limit = %d %v", limit, err)
	}
	if err := db.Checkpoint(t.Context()); err != nil {
		t.Fatal(err)
	}
}
