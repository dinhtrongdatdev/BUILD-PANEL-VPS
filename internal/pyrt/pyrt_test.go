package pyrt

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestVersions(t *testing.T) {
	for in, want := range map[string]bool{"3.13": true, "3.11": true, "3.15": true, "3.10": false, "2.7": false, "3.13.1": false, "3": false, "3.x": false} {
		if ValidMinor(in) != want {
			t.Errorf("ValidMinor(%q) = %v", in, !want)
		}
	}
	if MinorOf("3.13.1") != "3.13" || MinorOf("3") != "" {
		t.Fatal("MinorOf")
	}
	if !Newer("3.13.10", "3.13.9") || Newer("3.12.9", "3.13.0") || !Newer("3.14.0", "3.13.12") {
		t.Fatal("newer")
	}
}

func TestParseDownloads(t *testing.T) {
	js := `[
	 {"key":"cpython-3.15.0-linux-x86_64-gnu","version":"3.15.0"},
	 {"key":"cpython-3.15.0+freethreaded-linux-x86_64-gnu","version":"3.15.0"},
	 {"key":"cpython-3.14.2-linux-x86_64-gnu","version":"3.14.2"},
	 {"key":"cpython-3.14.1-linux-x86_64-gnu","version":"3.14.1"},
	 {"key":"cpython-3.13.11-linux-aarch64-gnu","version":"3.13.11"},
	 {"key":"cpython-3.10.19-linux-x86_64-gnu","version":"3.10.19"},
	 {"key":"pypy-3.11.13-linux-x86_64-gnu","version":"3.11.13"},
	 {"key":"cpython-3.12.12-linux-x86_64-musl","version":"3.12.12"}
	]`
	got := parseDownloads([]byte(js), "x86_64")
	if want := []string{"3.15.0", "3.14.2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if parseDownloads([]byte("not json"), "x86_64") != nil {
		t.Fatal("garbage must give nothing")
	}
}

func TestInstalledAndVenv(t *testing.T) {
	d := t.TempDir()
	for _, n := range []string{"cpython-3.13.1-linux-x86_64-gnu", "cpython-3.13.2-linux-x86_64-gnu", "cpython-3.12.8-linux-x86_64-gnu",
		"cpython-3.14.0+freethreaded-linux-x86_64-gnu", "cpython-3.10.5-linux-x86_64-gnu", ".lock", "cache"} {
		_ = os.MkdirAll(filepath.Join(d, n), 0o755)
	}
	m := &Manager{Arch: "amd64", PythonDir: d}
	got := m.Installed()
	if len(got) != 2 || got[0] != (Version{"3.13.2", "3.13"}) || got[1] != (Version{"3.12.8", "3.12"}) {
		t.Fatalf("installed: %+v", got)
	}
	if !m.IsInstalled("3.12") || m.IsInstalled("3.14") {
		t.Fatal("IsInstalled")
	}
	for cfg, want := range map[string]string{
		"home = /opt/vpanel/python/cpython-3.13-linux-x86_64-gnu/bin\nimplementation = CPython\nuv = 0.13.13\nversion_info = 3.13.2\ninclude-system-site-packages = false\n": "3.13.2",
		"home = /usr/bin\nversion = 3.12.3\n": "3.12.3",
		"version_info = 3.11.9.final.0\n":     "3.11.9",
		"nothing here\n":                      "",
	} {
		if got := parseVenvCfg(strings.NewReader(cfg)); got != want {
			t.Errorf("%q: %q, want %q", cfg, got, want)
		}
	}
	p := filepath.Join(d, "proj")
	_ = os.MkdirAll(filepath.Join(p, Venv), 0o755)
	_ = os.WriteFile(filepath.Join(p, Venv, "pyvenv.cfg"), []byte("version_info = 3.13.2\n"), 0o644)
	if VenvVersion(p) != "3.13.2" || VenvVersion(d) != "" {
		t.Fatal("VenvVersion")
	}
}

func TestUntar(t *testing.T) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, body := range map[string]string{"uv-x86_64-unknown-linux-gnu/uvx": "uvx", "uv-x86_64-unknown-linux-gnu/uv": "the uv binary"} {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(body))
	}
	tw.Close()
	zw.Close()
	b, err := untarFile(buf.Bytes(), "uv")
	if err != nil || string(b) != "the uv binary" {
		t.Fatalf("%q %v", b, err)
	}
	if _, err := untarFile(buf.Bytes(), "python"); err == nil {
		t.Fatal("a missing file must be an error")
	}
}

func TestUserSandbox(t *testing.T) {
	m := &Manager{PythonDir: "/opt/vpanel/python"}
	a := strings.Join(m.userArgs(Project{User: "app-shop", Dir: "/www/wwwroot/shop"}), " ")
	for _, want := range []string{"--uid=app-shop", "ReadWritePaths=/www/wwwroot/shop", "ProtectSystem=strict", "NoNewPrivileges=yes",
		"UV_PYTHON_DOWNLOADS=never", "UV_PROJECT_ENVIRONMENT=/www/wwwroot/shop/.venv", "CapabilityBoundingSet="} {
		if !strings.Contains(a, want) {
			t.Errorf("project commands miss %s", want)
		}
	}
}

func TestPatchFromPath(t *testing.T) {
	for in, want := range map[string]string{
		"/opt/vpanel/python/cpython-3.13.11-linux-x86_64-gnu/bin/python3.13": "3.13.11",
		"/opt/vpanel/python/cpython-3.13-linux-x86_64-gnu/bin/python3.13":    "",
		"/usr/bin/python3.12": "",
	} {
		if got := patchFromPath(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

func TestInspect(t *testing.T) {
	dir := t.TempDir()
	if c := Inspect(dir, "app:app", nil); c != (Code{Entry: "app.py"}) {
		t.Fatalf("empty folder: %+v", c)
	}
	os.MkdirAll(filepath.Join(dir, Venv, "bin"), 0o755)
	os.MkdirAll(filepath.Join(dir, "data"), 0o755)
	os.MkdirAll(filepath.Join(dir, "mysite"), 0o755)
	os.WriteFile(filepath.Join(dir, "mysite", "wsgi.py"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "pyproject.toml"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "requirements.txt"), nil, 0o644)
	c := Inspect(dir, "mysite.wsgi:application", nil)
	if c != (Code{Files: 3, Deps: "requirements.txt", Entry: "mysite/wsgi.py", EntryFound: true}) {
		t.Fatalf("django: %+v", c)
	}
	os.WriteFile(filepath.Join(dir, "uv.lock"), nil, 0o644)
	if c := Inspect(dir, "", []string{"./bot.py", "--fast"}); c.Deps != "uv.lock" || c.Entry != "bot.py" || c.EntryFound {
		t.Fatalf("command: %+v", c)
	}
	os.MkdirAll(filepath.Join(dir, "pkg"), 0o755)
	os.WriteFile(filepath.Join(dir, "pkg", "__init__.py"), nil, 0o644)
	if c := Inspect(dir, "pkg:create_app()", nil); c.Entry != "pkg/__init__.py" || !c.EntryFound {
		t.Fatalf("package: %+v", c)
	}
	for _, args := range [][]string{{"-m", "app"}, {"../x.py"}, {"/etc/x.py"}} {
		if c := Inspect(dir, "", args); c.Entry != "" {
			t.Errorf("%v: entry %q", args, c.Entry)
		}
	}
}
