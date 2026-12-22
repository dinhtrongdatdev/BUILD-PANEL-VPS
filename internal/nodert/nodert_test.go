package nodert

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type testLog struct{ strings.Builder }

func (l *testLog) Printf(f string, a ...any) { fmt.Fprintf(&l.Builder, f+"\n", a...) }

func TestVersions(t *testing.T) {
	for in, want := range map[string]bool{"24": true, "22": true, "26": true, "20": false, "18": false, "24.1": false, "": false, "v24": false, "../": false} {
		if ValidMajor(in) != want {
			t.Errorf("ValidMajor(%q) = %v", in, !want)
		}
	}
	if MajorOf("24.24.0") != "24" || MajorOf("v22.1.0") != "22" || Bin("24") != "/opt/vpanel/node/24/bin" {
		t.Fatal("MajorOf, Bin")
	}
	if !Newer("24.10.0", "24.9.3") || Newer("24.9.3", "26.0.0") {
		t.Fatal("Newer")
	}
}

func TestParseIndex(t *testing.T) {
	js := `[
	 {"version":"v27.1.0","files":["linux-x64"],"lts":false},
	 {"version":"v26.15.1","files":["linux-arm64"],"lts":"Lithium"},
	 {"version":"v24.9.0","files":["linux-arm64","linux-x64"],"lts":"Krypton"},
	 {"version":"v24.24.0","files":["linux-arm64","linux-x64"],"lts":"Krypton"},
	 {"version":"v24.0.0","files":["linux-x64"],"lts":false},
	 {"version":"v22.23.1","files":["linux-x64","src"],"lts":"Jod"},
	 {"version":"v20.20.0","files":["linux-x64"],"lts":"Iron"},
	 {"version":"v24.99.0/../x","files":["linux-x64"],"lts":"Krypton"}
	]`
	if got, want := parseIndex([]byte(js), "x64"), []string{"24.24.0", "22.23.1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("x64: %v", got)
	}
	if got, want := parseIndex([]byte(js), "arm64"), []string{"26.15.1", "24.24.0"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("arm64: %v", got)
	}
	if parseIndex([]byte("<html>"), "x64") != nil {
		t.Fatal("garbage must give nothing")
	}
}

type entry struct {
	name, body, link string
	mode             int64
}

func archive(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: e.mode, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		if e.link != "" {
			h.Typeflag, h.Linkname = tar.TypeSymlink, e.link
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(e.body))
	}
	tw.Close()
	zw.Close()
	return buf.Bytes()
}

func needSymlinks(t *testing.T) {
	t.Helper()
	if err := os.Symlink("x", filepath.Join(t.TempDir(), "l")); err != nil {
		t.Skip("this machine cannot make symbolic links")
	}
}

