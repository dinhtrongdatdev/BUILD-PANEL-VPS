package files

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSecretMode(t *testing.T) {
	for name, want := range map[string]fs.FileMode{
		".env": 0o640, ".env.local": 0o640, ".env.production": 0o640,
		".env.example": 0o644, ".environment": 0o644, "app.env": 0o644, "index.html": 0o644,
	} {
		if got := secretMode(name, 0o644, 1001); got != want {
			t.Errorf("%s: %o, want %o", name, got, want)
		}
	}
	// A root-owned .env stays readable: the app runs as someone else.
	if got := secretMode(".env", 0o644, 0); got != 0o644 {
		t.Errorf("root's .env: %o", got)
	}
}

func perm(t *testing.T, p string) fs.FileMode {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

func TestHideSecretsAndShared(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no unix modes")
	}
	base := t.TempDir()
	m, err := New(base, false)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	dir, outside := filepath.Join(base, "wwwroot", "app"), filepath.Join(base, "outside")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(dir, ".env"), filepath.Join(dir, "main.js"), outside} {
		if err := os.WriteFile(p, []byte("A=1"), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chmod(p, 0o644)
	}
	_ = os.Chmod(dir, 0o755)
	// A link called .env is not followed.
	if err := os.Symlink(outside, filepath.Join(dir, ".env.local")); err != nil {
		t.Fatal(err)
	}
	if err := m.HideSecrets("/www/wwwroot/app", os.Getuid()+1); err != nil || perm(t, filepath.Join(dir, ".env")) != 0o644 {
		t.Fatalf("another account's file was changed (%v)", err)
	}
	if err := m.HideSecrets("/www/wwwroot/app", os.Getuid()); err != nil {
		t.Fatal(err)
	}
	if perm(t, filepath.Join(dir, ".env")) != 0o640 || perm(t, filepath.Join(dir, "main.js")) != 0o644 || perm(t, outside) != 0o644 {
		t.Error("only .env itself must be closed")
	}
	if err := m.SetShared("/www/wwwroot/app", false); err != nil || perm(t, dir) != 0o750 {
		t.Errorf("closed: %v %o", err, perm(t, dir))
	}
	if err := m.SetShared("/www/wwwroot/app", true); err != nil || perm(t, dir) != 0o755 {
		t.Errorf("open: %v %o", err, perm(t, dir))
	}
	if err := m.SetShared("/www/wwwroot", false); err == nil || !strings.Contains(err.Error(), "wwwroot") {
		t.Errorf("the area itself: %v", err)
	}
}
