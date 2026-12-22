package files

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestScanPHP(t *testing.T) {
	base := t.TempDir()
	m, err := New(base, false)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	site := filepath.Join(base, "wwwroot", "shop")
	put := func(rel, body string) {
		t.Helper()
		p := filepath.Join(site, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("index.php", "<?php echo 1;")
	put("uploads/a.jpg", "<?php not a php name")
	put("uploads/2026/shell.PHP", "GIF89a<?php eval($_POST['x']);")
	put("uploads/x.phtml", "<?= `id` ?>")
	put("uploads/plugin/index.php", "<?php\n// Silence is golden.\n")
	put("uploads/bad/index.php", "<?php @eval($_GET[1]);")
	put("uploads/notes.php", "just text")
	put("storage/framework/views/ab.php", "<?php echo e($title); ?>")
	put("storage/app/up.php", "<?php phpinfo();")
	put("wp-content/uploads/w.php7", "<?php echo 1;")

	dirs := []string{"wp-content/uploads", "uploads", "storage", "missing", "uploads/bad"}
	got, err := m.ScanPHP(context.Background(), "/www/wwwroot/shop", dirs, []string{"storage/framework"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"/www/wwwroot/shop/wp-content/uploads/w.php7",
		"/www/wwwroot/shop/uploads/2026/shell.PHP",
		"/www/wwwroot/shop/uploads/bad/index.php",
		"/www/wwwroot/shop/uploads/x.phtml",
		"/www/wwwroot/shop/storage/app/up.php",
	}
	if !reflect.DeepEqual(got.Files, want) || got.Total != len(want) || got.Partial {
		t.Fatalf("%+v", got)
	}

	if err := os.Remove(filepath.Join(site, "uploads", "x.phtml")); err != nil {
		t.Fatal(err)
	}
	if left := m.StillThere(got.Files); len(left) != 4 {
		t.Errorf("a deleted file is still reported: %v", left)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.ScanPHP(ctx, "/www/wwwroot/shop", dirs, nil); err == nil {
		t.Error("a cancelled scan went on")
	}
}

// Laravel's public/storage links to storage/app/public; a link that leaves
// the website's folder is not followed.
func TestScanPHPLinks(t *testing.T) {
	base := t.TempDir()
	m, err := New(base, false)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	top := filepath.Join(base, "wwwroot")
	for _, d := range []string{"shop/public", "shop/storage/app/public", "other"} {
		if err := os.MkdirAll(filepath.Join(top, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"shop/storage/app/public/s.php", "other/o.php"} {
		if err := os.WriteFile(filepath.Join(top, f), []byte("<?php phpinfo();"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join("..", "storage", "app", "public"), filepath.Join(top, "shop", "public", "storage")); err != nil {
		t.Skip("no symlinks here: ", err)
	}
	if err := os.Symlink(filepath.Join("..", "..", "other"), filepath.Join(top, "shop", "public", "uploads")); err != nil {
		t.Fatal(err)
	}
	got, err := m.ScanPHP(context.Background(), "/www/wwwroot/shop/public", []string{"storage", "uploads"}, nil)
	if err != nil || !reflect.DeepEqual(got.Files, []string{"/www/wwwroot/shop/public/storage/s.php"}) {
		t.Fatalf("%+v %v", got, err)
	}
	if left := m.StillThere(got.Files); len(left) != 1 {
		t.Errorf("a file behind the link is lost: %v", left)
	}
}
