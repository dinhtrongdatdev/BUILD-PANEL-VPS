package core

import (
	"context"
	"strings"
	"testing"

	"vpanel/internal/rpc"
)

func TestNodeProjects(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}

	p, err := c.projectsCreate(ctx, call, &rpc.ProjectSettings{Name: "shop", Runtime: "node", Node: "24",
		Dir: "/www/wwwroot/shop", Port: 8083, Writable: []string{"data", ".next/cache"}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Status.State != "no_binary" || !strings.Contains(p.Status.ExecProblem, "chưa có code") || p.NodeCode == nil ||
		p.NodeCode.Files != 0 || p.App != "start" || p.NodeVersion != "" {
		t.Fatalf("a new project waits for its code: %+v %+v", p.Status, p.NodeCode)
	}
	list := func(runtime string) int {
		l, err := c.projectsList(ctx, call, &rpc.ProjectListReq{Runtime: runtime})
		if err != nil {
			t.Fatal(err)
		}
		if l.Defaults.Nodes == nil {
			t.Error("nodes must be a list")
		}
		return len(l.Projects)
	}
	if list("") != 0 || list("python") != 0 || list("node") != 1 || list("all") != 1 {
		t.Fatal("the project is listed with the wrong kind")
	}
	uses := c.folderUses(ctx)
	if len(uses) != 1 || uses[0].Kind != "node" {
		t.Fatalf("folder uses: %+v", uses)
	}

	// Only a Node.js project installs Node.js packages.
	if _, err := c.projectsCreate(ctx, call, &rpc.ProjectSettings{Name: "api", Exec: "/www/wwwroot/api/server", Port: 8081}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.projectsNodeInstall(ctx, call, &rpc.ProjectNameReq{Name: "api"}); err == nil {
		t.Fatal("installing Node.js packages for a Go project")
	}

	info, err := c.nodeInfo(ctx, call, &rpc.Empty{})
	if err != nil || len(info.Installed) != 0 || len(info.Available) == 0 {
		t.Fatalf("info: %+v %v", info, err)
	}
	for _, v := range []string{"", "20", "24; rm", "latest", "../24"} {
		if _, err := c.nodeInstall(ctx, call, &rpc.NodeVersionReq{Version: v}); err == nil {
			t.Errorf("install %q accepted", v)
		}
	}
	if _, err := c.nodeUninstall(ctx, call, &rpc.NodeVersionReq{Version: "24"}); err == nil {
		t.Fatal("uninstalling a version that is not there")
	}
}

func TestShellProjects(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}
	p, err := c.projectsCreate(ctx, call, &rpc.ProjectSettings{Name: "rusty", Runtime: "node", Start: "shell",
		Command: "./target/release/rusty", BuildCmd: "cargo build --release", Dir: "/www/wwwroot/rusty", Port: 8084})
	if err != nil || p.Command != "./target/release/rusty" || p.BuildCmd != "cargo build --release" {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := c.projectsNodeInstall(ctx, call, &rpc.ProjectNameReq{Name: "rusty"}); err == nil {
		t.Fatal("Node.js packages for a project without Node.js")
	}
	// What the command may run, and what the app could have planted.
	s := rpc.ProjectSettings{Runtime: "node", Start: "shell", Dir: "/www/wwwroot/rusty", Writable: []string{"data"}}
	dir := c.apps.ExecPath(s.Dir)
	own := c.ownProgram(s)
	for exe, want := range map[string]bool{
		dir + "/target/release/rusty": true, "/usr/bin/bash": true, "/opt/vpanel/node/v24.24.0/bin/node": true,
		dir + "/data/miner": false, "/tmp/miner": false, "/dev/shm/x": false, dir + "x/app": false,
	} {
		if own(exe) != want {
			t.Errorf("own(%s) = %v", exe, !want)
		}
	}
}