func TestInstall(t *testing.T) {
	needSymlinks(t)
	version, corrupt := "v24.23.0", false
	mux := http.NewServeMux()
	mux.HandleFunc("/index.json", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `[{"version":%q,"files":["linux-x64"],"lts":"Krypton"}]`, version)
	})
	mux.HandleFunc("/{version}/{file}", func(w http.ResponseWriter, r *http.Request) {
		name := "node-" + version + "-linux-x64"
		tgz := archive(t, entry{name: name + "/bin/node", body: "node " + version, mode: 0o755},
			entry{name: name + "/lib/node_modules/npm/bin/npm-cli.js", body: "npm", mode: 0o755},
			entry{name: name + "/share/man/man1/node.1", body: "man", mode: 0o644},
			entry{name: name + "/bin/npm", link: "../lib/node_modules/npm/bin/npm-cli.js"})
		if r.PathValue("file") == "SHASUMS256.txt" {
			sum := sha256.Sum256(tgz)
			fmt.Fprintf(w, "%s  other.tar.gz\n%s  %s.tar.gz\n", strings.Repeat("0", 64), hex.EncodeToString(sum[:]), name)
			return
		}
		if corrupt {
			tgz = append(tgz, 'x')
		}
		_, _ = w.Write(tgz)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	m := New(nil, "amd64", false)
	m.Dir, m.URL = filepath.Join(t.TempDir(), "vpanel", "node"), srv.URL
	ctx, log := context.Background(), &testLog{}
	if err := m.Install(ctx, log, "24"); err != nil {
		t.Fatal(err)
	}
	if got := m.Installed(); len(got) != 1 || got[0] != (Version{"24.23.0", "24"}) || m.Full("22") != "" {
		t.Fatalf("installed: %+v", got)
	}
	if b, err := os.ReadFile(filepath.Join(m.Dir, "24", "bin", "npm")); err != nil || string(b) != "npm" {
		t.Fatalf("npm link: %q %v", b, err)
	}
	if exists(filepath.Join(m.Dir, "24", "share")) {
		t.Error("man pages unpacked")
	}
	// The shell's node, npm and npx.
	m.LinkDir = filepath.Join(t.TempDir(), "bin")
	if d, f := m.Default(); d != "" || f {
		t.Fatalf("default before: %q %v", d, f)
	}
	if err := m.SetDefault("24"); err != nil {
		t.Fatal(err)
	}
	if d, f := m.Default(); d != "24" || f {
		t.Fatalf("default: %q %v", d, f)
	}
	if b, err := os.ReadFile(filepath.Join(m.LinkDir, "npm")); err != nil || string(b) != "npm" {
		t.Fatalf("npm through the link: %q %v", b, err)
	}
	if exists(filepath.Join(m.LinkDir, "corepack")) {
		t.Error("a link to a program the release does not have")
	}
	if err := m.SetDefault("22"); err == nil {
		t.Error("a version that is not installed became the default")
	}
	if err := m.SetDefault(""); err != nil || exists(filepath.Join(m.LinkDir, "node")) {
		t.Fatalf("removing the links: %v", err)
	}
	// Someone else's node is never replaced.
	_ = os.WriteFile(filepath.Join(m.LinkDir, "node"), []byte("theirs"), 0o755)
	if d, f := m.Default(); d != "" || !f {
		t.Fatalf("foreign: %q %v", d, f)
	}
	if err := m.SetDefault("24"); err == nil {
		t.Error("someone else's node was replaced")
	}
	if b, _ := os.ReadFile(filepath.Join(m.LinkDir, "node")); string(b) != "theirs" {
		t.Error("someone else's node changed")
	}
	_ = os.Remove(filepath.Join(m.LinkDir, "node"))
	if err := m.Install(ctx, log, "22"); err == nil {
		t.Error("a version nodejs.org does not list was installed")
	}

	// A damaged download leaves the installed release alone.
	version, corrupt, m.avail, m.availAt = "v24.24.0", true, nil, m.availAt.AddDate(-1, 0, 0)
	if err := m.Install(ctx, log, "24"); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("damaged download: %v", err)
	}
	if m.Full("24") != "24.23.0" {
		t.Fatal("the installed release was lost")
	}
	// The update switches over, keeps the old release until Prune.
	corrupt = false
	if err := m.Install(ctx, log, "24"); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(m.Dir, "v24.23.0")
	if m.Full("24") != "24.24.0" || !exists(old) {
		t.Fatal("update")
	}
	if err := m.Prune("24"); err != nil || exists(old) || m.Full("24") != "24.24.0" {
		t.Fatalf("prune: %v", err)
	}
	if ents, _ := os.ReadDir(m.Dir); len(ents) != 2 {
		t.Errorf("leftovers: %v", ents)
	}
	if err := m.Uninstall(log, "24"); err != nil || len(m.Installed()) != 0 {
		t.Fatalf("uninstall: %v", err)
	}
	if ents, _ := os.ReadDir(m.Dir); len(ents) != 0 {
		t.Errorf("leftovers: %v", ents)
	}
}

