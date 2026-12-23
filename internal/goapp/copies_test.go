package goapp

import (
	"slices"
	"strings"
	"testing"

	"vpanel/internal/rpc"
)

func TestCopies(t *testing.T) {
	s := rpc.ProjectSettings{Name: "shop", Port: 8081, CopyPorts: []int{20001, 20005},
		Args:    []string{"--port=8081", "-listen", "127.0.0.1:8081", "18081", "8081.5", "/data/8081"},
		Env:     []rpc.EnvVar{{Key: "ADDR", Value: ":8081"}, {Key: "PHONE", Value: "80810000"}},
		Command: "npx next start -p 8081"}
	all := Copies(s)
	if len(all) != 3 || all[0].Unit != "vpanel-app-shop.service" || all[2].Unit != "vpanel-app-shop.3.service" || all[2].Settings.Port != 20005 {
		t.Fatalf("%+v", all)
	}
	c := all[1].Settings
	if want := []string{"--port=20001", "-listen", "127.0.0.1:20001", "18081", "8081.5", "/data/8081"}; !slices.Equal(c.Args, want) {
		t.Errorf("args %v", c.Args)
	}
	if c.Env[0].Value != ":20001" || c.Env[1].Value != "80810000" || c.Command != "npx next start -p 20001" {
		t.Errorf("%+v %q", c.Env, c.Command)
	}
	if s.Args[0] != "--port=8081" || s.Env[0].Value != ":8081" {
		t.Error("the project's own settings changed")
	}
	if !strings.Contains(RenderEnv(c), "PORT=20001\n") {
		t.Error(RenderEnv(c))
	}
	if CanCopy(rpc.ProjectSettings{Runtime: RuntimePython, Start: StartGunicorn}) == "" || CanCopy(s) != "" ||
		CanCopy(rpc.ProjectSettings{Runtime: RuntimePython, Start: StartCommand}) != "" {
		t.Error("CanCopy")
	}
}
