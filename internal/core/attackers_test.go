package core

import (
	"context"
	"fmt"
	"testing"
	"time"

	"vpanel/internal/rpc"
)

func TestAttackersAndBulkBan(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	// Two attackers and an administrator who once mistyped.
	for i := 0; i < 3; i++ {
		_, _ = call[rpc.LoginReq, rpc.LoginResp](h, rpc.MAuthLogin, rpc.Meta{ClientIP: "198.51.100.20"}, &rpc.LoginReq{Username: "root", Password: "guess-guess-1"})
	}
	c.recordEvent(ctx, "198.51.100.21", "ssh_fail", "kết nối SSH thất bại; thử user: oracle, ubnt", 12)
	c.recordEvent(ctx, "198.51.100.21", "entrance_probe", "GET /wp-login.php", 5)
	c.recordEvent(ctx, "203.0.113.8", "ssh_fail", "kết nối SSH thất bại; thử user: root", 1)
	c.recordEvent(ctx, "203.0.113.8", "ssh_login", "đăng nhập SSH thành công: root", 1)

	list, err := c.attackers(ctx, nil, &rpc.AttackersReq{})
	if err != nil {
		t.Fatal(err)
	}
	if list.Total != 3 || list.Items[0].IP != "198.51.100.21" || list.Items[0].Total != 17 {
		t.Fatalf("list: %+v", list)
	}
	top := list.Items[0]
	if top.SSH != 12 || top.Probes != 5 || len(top.Users) != 2 || len(top.Paths) != 1 || top.Paths[0] != "GET /wp-login.php" {
		t.Fatalf("top row: %+v", top)
	}
	var admin rpc.AttackerRow
	for _, r := range list.Items {
		if r.IP == "203.0.113.8" {
			admin = r
		}
	}
	if !admin.Admin {
		t.Fatalf("the administrator's address is not marked: %+v", admin)
	}
	if got, _ := c.attackers(ctx, nil, &rpc.AttackersReq{Query: "198.51.100.2"}); got.Total != 2 {
		t.Fatalf("search: %+v", got)
	}
	if _, err := c.attackers(ctx, nil, &rpc.AttackersReq{Hours: 5}); err == nil {
		t.Fatal("an odd window was accepted")
	}
	if _, err := c.attackers(ctx, nil, &rpc.AttackersReq{Query: "1%"}); err == nil {
		t.Fatal("a LIKE wildcard was accepted")
	}

	d, err := c.attackerDetail(ctx, nil, &rpc.AttackerDetailReq{IP: "198.51.100.20"})
	if err != nil || d.Row.Panel != 3 || len(d.Events) != 3 || d.Events[0].Kind != "panel_fail" {
		t.Fatalf("detail: %+v %v", d, err)
	}

	me := &rpc.Call{Meta: rpc.Meta{ClientIP: "192.0.2.1"}}
	res, err := c.firewallBanMany(ctx, me, &rpc.BanManyReq{
		IPs: []string{"198.51.100.20", "198.51.100.21", "203.0.113.8", "192.0.2.1", "not-an-ip"}, Hours: 24, Reason: "quét"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Done != 2 || res.Results[2].OK || res.Results[3].OK || res.Results[4].OK {
		t.Fatalf("ban many: %+v", res)
	}
	list, _ = c.attackers(ctx, nil, &rpc.AttackersReq{})
	for _, r := range list.Items {
		if (r.IP == "203.0.113.8") == r.Banned {
			t.Fatalf("ban state of %s: %v", r.IP, r.Banned)
		}
	}
	un, err := c.firewallUnbanMany(ctx, me, &rpc.UnbanManyReq{IPs: []string{"198.51.100.20", "203.0.113.8"}})
	if err != nil || un.Done != 1 || un.Results[1].OK {
		t.Fatalf("unban many: %+v %v", un, err)
	}
}

func TestBanListPagesAndSearches(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	add := func(ip, reason string, until time.Duration) {
		if _, err := h.db.Exec("INSERT INTO bans(ip, addr, reason, until, count, created_at) VALUES(?, ?, ?, ?, 1, ?)",
			ip, ip, reason, h.now.Add(until).Unix(), h.now.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 120; i++ {
		add(fmt.Sprintf("198.51.100.%d", i), "dò mật khẩu SSH", time.Duration(i+1)*time.Minute)
	}
	add("203.0.113.5", "chặn thủ công", 24*time.Hour)
	add("203.0.113.6", "dò mật khẩu SSH", -time.Minute) // expired

	r, err := c.firewallBans(ctx, nil, &rpc.BansReq{})
	if err != nil || r.Total != 121 || r.All != 121 || len(r.Items) != 50 || r.Items[0].IP != "203.0.113.5" {
		t.Fatalf("first page: total=%d all=%d items=%d err=%v", r.Total, r.All, len(r.Items), err)
	}
	r, _ = c.firewallBans(ctx, nil, &rpc.BansReq{Offset: 100})
	if len(r.Items) != 21 || r.Items[20].IP != "198.51.100.0" {
		t.Fatalf("last page: %d items", len(r.Items))
	}
	r, _ = c.firewallBans(ctx, nil, &rpc.BansReq{Query: "thủ công"})
	if r.Total != 1 || r.All != 121 || r.Items[0].IP != "203.0.113.5" {
		t.Fatalf("by reason: %+v", r)
	}
	r, _ = c.firewallBans(ctx, nil, &rpc.BansReq{Query: "198.51.100.11"})
	if r.Total != 11 { // .11 and .110-.119
		t.Fatalf("by address: %d", r.Total)
	}
	if _, err := c.firewallBans(ctx, nil, &rpc.BansReq{Query: "1%"}); err == nil {
		t.Fatal("a LIKE wildcard must be refused")
	}
}
