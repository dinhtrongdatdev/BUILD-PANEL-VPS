package core

import (
	"context"
	"strings"
	"testing"

	"vpanel/internal/rpc"
)

func TestPythonProjects(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}

	if _, err := c.projectsCreate(ctx, call, &rpc.ProjectSettings{Name: "api", Exec: "/www/wwwroot/api/server", Port: 8081}); err != nil {
		t.Fatal(err)
	}
	p, err := c.projectsCreate(ctx, call, &rpc.ProjectSettings{Name: "blog", Runtime: "python", Python: "3.13",
		Dir: "/www/wwwroot/blog", Port: 8082, App: "app:app", Writable: []string{"data", "media"}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Status.State != "no_binary" || !strings.Contains(p.Status.ExecProblem, "Cài thư viện") || p.VenvPython != "" {
		t.Fatalf("a new Python project has no environment yet: %+v", p.Status)
	}
	// Its folder and writable folders are made, but hold no code yet.
	if p.Code == nil || *p.Code != (rpc.PythonCode{Entry: "app.py"}) {
		t.Fatalf("code of a new project: %+v", p.Code)
	}
	// Each menu lists its own kind.
	names := func(runtime string) string {
		l, err := c.projectsList(ctx, call, &rpc.ProjectListReq{Runtime: runtime})
		if err != nil {
			t.Fatal(err)
		}
		var n []string
		for _, p := range l.Projects {
			n = append(n, p.Name)
		}
		return strings.Join(n, ",")
	}
	if names("") != "api" || names("python") != "blog" || names("all") != "api,blog" {
		t.Fatalf("lists: go=%s python=%s all=%s", names(""), names("python"), names("all"))
	}
	if _, err := c.projectsList(ctx, call, &rpc.ProjectListReq{Runtime: "php"}); err == nil {
		t.Fatal("unknown runtime accepted")
	}
	// The folders it may write exist.
	for _, d := range []string{"data", "media"} {
		if e, err := c.fs.Entry("/www/wwwroot/blog/" + d); err != nil || e.Type != "dir" {
			t.Errorf("writable folder %s: %v", d, err)
		}
	}
	// A Go project has no packages to install.
	if _, err := c.projectsPyInstall(ctx, call, &rpc.ProjectNameReq{Name: "api"}); err == nil {
		t.Fatal("installing packages for a Go project")
	}

	info, err := c.pythonInfo(ctx, call, &rpc.Empty{})
	if err != nil || info.UV != "" || len(info.Installed) != 0 || len(info.Available) == 0 || info.UVWanted == "" {
		t.Fatalf("info: %+v %v", info, err)
	}
	for _, v := range []string{"", "3.9", "3.13; rm", "latest"} {
		if _, err := c.pythonInstall(ctx, call, &rpc.PythonVersionReq{Version: v}); err == nil {
			t.Errorf("install %q accepted", v)
		}
	}
	if _, err := c.pythonUninstall(ctx, call, &rpc.PythonVersionReq{Version: "3.13"}); err == nil {
		t.Fatal("uninstalling a version that is not there")
	}
}
