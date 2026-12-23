package core

import (
	"context"
	"testing"

	"vpanel/internal/rpc"
)

func TestRedisScopes(t *testing.T) {
	h := newHarness(t)
	ctx, c, call := context.Background(), h.core, &rpc.Call{}
	if _, err := c.projectsCreate(ctx, call, &rpc.ProjectSettings{Name: "shop", Exec: "/www/wwwroot/shop/server", Port: 9100}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []*rpc.SiteSettings{
		{Name: "blog", Domains: []string{"blog.vn"}, Kind: "static"}, {Name: "news", Domains: []string{"news.vn"}, Kind: "static"},
		{Name: "web", Domains: []string{"shop.vn"}, Kind: "project", Project: "shop"},
	} {
		if _, err := c.sitesCreate(ctx, call, s); err != nil {
			t.Fatal(err)
		}
	}
	// Without a user or a prefix there is no scope: never "everything".
	for _, sc := range []rpc.RedisScope{{Project: "shop"}, {Site: "blog"}, {Site: "nope"}, {Project: "nope"}, {Project: "shop", Site: "blog"}} {
		if a, err := c.redisAccess(ctx, sc); err == nil {
			t.Errorf("%+v: %+v", sc, a)
		}
	}
	if _, err := c.redisUserSet(ctx, call, &rpc.RedisUserSetReq{Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	if a, err := c.redisAccess(ctx, rpc.RedisScope{Project: "shop"}); err != nil || a.User != "shop" || a.Prefix != "shop:" {
		t.Errorf("%+v %v", a, err)
	}
	set := func(site, p string) error {
		_, err := c.sitesRedis(ctx, call, &rpc.SiteRedisReq{Name: site, Prefix: p})
		return err
	}
	for _, bad := range []string{"shop:", "sh", "shop:x", "a b", "*"} {
		if set("blog", bad) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if set("web", "web:") == nil {
		t.Error("a project's website has its project's keys")
	}
	if err := set("blog", "blog_"); err != nil {
		t.Fatal(err)
	}
	if set("news", "blog_n") == nil {
		t.Error("two websites share keys")
	}
	if a, err := c.redisAccess(ctx, rpc.RedisScope{Site: "blog"}); err != nil || a.User != "" || a.Prefix != "blog_" {
		t.Errorf("%+v %v", a, err)
	}
	if _, err := c.redisUserSet(ctx, call, &rpc.RedisUserSetReq{Name: "shop", Prefix: "blog_x"}); err == nil {
		t.Error("a project took a website's keys")
	}
	if _, err := c.redisKeysDelete(ctx, call, &rpc.RedisKeysDeleteReq{}); err == nil {
		t.Error("deleting nothing in particular")
	}
	if err := set("blog", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.redisAccess(ctx, rpc.RedisScope{Site: "blog"}); err == nil {
		t.Error("the prefix is still there")
	}
}

func TestKeyText(t *testing.T) {
	for in, want := range map[string]string{"shop:é": "shop:é", "a\xffb": `a\xffb`, "a\x00": `a\x00`, "\ufffd": "\ufffd", "a\nb": `a\x0ab`, "\u202e": `\u202e`} {
		if got := keyText(in, false); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	if keyText("a\nb", true) != "a\nb" {
		t.Error("lines")
	}
}
