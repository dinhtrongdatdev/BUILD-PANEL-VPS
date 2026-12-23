package files

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"vpanel/internal/rpc"
)

func newFM(t *testing.T) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	m, err := New(filepath.Join(dir, "www"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	return m, dir
}

func code(err error) string {
	var e *rpc.Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err == nil {
		return ""
	}
	return "?" + err.Error()
}

func put(t *testing.T, m *Manager, dir, name, content string) {
	t.Helper()
	if _, err := m.Upload(dir, name, true, strings.NewReader(content)); err != nil {
		t.Fatalf("upload %s/%s: %v", dir, name, err)
	}
}

func get(t *testing.T, m *Manager, p string) string {
	t.Helper()
	r, err := m.Read(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return r.Content
}

func TestRel(t *testing.T) {
	good := map[string]string{
		"":                       "wwwroot",
		"/www/wwwroot":           "wwwroot",
		"/www/wwwroot/":          "wwwroot",
		"/www/wwwroot/a":         "wwwroot/a",
		"/www/wwwroot/a/b/":      "wwwroot/a/b",
		"/www/wwwroot/.env":      "wwwroot/.env",
		"/www/wwwroot/a b/c.txt": "wwwroot/a b/c.txt",
	}
	for in, want := range good {
		if got, err := Rel(in); err != nil || got != want {
			t.Errorf("Rel(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"/", "/www", "/www/.recycle", "/www/.recycle/x", "/etc/passwd", "/www/wwwroot2",
		"/www/wwwroot/../etc", "/www/wwwroot/a/../../etc", "/www/wwwroot//a", "/www/wwwroot/./a", "relative",
		"/www/wwwroot/a\x00b", "/www/wwwroot/a\nb"} {
		if got, err := Rel(in); err == nil {
			t.Errorf("Rel(%q) accepted as %q", in, got)
		}
	}
}

func TestBasicOperations(t *testing.T) {
	m, _ := newFM(t)
	if _, err := m.Mkdir("/www/wwwroot/site"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Mkdir("/www/wwwroot/site"); code(err) != "exists" {
		t.Fatalf("mkdir twice: %v", err)
	}
	put(t, m, "/www/wwwroot/site", "index.html", "<h1>hi</h1>")
	if _, err := m.Upload("/www/wwwroot/site", "index.html", false, strings.NewReader("x")); code(err) != "exists" {
		t.Fatalf("upload without overwrite: %v", err)
	}
	for _, bad := range []string{"", ".", "..", "a/b", `a\b`, "a\nb", strings.Repeat("x", 300)} {
		if _, err := m.Upload("/www/wwwroot/site", bad, true, strings.NewReader("x")); err == nil {
			t.Errorf("upload name %q accepted", bad)
		}
	}
	if _, err := m.Upload("/www/wwwroot/nope", "x.txt", true, strings.NewReader("x")); err == nil {
		t.Error("upload into a missing directory accepted")
	}

	// The editor round trip with conflict detection.
	r, _ := m.Read("/www/wwwroot/site/index.html")
	if _, err := m.Write(&rpc.FileWriteReq{Path: r.Path, Content: "v2", ExpectMTimeMs: r.MTimeMs}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Write(&rpc.FileWriteReq{Path: r.Path, Content: "v3", ExpectMTimeMs: r.MTimeMs - 1000}); code(err) != "conflict" {
		t.Fatalf("stale save: %v", err)
	}
	if _, err := m.Write(&rpc.FileWriteReq{Path: r.Path, Content: "x", Create: true}); code(err) != "exists" {
		t.Fatalf("create over an existing file: %v", err)
	}
	if _, err := m.Write(&rpc.FileWriteReq{Path: "/www/wwwroot/site/new.txt", Content: "x"}); code(err) != "not_found" {
		t.Fatalf("save to a missing file without create: %v", err)
	}
	if _, err := m.Write(&rpc.FileWriteReq{Path: "/www/wwwroot/site/new.txt", Content: "new", Create: true}); err != nil {
		t.Fatal(err)
	}
	if get(t, m, "/www/wwwroot/site/index.html") != "v2" || get(t, m, "/www/wwwroot/site/new.txt") != "new" {
		t.Fatal("contents")
	}
	// Binary and oversized files are refused by the editor.
	put(t, m, "/www/wwwroot/site", "logo.png", "\x89PNG\x00\x01")
	if _, err := m.Read("/www/wwwroot/site/logo.png"); code(err) != "binary" {
		t.Fatalf("binary read: %v", err)
	}
	put(t, m, "/www/wwwroot/site", "big.log", strings.Repeat("a", maxEditBytes+1))
	if _, err := m.Read("/www/wwwroot/site/big.log"); code(err) != "too_large" {
		t.Fatalf("large read: %v", err)
	}
	// An ELF upload becomes executable.
	put(t, m, "/www/wwwroot/site", "server", "\x7fELF....")
	if e, _ := m.Entry("/www/wwwroot/site/server"); !e.Executable && os.PathSeparator == '/' {
		t.Errorf("program not executable: %+v", e)
	}

	// Rename, copy, move.
	if _, err := m.Rename("/www/wwwroot/site/new.txt", "notes.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Rename("/www/wwwroot/site/notes.txt", "../escape.txt"); err == nil {
		t.Fatal("rename out of the directory accepted")
	}
	if _, err := m.Rename("/www/wwwroot", "x"); err == nil {
		t.Fatal("renaming the root accepted")
	}
	m.Mkdir("/www/wwwroot/backup")
	if err := m.Copy(&rpc.FileTransferReq{Sources: []string{"/www/wwwroot/site"}, Dest: "/www/wwwroot/backup"}); err != nil {
		t.Fatal(err)
	}
	if get(t, m, "/www/wwwroot/backup/site/notes.txt") != "new" {
		t.Fatal("copy content")
	}
	if err := m.Copy(&rpc.FileTransferReq{Sources: []string{"/www/wwwroot/site"}, Dest: "/www/wwwroot/backup"}); code(err) != "exists" {
		t.Fatalf("copy over an existing entry: %v", err)
	}
	if err := m.Copy(&rpc.FileTransferReq{Sources: []string{"/www/wwwroot/site"}, Dest: "/www/wwwroot/site"}); err == nil {
		t.Fatal("copying a directory into itself accepted")
	}
	if err := m.Move(&rpc.FileTransferReq{Sources: []string{"/www/wwwroot/backup"}, Dest: "/www/wwwroot/backup/site"}); err == nil {
		t.Fatal("moving a directory into its own child accepted")
	}
	if err := m.Move(&rpc.FileTransferReq{Sources: []string{"/www/wwwroot/site/notes.txt"}, Dest: "/www/wwwroot"}); err != nil {
		t.Fatal(err)
	}
	if get(t, m, "/www/wwwroot/notes.txt") != "new" || m.Exists("/www/wwwroot/site/notes.txt") {
		t.Fatal("move")
	}

	// Listing: directories first.
	l, err := m.List("/www/wwwroot")
	if err != nil || len(l.Entries) != 3 || l.Entries[0].Type != "dir" || l.Entries[2].Name != "notes.txt" || l.Parent != "" {
		t.Fatalf("list: %+v %v", l, err)
	}
	if res, err := m.Search("/www/wwwroot", "NOTES"); err != nil || len(res.Entries) != 2 {
		t.Fatalf("search: %+v %v", res, err)
	}
	if sz, err := m.Size("/www/wwwroot/site"); err != nil || sz.Files != 4 || sz.Bytes == 0 {
		t.Fatalf("size: %+v %v", sz, err)
	}

	// Permissions: no setuid, no going outside.
	if err := m.Chmod(&rpc.FileChmodReq{Paths: []string{"/www/wwwroot/site/server"}, Mode: "4755"}); err == nil {
		t.Fatal("setuid accepted")
	}
	if err := m.Chmod(&rpc.FileChmodReq{Paths: []string{"/www/wwwroot/site"}, Mode: "750", Recursive: true}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "8", "999", "77777", "rwx"} {
		if _, err := parseMode(bad); err == nil {
			t.Errorf("mode %q accepted", bad)
		}
	}
}

func TestTrash(t *testing.T) {
	m, _ := newFM(t)
	m.Mkdir("/www/wwwroot/a")
	put(t, m, "/www/wwwroot/a", "x.txt", "keep me")
	if err := m.Delete(&rpc.FileDeleteReq{Paths: []string{"/www/wwwroot/a/x.txt"}}); err != nil {
		t.Fatal(err)
	}
	if m.Exists("/www/wwwroot/a/x.txt") {
		t.Fatal("still there after delete")
	}
	bin, err := m.Trash()
	if err != nil || len(bin.Items) != 1 || bin.Items[0].Name != "x.txt" || bin.Items[0].OrigDir != "/www/wwwroot/a" {
		t.Fatalf("trash: %+v %v", bin, err)
	}
	// The bin cannot be reached by path.
	if _, err := m.List("/www/.recycle"); err == nil {
		t.Fatal("recycle bin reachable")
	}
	// Restoring onto something that now exists is refused.
	put(t, m, "/www/wwwroot/a", "x.txt", "newer")
	if err := m.Restore(bin.Items[0].ID); code(err) != "exists" {
		t.Fatalf("restore over an existing file: %v", err)
	}
	m.Delete(&rpc.FileDeleteReq{Paths: []string{"/www/wwwroot/a/x.txt"}, Permanent: true})
	if err := m.Restore(bin.Items[0].ID); err != nil {
		t.Fatal(err)
	}
	if get(t, m, "/www/wwwroot/a/x.txt") != "keep me" {
		t.Fatal("restored content")
	}
	// Restoring re-creates a deleted parent.
	m.Delete(&rpc.FileDeleteReq{Paths: []string{"/www/wwwroot/a/x.txt"}})
	m.Delete(&rpc.FileDeleteReq{Paths: []string{"/www/wwwroot/a"}, Permanent: true})
	bin, _ = m.Trash()
	if err := m.Restore(bin.Items[0].ID); err != nil || get(t, m, "/www/wwwroot/a/x.txt") != "keep me" {
		t.Fatalf("restore into a missing folder: %v", err)
	}
	for _, bad := range []string{"", "../../etc", "x", "20261206101010-zzzzzzzz"} {
		if err := m.Restore(bad); err == nil {
			t.Errorf("restore id %q accepted", bad)
		}
	}
	// Old entries expire; Purge("") empties everything.
	m.Delete(&rpc.FileDeleteReq{Paths: []string{"/www/wwwroot/a/x.txt"}})
	m.now = func() time.Time { return time.Now().Add(TrashKeep + time.Hour) }
	if n, err := m.PurgeOld(); err != nil || n != 1 {
		t.Fatalf("purge old: %d %v", n, err)
	}
	m.now = time.Now
	put(t, m, "/www/wwwroot/a", "y.txt", "y")
	m.Delete(&rpc.FileDeleteReq{Paths: []string{"/www/wwwroot/a/y.txt"}})
	if err := m.Purge(""); err != nil {
		t.Fatal(err)
	}
	if bin, _ := m.Trash(); len(bin.Items) != 0 {
		t.Fatalf("bin not empty: %+v", bin.Items)
	}
	if err := m.Delete(&rpc.FileDeleteReq{Paths: []string{"/www/wwwroot"}}); err == nil {
		t.Fatal("deleting the root accepted")
	}
}

// Links inside the area must never become a way out of it.
func TestSymlinksCannotEscape(t *testing.T) {
	m, dir := newFM(t)
	outside := filepath.Join(dir, "outside")
	os.MkdirAll(outside, 0o755)
	os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0o644)
	area := filepath.Join(dir, "www", "wwwroot")
	if err := os.Symlink(outside, filepath.Join(area, "out")); err != nil {
		t.Skip("symlinks are not available here: ", err)
	}
	os.Symlink(filepath.Join(outside, "secret"), filepath.Join(area, "secret-link"))

	if _, err := m.Read("/www/wwwroot/out/secret"); err == nil {
		t.Error("read through a link to outside")
	}
	if _, err := m.Read("/www/wwwroot/secret-link"); err == nil {
		t.Error("read of a link to an outside file")
	}
	if _, err := m.Upload("/www/wwwroot/out", "x", true, strings.NewReader("x")); err == nil {
		t.Error("upload through a link to outside")
	}
	if _, _, _, err := m.Download("/www/wwwroot/out/secret"); err == nil {
		t.Error("download through a link to outside")
	}
	if _, err := m.Write(&rpc.FileWriteReq{Path: "/www/wwwroot/out/new", Content: "x", Create: true}); err == nil {
		t.Error("write through a link to outside")
	}
	if err := m.Chmod(&rpc.FileChmodReq{Paths: []string{"/www/wwwroot/secret-link"}, Mode: "777"}); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(filepath.Join(outside, "secret")); st.Mode().Perm() == 0o777 {
		t.Error("chmod followed a link to outside")
	}
	if err := m.Delete(&rpc.FileDeleteReq{Paths: []string{"/www/wwwroot/out"}, Permanent: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "secret")); err != nil {
		t.Error("deleting a link removed what it pointed to")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 1 {
		t.Errorf("something was written outside: %v", entries)
	}
}

type ent struct {
	name, data, link string
	mode             os.FileMode
}

func mkZip(t *testing.T, es ...ent) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range es {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		switch {
		case e.link != "":
			h.SetMode(os.ModeSymlink | 0o777)
		case strings.HasSuffix(e.name, "/"):
			h.SetMode(os.ModeDir | 0o755)
		case e.mode != 0:
			h.SetMode(e.mode)
		default:
			h.SetMode(0o644)
		}
		w, _ := zw.CreateHeader(h)
		if e.link != "" {
			w.Write([]byte(e.link))
		} else {
			w.Write([]byte(e.data))
		}
	}
	zw.Close()
	return buf.Bytes()
}

func mkTarGz(t *testing.T, es ...ent) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range es {
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.data)), Typeflag: tar.TypeReg}
		switch {
		case e.link != "":
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, e.link, 0
		case strings.HasSuffix(e.name, "/"):
			h.Typeflag, h.Mode, h.Size = tar.TypeDir, 0o755, 0
		case e.mode != 0:
			h.Mode = int64(e.mode)
		}
		tw.WriteHeader(h)
		if h.Typeflag == tar.TypeReg {
			tw.Write([]byte(e.data))
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestExtractAndCompress(t *testing.T) {
	m, dir := newFM(t)
	m.Mkdir("/www/wwwroot/app")
	zipData := mkZip(t,
		ent{name: "server", data: "\x7fELF", mode: 0o755},
		ent{name: "web/"},
		ent{name: `web\css\site.css`, data: "body{}"},
		ent{name: "./web/index.html", data: "<h1>v1</h1>"},
		ent{name: ".env", data: "A=1"},
		ent{name: "link", link: "/etc/passwd"},
	)
	put(t, m, "/www/wwwroot/app", "bundle.zip", string(zipData))
	res, err := m.Extract(&rpc.FileExtractReq{Path: "/www/wwwroot/app/bundle.zip"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Files != 4 || len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0], "link") {
		t.Fatalf("extract: %+v", res)
	}
	made := func(kinds ...string) []rpc.FileMade {
		out := []rpc.FileMade{}
		for i := 0; i < len(kinds); i += 2 {
			out = append(out, rpc.FileMade{Path: "/www/wwwroot/app/" + kinds[i], Kind: kinds[i+1]})
		}
		return out
	}
	if res.Written != 4 || !reflect.DeepEqual(res.Made, made("server", "new", "web", "new", ".env", "new")) {
		t.Fatalf("what the extraction made: %+v", res)
	}
	if get(t, m, "/www/wwwroot/app/web/css/site.css") != "body{}" || get(t, m, "/www/wwwroot/app/.env") != "A=1" {
		t.Fatal("extracted content")
	}
	if e, _ := m.Entry("/www/wwwroot/app/server"); !e.Executable && os.PathSeparator == '/' {
		t.Error("execute bit lost")
	}
	// Again, without overwrite: everything kept and listed as skipped.
	m.Write(&rpc.FileWriteReq{Path: "/www/wwwroot/app/web/index.html", Content: "edited"})
	res, err = m.Extract(&rpc.FileExtractReq{Path: "/www/wwwroot/app/bundle.zip"})
	if err != nil || len(res.Skipped) != 5 || get(t, m, "/www/wwwroot/app/web/index.html") != "edited" {
		t.Fatalf("extract without overwrite: %+v %v", res, err)
	}
	if res.Written != 0 || len(res.Made) != 0 {
		t.Fatalf("nothing was written: %+v", res)
	}
	// A folder that was there and got a file back is changed, not new.
	if err := m.Delete(&rpc.FileDeleteReq{Paths: []string{"/www/wwwroot/app/web/css", "/www/wwwroot/app/.env"}}); err != nil {
		t.Fatal(err)
	}
	res, err = m.Extract(&rpc.FileExtractReq{Path: "/www/wwwroot/app/bundle.zip"})
	if err != nil || res.Written != 2 || !reflect.DeepEqual(res.Made, made("web", "changed", ".env", "new")) {
		t.Fatalf("what a partial extraction made: %+v %v", res, err)
	}
	res, err = m.Extract(&rpc.FileExtractReq{Path: "/www/wwwroot/app/bundle.zip", Overwrite: true})
	if err != nil || get(t, m, "/www/wwwroot/app/web/index.html") != "<h1>v1</h1>" {
		t.Fatalf("extract with overwrite: %+v %v", res, err)
	}
	if res.Written != 4 || !reflect.DeepEqual(res.Made, made("server", "replaced", "web", "changed", ".env", "replaced")) {
		t.Fatalf("what an extraction over it made: %+v", res)
	}
	// Into a new folder, from a tar.gz.
	put(t, m, "/www/wwwroot/app", "b.tar.gz", string(mkTarGz(t, ent{name: "./"}, ent{name: "./a/b.txt", data: "b"})))
	if _, err := m.Extract(&rpc.FileExtractReq{Path: "/www/wwwroot/app/b.tar.gz", Dest: "/www/wwwroot/other/deep"}); err != nil {
		t.Fatal(err)
	}
	if get(t, m, "/www/wwwroot/other/deep/a/b.txt") != "b" {
		t.Fatal("tar.gz content")
	}

	// Archives that try to get out are refused before writing anything.
	for name, data := range map[string][]byte{
		"zip ..":       mkZip(t, ent{name: "../../escape", data: "x"}),
		"zip buried":   mkZip(t, ent{name: "a/../../../escape", data: "x"}),
		"zip absolute": mkZip(t, ent{name: "/escape", data: "x"}),
		"zip drive":    mkZip(t, ent{name: `C:\escape`, data: "x"}),
		"tar ..":       mkTarGz(t, ent{name: "../escape", data: "x"}),
		"tar absolute": mkTarGz(t, ent{name: "/escape", data: "x"}),
	} {
		put(t, m, "/www/wwwroot/app", "evil.bin", string(data))
		if _, err := m.Extract(&rpc.FileExtractReq{Path: "/www/wwwroot/app/evil.bin", Dest: "/www/wwwroot/app/x"}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && info.Name() == "escape" {
			t.Errorf("an archive wrote %s", p)
		}
		return nil
	})
	if _, err := m.Extract(&rpc.FileExtractReq{Path: "/www/wwwroot/app/web/index.html"}); err == nil {
		t.Error("a non-archive was extracted")
	}

	// Compress, then read it back.
	for _, name := range []string{"pack.zip", "pack.tar.gz"} {
		e, err := m.Compress(&rpc.FileCompressReq{Paths: []string{"/www/wwwroot/app/web", "/www/wwwroot/app/.env"}, Dest: "/www/wwwroot/" + name})
		if err != nil || e.Size == 0 {
			t.Fatalf("compress %s: %+v %v", name, e, err)
		}
		if _, err := m.Extract(&rpc.FileExtractReq{Path: "/www/wwwroot/" + name, Dest: "/www/wwwroot/check-" + name}); err != nil {
			t.Fatal(err)
		}
		if get(t, m, "/www/wwwroot/check-"+name+"/web/index.html") != "<h1>v1</h1>" || get(t, m, "/www/wwwroot/check-"+name+"/.env") != "A=1" {
			t.Fatalf("%s round trip", name)
		}
	}
	if _, err := m.Compress(&rpc.FileCompressReq{Paths: []string{"/www/wwwroot/app"}, Dest: "/www/wwwroot/pack.zip"}); code(err) != "exists" {
		t.Fatalf("compress over an existing file: %v", err)
	}
	if _, err := m.Compress(&rpc.FileCompressReq{Paths: []string{"/www/wwwroot/app"}, Dest: "/www/wwwroot/pack.rar"}); err == nil {
		t.Fatal("unsupported archive name accepted")
	}

	// A folder downloads as a zip.
	body, name, size, err := m.Download("/www/wwwroot/app/web")
	if err != nil || name != "web.zip" || size != -1 {
		t.Fatalf("download dir: %q %d %v", name, size, err)
	}
	raw, _ := io.ReadAll(body)
	body.Close()
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(zr.File) < 3 {
		t.Fatalf("downloaded zip: %v", err)
	}
}

func TestCleanEntry(t *testing.T) {
	for in, want := range map[string]string{
		"web/index.html": "web/index.html", "./web/x": "web/x", "web/": "web",
		`web\css\a.css`: "web/css/a.css", ".": "", "": "", ".env": ".env",
	} {
		if got, err := cleanEntry(in); err != nil || got != want {
			t.Errorf("cleanEntry(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"..", "../a", "a/../b", "/a", "a//b", `C:\x`, "a\x00b", strings.Repeat("a/", 60) + "x"} {
		if got, err := cleanEntry(in); err == nil {
			t.Errorf("cleanEntry(%q) accepted as %q", in, got)
		}
	}
}