func TestUnpackStaysInside(t *testing.T) {
	for name, e := range map[string]entry{
		"dots":     {name: "node/bin/../../../evil", body: "x", mode: 0o644},
		"absolute": {name: "/etc/evil", body: "x", mode: 0o644},
	} {
		d := t.TempDir()
		tgz := filepath.Join(d, "a.tar.gz")
		_ = os.WriteFile(tgz, archive(t, e), 0o600)
		_ = unpack(tgz, filepath.Join(d, "in", "tree"))
		_ = os.Mkdir(filepath.Join(d, "in"), 0o755)
		_ = unpack(tgz, filepath.Join(d, "in", "tree"))
		for _, p := range []string{"evil", "in/evil", "in/tree/evil"} {
			if exists(filepath.Join(d, p)) {
				t.Errorf("%s: wrote %s", name, p)
			}
		}
	}
	needSymlinks(t)
	d := t.TempDir()
	tgz := filepath.Join(d, "a.tar.gz")
	_ = os.WriteFile(tgz, archive(t, entry{name: "node/lib", link: d}, entry{name: "node/lib/evil", body: "x", mode: 0o644}), 0o600)
	if err := unpack(tgz, filepath.Join(d, "tree")); err == nil || exists(filepath.Join(d, "evil")) {
		t.Fatalf("wrote through a link: %v", err)
	}
}

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestInspect(t *testing.T) {
	dir := t.TempDir()
	if c := Inspect(filepath.Join(dir, "missing"), nil); c.Files != 0 || c.Manifest || c.Scripts == nil {
		t.Fatalf("missing folder: %+v", c)
	}
	// The folders made for the app to write are not code.
	_ = os.MkdirAll(filepath.Join(dir, "data"), 0o755)
	_ = os.MkdirAll(filepath.Join(dir, ".next", "cache"), 0o755)
	if c := Inspect(dir, nil); c.Files != 0 {
		t.Fatalf("empty folders: %+v", c)
	}
	write(t, dir, "package.json", "\ufeff"+`{"scripts":{"start":"next start","build":"next build"},"dependencies":{"next":"16","react":"19"},
		"engines":{"node":">=22"},"packageManager":"pnpm@10.1.0+sha512.ab"}`)
	write(t, dir, ".next/BUILD_ID", "x")
	c := Inspect(dir, nil)
	if c.Files != 2 || !c.Manifest || c.Deps != 2 || !c.HasScript("start") || c.HasScript("dev") || c.Engines != ">=22" ||
		c.Modules || !c.NeedsInstall() || c.Lock != "" || c.Entry != "" {
		t.Fatalf("next: %+v", c)
	}
	write(t, dir, "node_modules/next/package.json", "{}")
	write(t, dir, "pnpm-lock.yaml", "")
	write(t, dir, "dist/main.js", "")
	c = Inspect(dir, []string{"dist/main", "--port", "1"})
	if !c.Modules || c.NeedsInstall() || c.Lock != "pnpm-lock.yaml" || c.Entry != "dist/main" || !c.EntryFound || c.Files != 4 {
		t.Fatalf("installed: %+v", c)
	}
	if c := Inspect(dir, []string{"gone.js"}); c.Entry != "gone.js" || c.EntryFound {
		t.Fatalf("missing entry: %+v", c)
	}
	for _, args := range [][]string{{"--import", "x"}, {"../x.js"}, {"/etc/x.js"}} {
		if c := Inspect(dir, args); c.Entry != "" {
			t.Errorf("%v: entry %q", args, c.Entry)
		}
	}
	// One odd field does not hide the others; a broken file is no manifest.
	write(t, dir, "package.json", `{"scripts":{"start":"x"},"dependencies":[],"engines":"node","packageManager":5}`)
	if c := Inspect(dir, nil); !c.Manifest || !c.HasScript("start") || c.Deps != 0 {
		t.Fatalf("odd fields: %+v", c)
	}
	write(t, dir, "package.json", `{"scripts":`)
	if Inspect(dir, nil).Manifest {
		t.Fatal("broken package.json accepted")
	}
}

func TestInspectFollowsNoLinkOut(t *testing.T) {
	needSymlinks(t)
	dir, out := t.TempDir(), t.TempDir()
	write(t, out, "secret.json", `{"scripts":{"leak":"x"}}`)
	_ = os.Symlink(filepath.Join(out, "secret.json"), filepath.Join(dir, "package.json"))
	if c := Inspect(dir, nil); c.Manifest || len(c.Scripts) != 0 {
		t.Fatalf("read outside the project: %+v", c)
	}
}

func TestInstallCommand(t *testing.T) {
	for _, c := range []struct {
		lock, manager string
		noScripts     bool
		want          string
	}{
		{"package-lock.json", "", false, "npm ci --omit=dev"},
		{"package-lock.json", "", true, "npm ci --omit=dev --ignore-scripts"},
		{"", "", false, "npm install --omit=dev --no-package-lock"},
		{"pnpm-lock.yaml", "pnpm@10.1.0+sha512.ab", false, "npm exec --yes --package=pnpm@10.1.0 -- pnpm install --prod --frozen-lockfile"},
		{"pnpm-lock.yaml", "pnpm@10; rm -rf /", false, "npm exec --yes --package=pnpm@latest -- pnpm install --prod --frozen-lockfile"},
		{"yarn.lock", "", false, "npm exec --yes --package=yarn@1.22.22 -- yarn install --production --frozen-lockfile --non-interactive"},
		{"yarn.lock", "yarn@4.6.0", true, "npm exec --yes --package=@yarnpkg/cli-dist@4.6.0 -- yarn install --immutable"},
	} {
		got := strings.Join(installCommand(Code{Lock: c.lock, packageManager: c.manager}, c.noScripts), " ")
		if got != c.want {
			t.Errorf("%s %s: %s", c.lock, c.manager, got)
		}
	}
}

func TestUserSandbox(t *testing.T) {
	m := &Manager{Dir: Dir}
	a := strings.Join(m.userArgs(Project{User: "app-shop", Dir: "/www/wwwroot/shop", Node: "24", NoScripts: true}), " ")
	for _, want := range []string{"--uid=app-shop", "ReadWritePaths=/www/wwwroot/shop", "ProtectSystem=strict", "NoNewPrivileges=yes",
		"CapabilityBoundingSet=", "PATH=/opt/vpanel/node/24/bin:", "npm_config_nodedir=/opt/vpanel/node/24", "YARN_ENABLE_SCRIPTS=0"} {
		if !strings.Contains(a, want) {
			t.Errorf("project commands miss %s", want)
		}
	}
}
