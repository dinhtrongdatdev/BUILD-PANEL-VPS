package core

import (
	"context"
	"encoding/json"
	"testing"

	"vpanel/internal/rpc"
)

func TestUnitUseOf(t *testing.T) {
	for want, m := range map[string]map[string]string{
		"absent":   nil,
		"active":   {"LoadState": "loaded", "ActiveState": "active", "MemoryCurrent": "3145728"},
		"failed":   {"LoadState": "loaded", "ActiveState": "failed"},
		"inactive": {"LoadState": "loaded", "ActiveState": "inactive", "MemoryCurrent": "[not set]"},
	} {
		u := unitUseOf(m)
		if u.state != want || (want == "active") != (u.memMB == 3) {
			t.Errorf("%s: %+v", want, u)
		}
	}
	if u := unitUseOf(map[string]string{"LoadState": "not-found", "ActiveState": "inactive"}); u.state != "absent" {
		t.Errorf("not found: %+v", u)
	}
}

func TestFolderShared(t *testing.T) {
	c := newHarness(t).core
	ctx := context.Background()
	add := func(s rpc.ProjectSettings) {
		b, _ := json.Marshal(s)
		if _, err := c.db.ExecContext(ctx, "INSERT INTO projects(name, settings, created_at) VALUES(?, ?, 1)", s.Name, string(b)); err != nil {
			t.Fatal(err)
		}
	}
	a := rpc.ProjectSettings{Name: "a", Dir: "/www/wwwroot/a", Exec: "/www/wwwroot/a/server"}
	b := rpc.ProjectSettings{Name: "b", Dir: "/www/wwwroot/b", Exec: "/www/wwwroot/a/bin/server"}
	d := rpc.ProjectSettings{Name: "d", Dir: "/www/wwwroot/a-other"}
	add(a)
	add(d)
	check := func(s rpc.ProjectSettings, want bool, why string) {
		t.Helper()
		if got, err := c.folderShared(ctx, s); err != nil || got != want {
			t.Errorf("%s: %v %v", why, got, err)
		}
	}
	check(a, false, "its own program does not make a folder shared")
	add(b)
	check(a, true, "another project runs a program from it")
	check(b, false, "nobody needs b")
	for name, kind := range map[string]string{"st": "static", "ph": "php"} {
		s, _ := json.Marshal(rpc.SiteSettings{Name: name, Kind: kind, Root: "/www/wwwroot/b/public"})
		if _, err := c.db.ExecContext(ctx, "INSERT INTO sites(name, settings, created_at) VALUES(?, ?, 1)", name, string(s)); err != nil {
			t.Fatal(err)
		}
		if name == "ph" {
			check(b, true, "a PHP website lives in it")
		}
	}
	check(d, false, "a folder whose name only starts the same")
}
