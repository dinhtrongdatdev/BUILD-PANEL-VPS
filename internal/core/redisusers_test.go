package core

import (
	"context"
	"strings"
	"testing"

	"vpanel/internal/rpc"
)

func TestRedisUsers(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	call := &rpc.Call{}
	if _, err := c.redisUserSet(ctx, call, &rpc.RedisUserSetReq{Name: "nope"}); err == nil {
		t.Fatal("a user for a project that does not exist")
	}
	for _, name := range []string{"shop", "shopping"} {
		if _, err := c.projectsCreate(ctx, call, &rpc.ProjectSettings{Name: name, Exec: "/www/wwwroot/" + name + "/server", Port: 9100 + len(name)}); err != nil {
			t.Fatal(err)
		}
	}
	u, err := c.redisUserSet(ctx, call, &rpc.RedisUserSetReq{Name: "shop"})
	if err != nil || u.Prefix != "shop:" || len(u.Password) != 32 || !strings.HasPrefix(u.URL, "redis://shop:") {
		t.Fatalf("%+v %v", u, err)
	}
	// "shopping:" does not overlap "shop:", but "shop" would.
	if _, err := c.redisUserSet(ctx, call, &rpc.RedisUserSetReq{Name: "shopping", Prefix: "shop"}); err == nil {
		t.Fatal("overlapping prefixes accepted")
	}
	if _, err := c.redisUserSet(ctx, call, &rpc.RedisUserSetReq{Name: "shopping"}); err != nil {
		t.Fatal(err)
	}
	again, _ := c.redisUserSet(ctx, call, &rpc.RedisUserSetReq{Name: "shop"})
	if again.Password != u.Password {
		t.Fatal("the password changed without rotate")
	}
	rot, _ := c.redisUserSet(ctx, call, &rpc.RedisUserSetReq{Name: "shop", Rotate: true, SetEnv: true})
	if rot.Password == u.Password {
		t.Fatal("rotate kept the password")
	}
	p, _, _ := c.loadProject(ctx, "shop")
	env := map[string]string{}
	for _, e := range p.Env {
		env[e.Key] = e.Value
	}
	if env["REDIS_PASSWORD"] != rot.Password || env["REDIS_KEY_PREFIX"] != "shop:" || env["REDIS_URL"] != rot.URL {
		t.Fatalf("env: %v", env)
	}
	list, _ := c.redisUsers(ctx, call, &rpc.Empty{})
	if len(list.Users) != 2 || !list.Users[0].Project {
		t.Fatalf("list: %+v", list)
	}
	if _, err := c.projectsDelete(ctx, call, &rpc.ProjectNameReq{Name: "shopping"}); err != nil {
		t.Fatal(err)
	}
	if list, _ := c.redisUsers(ctx, call, &rpc.Empty{}); len(list.Users) != 1 {
		t.Fatalf("a deleted project's user stayed: %+v", list)
	}
}
