package files

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPruneOld(t *testing.T) {
	m, dir := newFM(t)
	area := filepath.Join(dir, "www", "wwwroot")
	if err := os.MkdirAll(filepath.Join(area, "site", "logs", "old"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-10 * 24 * time.Hour)
	files := map[string]bool{ // name -> old
		"logs/a.log":     true,
		"logs/old/b.log": true,
		"logs/c.txt":     true,
		"logs/new.log":   false,
	}
	for name, isOld := range files {
		p := filepath.Join(area, "site", filepath.FromSlash(name))
		if err := os.WriteFile(p, []byte("12345"), 0o644); err != nil {
			t.Fatal(err)
		}
		if isOld {
			if err := os.Chtimes(p, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	n, size, err := m.PruneOld("/www/wwwroot/site/logs", time.Now().Add(-7*24*time.Hour), []string{"*.log"})
	if err != nil || n != 2 || size != 10 {
		t.Fatalf("n=%d size=%d err=%v", n, size, err)
	}
	for name, gone := range map[string]bool{"logs/a.log": true, "logs/old/b.log": true, "logs/c.txt": false, "logs/new.log": false} {
		_, err := os.Stat(filepath.Join(area, "site", filepath.FromSlash(name)))
		if gone != os.IsNotExist(err) {
			t.Errorf("%s: gone=%v, err=%v", name, gone, err)
		}
	}
	if _, _, err := m.PruneOld("/www/wwwroot", time.Now(), nil); err == nil {
		t.Error("the area itself was accepted")
	}
	if _, _, err := m.PruneOld("/www/wwwroot/site/logs/c.txt", time.Now(), nil); err == nil {
		t.Error("a file was accepted as the folder")
	}
	if _, _, err := m.PruneOld("/www/wwwroot/site", time.Now(), []string{"*.txt", "[bad"}); err == nil {
		t.Error("a bad pattern was accepted")
	}
	// Several patterns: any of them.
	n, _, err = m.PruneOld("/www/wwwroot/site/logs", time.Now().Add(-7*24*time.Hour), SplitPatterns(" *.txt, ,*.gz "))
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if _, err := os.Stat(filepath.Join(area, "site", "logs", "c.txt")); !os.IsNotExist(err) {
		t.Error("c.txt should be gone")
	}
}

func TestPruneOldStaysInside(t *testing.T) {
	m, _, secret := neighbours(t)
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(secret, old, old); err != nil {
		t.Fatal(err)
	}
	// a/cache is a link to ../b: the neighbour's old file must survive.
	if _, _, err := m.PruneOld("/www/wwwroot/a", time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(secret); err != nil {
		t.Fatal("followed a link out of the folder:", err)
	}
}
