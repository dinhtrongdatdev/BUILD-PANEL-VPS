package goapp

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"debug/elf"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vpanel/internal/execx"
	"vpanel/internal/rpc"
)

// entry is one member of a test archive. A name ending in "/" is a directory.
type entry struct {
	name string
	data []byte
	mode os.FileMode // 0 = 0644, or 0755 for directories
	link string      // symlink target (makes the entry a symlink)
}

func mkZip(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		mode := e.mode
		switch {
		case e.link != "":
			mode = os.ModeSymlink | 0o777
		case strings.HasSuffix(e.name, "/"):
			mode = os.ModeDir | 0o755
		case mode == 0:
			mode = 0o644
		}
		h.SetMode(mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if e.link != "" {
			w.Write([]byte(e.link))
		} else {
			w.Write(e.data)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func mkTarGz(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.data)), Typeflag: tar.TypeReg, ModTime: time.Unix(1_800_000_000, 0)}
		switch {
		case e.link != "":
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, e.link, 0
		case strings.HasSuffix(e.name, "/"):
			h.Typeflag, h.Mode, h.Size = tar.TypeDir, 0o755, 0
		case e.mode != 0:
			h.Mode = int64(e.mode)
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			tw.Write(e.data)
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func bin(tail string) []byte { return fakeELF(elf.EM_X86_64, tail) }

func newProject(t *testing.T, writable ...string) (*Manager, rpc.ProjectSettings) {
	t.Helper()
	root := t.TempDir()
	if err := os.Symlink("x", filepath.Join(root, "probe")); err != nil {
		t.Skip("symlinks are not available here: ", err)
	}
	m := NewManager(execx.New(), filepath.Join(root, "apps"), "amd64", true)
	clock := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	m.now = func() time.Time { clock = clock.Add(time.Minute); return clock }
	s := settings()
	s.Writable = writable
	if err := Validate(&s, 2); err != nil {
		t.Fatal(err)
	}
	if err := m.Create(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	return m, s
}

func read(t *testing.T, parts ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		t.Fatalf("read %s: %v", filepath.Join(parts...), err)
	}
	return string(b)
}

func isLink(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.Mode()&os.ModeSymlink != 0
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestDeployArchiveWithStaticAndWritableDirs(t *testing.T) {
	m, s := newProject(t, "upload")
	ctx := context.Background()
	data := filepath.Join(m.Dir(s.Name), "data")
	if st, err := os.Stat(filepath.Join(data, "upload")); err != nil || !st.IsDir() {
		t.Fatal("a writable directory should exist as soon as the project does")
	}

	// A zipped folder, the way it usually comes: one top-level directory.
	v1 := mkZip(t,
		entry{name: "myapp/"},
		entry{name: "myapp/server", data: bin("v1"), mode: 0o755},
		entry{name: "myapp/web/"},
		entry{name: "myapp/web/index.html", data: []byte("<h1>v1</h1>")},
		entry{name: `myapp\web\css\site.css`, data: []byte("body{}")}, // backslashes, as some Windows tools write
		entry{name: "myapp/config.toml", data: []byte("mode = 'prod'")},
		entry{name: "myapp/upload/"},
		entry{name: "myapp/upload/seed.txt", data: []byte("seed")},
	)
	rel, notes, err := m.Upload(ctx, s, bytes.NewReader(v1))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if rel.Exec != "server" || rel.Files != 5 || !rel.Current || len(notes) != 0 {
		t.Fatalf("release: %+v notes=%v", rel, notes)
	}
	relDir := filepath.Join(m.Dir(s.Name), "releases", rel.ID)
	if exists(filepath.Join(relDir, "myapp")) {
		t.Fatal("the archive's single top-level folder was not flattened")
	}
	if !m.hasBinary(s.Name) || !strings.HasSuffix(read(t, m.Dir(s.Name), "current", appLink), "v1") {
		t.Fatal("the program link does not lead to the executable")
	}
	if st, _ := os.Stat(filepath.Join(relDir, "server")); st.Mode().Perm()&0o111 == 0 && filepath.Separator == '/' {
		t.Fatal("the executable lost its execute bit")
	}

	// Bundled directories and files appear in the working directory as links...
	for _, n := range []string{"web", "config.toml"} {
		if !isLink(filepath.Join(data, n)) {
			t.Errorf("%s should be a link into the release", n)
		}
	}
	if got := read(t, data, "web", "index.html"); got != "<h1>v1</h1>" {
		t.Fatalf("./web/index.html through the link: %q", got)
	}
	if got := read(t, data, "web", "css", "site.css"); got != "body{}" {
		t.Fatalf("nested file: %q", got)
	}
	// ...the program itself does not, and a writable directory is a real one, seeded once.
	if exists(filepath.Join(data, "server")) {
		t.Error("the executable was linked into the working directory")
	}
	if isLink(filepath.Join(data, "upload")) || read(t, data, "upload", "seed.txt") != "seed" {
		t.Fatal("upload should be a real directory seeded from the archive")
	}

	// The application writes: into its upload directory, and a directory of its own.
	os.WriteFile(filepath.Join(data, "upload", "photo.jpg"), []byte("user data"), 0o600)
	os.Mkdir(filepath.Join(data, "cache"), 0o700)
	os.WriteFile(filepath.Join(data, "cache", "x"), []byte("mine"), 0o600)

	// Second release, as tar.gz with "./" prefixes: web changed, config gone,
	// a different seed, and a "cache" directory that clashes with the app's.
	v2 := mkTarGz(t,
		entry{name: "./"},
		entry{name: "./server", data: bin("v2"), mode: 0o755},
		entry{name: "./web/"},
		entry{name: "./web/index.html", data: []byte("<h1>v2</h1>")},
		entry{name: "./upload/"},
		entry{name: "./upload/seed-v2.txt", data: []byte("new seed")},
		entry{name: "./cache/"},
		entry{name: "./cache/shipped", data: []byte("from archive")},
	)
	rel2, notes, err := m.Upload(ctx, s, bytes.NewReader(v2))
	if err != nil {
		t.Fatalf("second upload: %v", err)
	}
	if rel2.Files != 4 || len(notes) != 1 || !strings.Contains(notes[0], "cache") {
		t.Fatalf("second release: %+v notes=%v", rel2, notes)
	}
	if got := read(t, data, "web", "index.html"); got != "<h1>v2</h1>" {
		t.Fatalf("web did not switch with the release: %q", got)
	}
	if exists(filepath.Join(data, "config.toml")) {
		t.Error("link to a file the new release no longer has was left behind")
	}
	// What the application wrote survives, untouched and not overwritten.
	if read(t, data, "upload", "photo.jpg") != "user data" || read(t, data, "upload", "seed.txt") != "seed" {
		t.Fatal("the writable directory was disturbed by a deployment")
	}
	if exists(filepath.Join(data, "upload", "seed-v2.txt")) {
		t.Error("a later release re-seeded a writable directory that already had data")
	}
	if read(t, data, "cache", "x") != "mine" || exists(filepath.Join(data, "cache", "shipped")) {
		t.Fatal("the application's own directory was replaced by one from the archive")
	}

	// Rolling back switches the bundled files back too.
	if _, err := m.Activate(ctx, s, rel.ID); err != nil {
		t.Fatal(err)
	}
	if read(t, data, "web", "index.html") != "<h1>v1</h1>" || !isLink(filepath.Join(data, "config.toml")) {
		t.Fatal("rollback did not bring the first release's files back")
	}
	if read(t, data, "upload", "photo.jpg") != "user data" {
		t.Fatal("rollback touched the writable directory")
	}

	// Making a linked directory writable turns it into a real, seeded one.
	s.Writable = []string{"upload", "web"}
	if _, err := m.Apply(ctx, s); err != nil {
		t.Fatal(err)
	}
	if isLink(filepath.Join(data, "web")) || read(t, data, "web", "index.html") != "<h1>v1</h1>" {
		t.Fatal("web was not converted into a real directory")
	}
}

func TestArchiveExecutableSelection(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		exec    string
		entries []entry
		want    string // executable chosen, or "" for an error
		errHas  string
	}{
		{"single binary at the top", "", []entry{{name: "api", data: bin("")}, {name: "README.md", data: []byte("hi")}}, "api", ""},
		{"named in settings, nested", "bin/api", []entry{{name: "bin/api", data: bin("")}, {name: "web/x", data: []byte("x")}}, "bin/api", ""},
		{"several: prefer the project name", "", []entry{{name: "shop-api", data: bin("a")}, {name: "migrate", data: bin("b")}}, "shop-api", ""},
		{"several: none preferred", "", []entry{{name: "one", data: bin("a")}, {name: "two", data: bin("b")}}, "", "nhiều file thực thi"},
		{"several: settings decide", "two", []entry{{name: "one", data: bin("a")}, {name: "two", data: bin("b")}}, "two", ""},
		{"no executable", "", []entry{{name: "web/index.html", data: []byte("x")}}, "", "không tìm thấy file thực thi"},
		{"only a Windows build", "", []entry{{name: "app.exe", data: []byte("MZ.....")}, {name: "web/x", data: []byte("x")}}, "", "GOOS=linux"},
		{"wrong architecture", "", []entry{{name: "api", data: fakeELF(elf.EM_AARCH64, "")}}, "", "không tìm thấy file thực thi"},
		{"settings name a missing file", "nope", []entry{{name: "api", data: bin("")}}, "", "không thấy file thực thi"},
		{"settings name a non-binary", "run.sh", []entry{{name: "run.sh", data: []byte("#!/bin/sh")}, {name: "api", data: bin("")}}, "", "run.sh"},
	}
	for _, c := range cases {
		m, s := newProject(t)
		s.Exec = c.exec
		rel, _, err := m.Upload(ctx, s, bytes.NewReader(mkZip(t, c.entries...)))
		if c.want == "" {
			if err == nil || !strings.Contains(err.Error(), c.errHas) {
				t.Errorf("%s: err = %v, want one containing %q", c.name, err, c.errHas)
			}
			if rels := m.Releases(s.Name); len(rels) != 0 || m.hasBinary(s.Name) {
				t.Errorf("%s: a rejected upload left a release behind", c.name)
			}
			continue
		}
		if err != nil || rel.Exec != c.want {
			t.Errorf("%s: exec = %q err = %v, want %q", c.name, rel.Exec, err, c.want)
		}
	}
}

func TestArchiveCannotEscapeTheRelease(t *testing.T) {
	ctx := context.Background()
	ok := entry{name: "api", data: bin("")}
	bad := map[string][]byte{
		"zip: parent directory":   mkZip(t, ok, entry{name: "../evil", data: []byte("x")}),
		"zip: buried parent":      mkZip(t, ok, entry{name: "web/../../evil", data: []byte("x")}),
		"zip: absolute path":      mkZip(t, ok, entry{name: "/etc/cron.d/evil", data: []byte("x")}),
		"zip: drive letter":       mkZip(t, ok, entry{name: `C:\evil`, data: []byte("x")}),
		"zip: symlink":            mkZip(t, ok, entry{name: "web", link: "/etc"}),
		"zip: reserved name":      mkZip(t, ok, entry{name: ".vpanel-app", data: bin("x")}),
		"zip: duplicate member":   mkZip(t, ok, entry{name: "a.txt", data: []byte("1")}, entry{name: "a.txt", data: []byte("2")}),
		"zip: control character":  mkZip(t, ok, entry{name: "a\nb", data: []byte("x")}),
		"tar: parent directory":   mkTarGz(t, ok, entry{name: "../evil", data: []byte("x")}),
		"tar: absolute path":      mkTarGz(t, ok, entry{name: "/etc/evil", data: []byte("x")}),
		"tar: symlink":            mkTarGz(t, ok, entry{name: "web", link: "../../.."}),
		"empty archive":           mkZip(t),
		"gzip that is not a tar":  append([]byte{0x1f, 0x8b, 8, 0}, bytes.Repeat([]byte{0}, 40)...),
		"zip header, broken body": append([]byte("PK\x03\x04"), bytes.Repeat([]byte{7}, 60)...),
	}
	for name, archive := range bad {
		m, s := newProject(t)
		if _, _, err := m.Upload(ctx, s, bytes.NewReader(archive)); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if rels := m.Releases(s.Name); len(rels) != 0 {
			t.Errorf("%s: left a release behind", name)
		}
		// Nothing may appear outside the project's releases directory.
		for _, p := range []string{
			filepath.Join(m.Dir(s.Name), "evil"),
			filepath.Join(m.Dir(s.Name), "releases", "evil"),
			filepath.Join(m.Root, "evil"),
			filepath.Join(filepath.Dir(m.Root), "evil"),
		} {
			if exists(p) {
				t.Errorf("%s: wrote outside the release: %s", name, p)
			}
		}
		left, _ := os.ReadDir(filepath.Join(m.Dir(s.Name), "releases"))
		if len(left) != 0 {
			t.Errorf("%s: leftovers in releases/: %v", name, left)
		}
	}
}

// The data directory belongs to the application. It must not be able to use
// what it puts there to make the panel (root) write somewhere else.
func TestPlantedLinksCannotRedirectTheDeployer(t *testing.T) {
	ctx := context.Background()
	outside := t.TempDir()
	archive := mkZip(t,
		entry{name: "api", data: bin("")},
		entry{name: "web/index.html", data: []byte("x")},
		entry{name: "upload/seed.txt", data: []byte("seed")},
		entry{name: "logs/first.log", data: []byte("log")},
	)

	m, s := newProject(t)
	data := filepath.Join(m.Dir(s.Name), "data")
	// The app plants links where the next release's entries will go...
	os.Symlink(outside, filepath.Join(data, "web"))
	os.Symlink(outside, filepath.Join(data, "upload"))
	// ...including one dressed up to look like the panel's own, pointing out.
	os.Symlink("../current/../../../../"+filepath.Base(outside), filepath.Join(data, "logs"))
	s.Writable = []string{"upload", "logs"}

	_, notes, err := m.Upload(ctx, s, bytes.NewReader(archive))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Fatalf("the deployer wrote outside the data directory: %v", left)
	}
	if len(notes) == 0 {
		t.Error("the clash with the planted link went unreported")
	}
	// The look-alike link was replaced by a real directory inside data.
	if isLink(filepath.Join(data, "logs")) || read(t, data, "logs", "first.log") != "log" {
		t.Error("the look-alike link was not replaced by a real, seeded directory")
	}
}

func TestCleanEntry(t *testing.T) {
	good := map[string]string{
		"web/index.html":    "web/index.html",
		"./web/index.html":  "web/index.html",
		"web/":              "web",
		`web\css\a.css`:     "web/css/a.css",
		"././a":             "a",
		".":                 "",
		"./":                "",
		"":                  "",
		".env":              ".env",
		"a/b/c/d/e/f/g/h/i": "a/b/c/d/e/f/g/h/i",
	}
	for in, want := range good {
		if got, err := cleanEntry(in); err != nil || got != want {
			t.Errorf("cleanEntry(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"..", "../a", "a/../b", "a/..", "/a", "//a", "a//b", `C:\x`, "c:/x", "a\x00b", "a\nb",
		".vpanel-app", ".vpanel-release", ".vpanelx/y", strings.Repeat("a/", 30) + "x", strings.Repeat("x", 600)} {
		if got, err := cleanEntry(in); err == nil {
			t.Errorf("cleanEntry(%q) accepted as %q", in, got)
		}
	}
}
