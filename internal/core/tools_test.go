package core

import (
	"context"
	"strings"
	"testing"

	"vpanel/internal/firewall"
	"vpanel/internal/rpc"
)

func TestRootPasswordRules(t *testing.T) {
	for _, tc := range []struct {
		pw string
		ok bool
	}{
		{"short1A!", false},
		{"alllowercaseletters", false},       // 19 chars, one class
		{"Abcdefgh1234", true},               // 12 chars, three classes
		{"abcdefghijklmnopqrstuvwxyz", true}, // long enough alone
		{"Abcdefgh1234\nroot:x", false},
		{strings.Repeat("Ab1!", 33), false}, // 132 > 128
		{"Mật khẩu dài đủ hai mươi", true},
	} {
		err := checkRootPassword(tc.pw)
		if (err == nil) != tc.ok {
			t.Errorf("%q: err = %v", tc.pw, err)
		}
	}
}

func TestLockoutCheck(t *testing.T) {
	cfg := firewall.Config{PanelAllow: []string{"203.0.113.0/24"}}
	if err := lockoutCheck(cfg, "198.51.100.7"); err == nil {
		t.Fatal("an allow list without the caller passed")
	}
	if err := lockoutCheck(cfg, "203.0.113.9"); err != nil {
		t.Fatal(err)
	}
	if err := lockoutCheck(firewall.Config{Deny: []string{"198.51.100.0/24"}}, "198.51.100.7"); err == nil {
		t.Fatal("denying the caller passed")
	}
	if err := lockoutCheck(firewall.Config{Deny: []string{"198.51.100.0/24"}}, "127.0.0.1"); err != nil {
		t.Fatal("a loopback caller is not judged")
	}
}

func TestLogParsing(t *testing.T) {
	f := parseLogfmt(`level=INFO msg=api tier=web method=POST path=/api/files/rename status=400 ip=203.0.113.5 ms=3`)
	if f["msg"] != "api" || f["method"] != "POST" || f["path"] != "/api/files/rename" || f["status"] != "400" || f["ms"] != "3" {
		t.Fatalf("%v", f)
	}
	f = parseLogfmt(`level=WARN msg="job failed" err="a \"quoted\" thing" kind=update`)
	if f["msg"] != "job failed" || f["err"] != `a "quoted" thing` || f["kind"] != "update" {
		t.Fatalf("%v", f)
	}
	if got := grepLiteral(`a.b*(c)[d]`); got != `a\.b\*\(c\)\[d\]` {
		t.Fatalf("grepLiteral: %s", got)
	}
	if validQuery("ok text") != nil || validQuery("bad\x00") == nil || validQuery(strings.Repeat("x", 101)) == nil {
		t.Fatal("validQuery")
	}
}

func TestManualBan(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.50"}}
	if _, err := h.core.firewallBan(ctx, call, &rpc.BanReq{IP: "203.0.113.50", Hours: 1}); err == nil {
		t.Fatal("the caller banned itself")
	}
	if _, err := h.core.firewallBan(ctx, call, &rpc.BanReq{IP: "198.51.100.3", Hours: 0}); err == nil {
		t.Fatal("zero hours accepted")
	}
	if _, err := h.core.firewallBan(ctx, call, &rpc.BanReq{IP: "198.51.100.3", Hours: 48, Reason: "quét port"}); err != nil {
		t.Fatal(err)
	}
	var scope, soft int
	var reason string
	if err := h.db.QueryRow("SELECT scope, soft, reason FROM bans WHERE ip = '198.51.100.3'").Scan(&scope, &soft, &reason); err != nil || scope != 1 || soft != 0 || reason != "quét port" {
		t.Fatalf("ban row: %d %d %q %v", scope, soft, reason, err)
	}
}
