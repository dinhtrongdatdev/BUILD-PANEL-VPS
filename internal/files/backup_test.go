package files

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func tarNames(t *testing.T, b []byte) string {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var names []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
	}
	sort.Strings(names)
	return strings.Join(names, " ")
}

func TestWriteBackupExcludesAndRestores(t *testing.T) {
	m, dir := newFM(t)
	area := filepath.Join(dir, "www", "wwwroot")
	for name, content := range map[string]string{
		"shop/index.php":              "<?php",
		"shop/app.log":                "log",
		"shop/node_modules/x/y.js":    "js",
		"shop/storage/logs/today.txt": "keep? no",
		"shop/storage/app/a.txt":      "keep",
		"blog/index.html":             "hi",
	} {
		p := filepath.Join(area, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	st, err := m.WriteBackup(&buf, []string{"/www/wwwroot/shop", "/www/wwwroot/blog"},
		[]string{"node_modules", "*.log", "storage/logs"})
	if err != nil {
		t.Fatal(err)
	}
	got := tarNames(t, buf.Bytes())
	want := "blog/ blog/index.html shop/ shop/index.php shop/storage/ shop/storage/app/ shop/storage/app/a.txt"
	if got != want {
		t.Fatalf("archive:\n got %s\nwant %s", got, want)
	}
	if st.Files != 3 || st.Bytes != int64(len("<?php")+len("keep")+len("hi")) {
		t.Fatalf("stats %+v", st)
	}

	if _, err := m.WriteBackup(io.Discard, []string{"/etc"}, nil); err == nil {
		t.Error("a source outside the area was accepted")
	}
	if _, err := m.WriteBackup(io.Discard, []string{"/www/wwwroot"}, nil); err == nil {
		t.Error("the whole area as one source was accepted")
	}
	if _, err := m.WriteBackup(io.Discard, []string{"/www/wwwroot/shop"}, []string{"[x"}); err == nil {
		t.Error("a bad pattern was accepted")
	}

	// Restore into another folder.
	f, err := os.CreateTemp(t.TempDir(), "b-*.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.Write(buf.Bytes())
	res, err := m.RestoreArchive(f, int64(buf.Len()), "/www/wwwroot/restored", false)
	if err != nil || res.Files != 3 {
		t.Fatalf("%+v %v", res, err)
	}
	if b, err := os.ReadFile(filepath.Join(area, "restored", "shop", "storage", "app", "a.txt")); err != nil || string(b) != "keep" {
		t.Fatalf("%q %v", b, err)
	}
}

func TestWriteBackupFollowsNoLink(t *testing.T) {
	m, _, _ := neighbours(t)
	var buf bytes.Buffer
	if _, err := m.WriteBackup(&buf, []string{"/www/wwwroot/a"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := tarNames(t, buf.Bytes()); strings.Contains(got, "secret") {
		t.Fatalf("followed a link out: %s", got)
	}
}
