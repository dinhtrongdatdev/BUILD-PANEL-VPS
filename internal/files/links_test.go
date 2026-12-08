package files

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"vpanel/internal/rpc"
)

// Two top-level folders side by side: "a" belongs to a project that was
// broken into, "b" to its neighbour. The project in "a" has put a link to
// the neighbour's folder among its own files.
func neighbours(t *testing.T) (m *Manager, area, secret string) {
	t.Helper()
	m, dir := newFM(t)
	area = filepath.Join(dir, "www", "wwwroot")
	for _, d := range []string{"a/releases/1", "b/private"} {
		if err := os.MkdirAll(filepath.Join(area, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	secret = filepath.Join(area, "b", "private", "secret.db")
	for p, content := range map[string]string{
		secret:                              "neighbour's secret",
		filepath.Join(area, "a", "app.txt"): "mine",
		filepath.Join(area, "a", "releases", "1", "index.txt"): "release 1",
	} {
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join("..", "b"), filepath.Join(area, "a", "cache")); err != nil {
		t.Skip("symlinks are not available here: ", err)
	}
	// A link that stays inside its own folder, as deploy tools make them.
	if err := os.Symlink(filepath.Join("releases", "1"), filepath.Join(area, "a", "current")); err != nil {
		t.Fatal(err)
	}
	return m, area, secret
}

func zipNames(t *testing.T, r io.Reader) string {
	t.Helper()
	raw, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	return strings.Join(names, " ")
}

// What is done to a folder must not reach what a link in it points to.
func TestLinksAreNotFollowedIntoOtherFolders(t *testing.T) {
	m, area, secret := neighbours(t)
	before, err := os.Stat(secret)
	if err != nil {
		t.Fatal(err)
	}
	const A = "/www/wwwroot/a"

	// "Select all, compress": the link is one of the selected entries.
	if _, err := m.Compress(&rpc.FileCompressReq{Paths: []string{A + "/app.txt", A + "/cache", A + "/releases"}, Dest: A + "/all.zip"}); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(area, "a", "all.zip"))
	if err != nil {
		t.Fatal(err)
	}
	names := zipNames(t, f)
	f.Close()
	if strings.Contains(names, "secret") || strings.Contains(names, "cache") {
		t.Errorf("zip of the selection holds the neighbour's files: %s", names)
	}
	if !strings.Contains(names, "app.txt") || !strings.Contains(names, "releases/1/index.txt") {
		t.Errorf("zip of the selection lacks the folder's own files: %s", names)
	}

	if _, err := m.Compress(&rpc.FileCompressReq{Paths: []string{A + "/cache", A + "/app.txt"}, Dest: A + "/all.tar.gz"}); err != nil {
		t.Fatal(err)
	}
	f, err = os.Open(filepath.Join(area, "a", "all.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	names = ""
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		names += h.Name + " "
	}
	f.Close()
	if strings.Contains(names, "secret") || !strings.Contains(names, "app.txt") {
		t.Errorf("tar.gz of the selection: %s", names)
	}

	// Downloading the whole folder as a zip.
	body, _, _, err := m.Download(A)
	if err != nil {
		t.Fatal(err)
	}
	names = zipNames(t, body)
	body.Close()
	if strings.Contains(names, "secret") {
		t.Errorf("download of the folder holds the neighbour's files: %s", names)
	}

	// A copied link is a link again, not a copy of what it points to.
	if _, err := m.Mkdir(A + "/bak"); err != nil {
		t.Fatal(err)
	}
	if err := m.Copy(&rpc.FileTransferReq{Sources: []string{A + "/cache", A + "/releases"}, Dest: A + "/bak"}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(filepath.Join(area, "a", "bak", "cache")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the copy of a link is not a link: %v %v", fi, err)
	}
	if b, _ := os.ReadFile(filepath.Join(area, "a", "bak", "releases", "1", "index.txt")); string(b) != "release 1" {
		t.Errorf("the folder's own tree was not copied: %q", b)
	}

	// Size and search stay in the folder.
	sz, err := m.Size(A)
	if err != nil {
		t.Fatal(err)
	}
	// Five directories (releases, releases/1, bak and the copy of releases
	// in it) and eight other entries: app.txt, the two archives, index.txt
	// and its copy, and three links (cache, current, the copy of cache).
	// Anything of the neighbour's would add to both.
	if sz.Dirs != 5 || sz.Files != 8 {
		t.Errorf("size counted %d directories and %d files, want 5 and 8", sz.Dirs, sz.Files)
	}
	found, err := m.Search(A, "secret")
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Entries) != 0 {
		t.Errorf("search in the folder found the neighbour's file: %+v", found.Entries)
	}
	all, err := m.Search("/www/wwwroot", "secret")
	if err != nil || len(all.Entries) != 1 || all.Entries[0].Path != "/www/wwwroot/b/private/secret.db" {
		t.Errorf("search from the top: %+v %v", all, err)
	}

	// A recursive change of mode or owner does not reach the neighbour.
	// 777 keeps the directories open to a test that does not run as root.
	// Windows only knows "read-only", which 444 sets.
	mode, want := "777", os.FileMode(0o777)
	if runtime.GOOS == "windows" {
		mode, want = "444", 0o444
	}
	if err := m.Chmod(&rpc.FileChmodReq{Paths: []string{A}, Mode: mode, Recursive: true}); err != nil {
		t.Fatal(err)
	}
	// It did go through the folder itself...
	if fi, err := os.Stat(filepath.Join(area, "a", "releases", "1", "index.txt")); err != nil || fi.Mode().Perm() != want {
		t.Errorf("chmod -R did not reach the folder's own files: %v %v", fi, err)
	}
	if err := m.Chown([]string{A}, os.Getuid(), os.Getgid(), true); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(secret)
	if err != nil {
		t.Fatal(err)
	}
	if after.Mode() != before.Mode() {
		t.Errorf("chmod -R reached the neighbour's file: %v -> %v", before.Mode(), after.Mode())
	}
	if b, _ := os.ReadFile(secret); string(b) != "neighbour's secret" {
		t.Errorf("the neighbour's file changed: %q", b)
	}
}

// A path that goes through a link out of its top-level folder is refused,
// one through a link that stays inside is not.
func TestPathsThroughLinks(t *testing.T) {
	m, area, secret := neighbours(t)
	const A = "/www/wwwroot/a"
	const through = A + "/cache/private"

	if _, err := m.List(A + "/cache"); err == nil {
		t.Error("a link to another folder was listed as a directory")
	}
	checks := map[string]error{}
	_, checks["list"] = m.List(through)
	_, checks["read"] = m.Read(through + "/secret.db")
	_, checks["write"] = m.Write(&rpc.FileWriteReq{Path: through + "/secret.db", Content: "x"})
	_, checks["create"] = m.Write(&rpc.FileWriteReq{Path: through + "/new.txt", Content: "x", Create: true})
	_, checks["upload"] = m.Upload(through, "up.txt", true, strings.NewReader("x"))
	_, checks["mkdir"] = m.Mkdir(through + "/dir")
	// MkdirAll goes through no link at all: it says the name is taken.
	if err := m.MkdirAll(through + "/x/y"); err == nil {
		t.Error("mkdirall through a link to another folder")
	}
	_, checks["rename"] = m.Rename(through+"/secret.db", "renamed")
	checks["delete"] = m.Delete(&rpc.FileDeleteReq{Paths: []string{through + "/secret.db"}, Permanent: true})
	checks["chmod"] = m.Chmod(&rpc.FileChmodReq{Paths: []string{through + "/secret.db"}, Mode: "777"})
	checks["copy from"] = m.Copy(&rpc.FileTransferReq{Sources: []string{through + "/secret.db"}, Dest: A})
	checks["copy to"] = m.Copy(&rpc.FileTransferReq{Sources: []string{A + "/app.txt"}, Dest: through})
	checks["move to"] = m.Move(&rpc.FileTransferReq{Sources: []string{A + "/app.txt"}, Dest: through})
	_, _, _, checks["download"] = m.Download(through + "/secret.db")
	_, checks["compress"] = m.Compress(&rpc.FileCompressReq{Paths: []string{through + "/secret.db"}, Dest: A + "/x.zip"})
	_, checks["compress to"] = m.Compress(&rpc.FileCompressReq{Paths: []string{A + "/app.txt"}, Dest: through + "/x.zip"})
	_, checks["search"] = m.Search(through, "secret")
	_, checks["size"] = m.Size(through)
	for what, err := range checks {
		if code(err) != "link" {
			t.Errorf("%s through a link to another folder: %q, want the link refusal", what, code(err))
		}
	}
	if b, _ := os.ReadFile(secret); string(b) != "neighbour's secret" {
		t.Errorf("the neighbour's file changed: %q", b)
	}
	if entries, _ := os.ReadDir(filepath.Join(area, "b", "private")); len(entries) != 1 {
		t.Errorf("something was put into the neighbour's folder: %v", entries)
	}

	// Extraction into a link to another folder.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("planted.txt")
	w.Write([]byte("x"))
	zw.Close()
	if _, err := m.Upload(A, "p.zip", true, &buf); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Extract(&rpc.FileExtractReq{Path: A + "/p.zip", Dest: A + "/cache"}); err == nil {
		t.Error("extracted into a link to another folder")
	}
	if _, err := os.Stat(filepath.Join(area, "b", "planted.txt")); err == nil {
		t.Error("extraction wrote into the neighbour's folder")
	}

	// The link that stays inside its folder keeps working.
	r, err := m.Read(A + "/current/index.txt")
	if err != nil || r.Content != "release 1" {
		t.Errorf("read through a link inside the folder: %+v %v", r, err)
	}
	if _, err := m.Write(&rpc.FileWriteReq{Path: A + "/current/new.txt", Content: "new", Create: true}); err != nil {
		t.Errorf("write through a link inside the folder: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(area, "a", "releases", "1", "new.txt")); string(b) != "new" {
		t.Errorf("the write through the inner link did not land in the release: %q", b)
	}
}

// A directory that became a link after it was looked at is not entered:
// this is what a project does while a recursive operation is busy elsewhere
// in its folder.
func TestEnterRefusesWhatReplacedADirectory(t *testing.T) {
	m, area, _ := neighbours(t)
	a, err := m.root.OpenRoot(filepath.Join("wwwroot", "a"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	seen, err := a.Lstat("releases")
	if err != nil {
		t.Fatal(err)
	}
	sub, ok, err := enter(a, "releases", seen)
	if err != nil || !ok {
		t.Fatalf("a directory that did not change: ok=%v err=%v", ok, err)
	}
	sub.Close()

	// Now the swap: the directory is moved away, a link takes its name.
	dir := filepath.Join(area, "a")
	if err := os.Rename(filepath.Join(dir, "releases"), filepath.Join(dir, "releases.old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "b"), filepath.Join(dir, "releases")); err != nil {
		t.Fatal(err)
	}
	if sub, ok, _ := enter(a, "releases", seen); ok {
		sub.Close()
		t.Error("entered a link to another folder that replaced the directory")
	}
	// Another directory under the old name is not the one that was seen.
	os.Remove(filepath.Join(dir, "releases"))
	if err := os.Mkdir(filepath.Join(dir, "releases"), 0o755); err != nil {
		t.Fatal(err)
	}
	if sub, ok, _ := enter(a, "releases", seen); ok {
		sub.Close()
		t.Error("entered a different directory that replaced the one seen")
	}
	// A link is never a directory to enter, whatever it points to.
	link, err := a.Lstat("current")
	if err != nil {
		t.Fatal(err)
	}
	if sub, ok, _ := enter(a, "current", link); ok {
		sub.Close()
		t.Error("entered a link")
	}
}
