package core

import (
	"net/netip"
	"reflect"
	"testing"
	"time"

	"vpanel/internal/files"
	"vpanel/internal/procwatch"
)

func TestPHPStrangers(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	procs := []procwatch.Proc{
		{PID: 1, Exe: "/usr/sbin/php-fpm8.3", Comm: "php-fpm8.3"},
		{PID: 2, Exe: "/usr/sbin/php-fpm8.3 (deleted)", Comm: "php-fpm8.3"}, // upgraded under it
		{PID: 3, Exe: "/usr/bin/dash", Comm: "sh"},
	}
	got, seen := phpStrangers(procs, nil, false, t0)
	if len(got) != 0 {
		t.Errorf("a program that just started: %v", got)
	}
	got, seen = phpStrangers(procs, seen, false, t0.Add(time.Minute))
	if !reflect.DeepEqual(got, []string{"sh"}) {
		t.Errorf("a shell that stays: %v", got)
	}
	if got, _ = phpStrangers(procs, seen, true, t0.Add(2*time.Minute)); len(got) != 0 {
		t.Errorf("the website may run commands: %v", got)
	}
	// Something the website brought along is reported at once, whatever it may run.
	for _, exe := range []string{"/www/wwwroot/shop/uploads/x", "/tmp/kworker (deleted)", "/memfd:a (deleted)"} {
		if got, _ = phpStrangers([]procwatch.Proc{{PID: 9, Exe: exe, Comm: "x"}}, nil, true, t0); len(got) != 1 {
			t.Errorf("%s: %v", exe, got)
		}
	}
	// The pid is another process by now.
	_, seen = phpStrangers(procs[:1], seen, false, t0.Add(3*time.Minute))
	if len(seen) != 0 {
		t.Errorf("ended processes are remembered: %v", seen)
	}
}

func TestPHPConns(t *testing.T) {
	ap := netip.MustParseAddrPort
	w := phpConns([]procwatch.Conn{
		{Local: ap("0.0.0.0:5566"), Listen: true},
		{Local: ap("127.0.0.1:40000"), Remote: ap("127.0.0.1:3306")},
		{Local: ap("10.0.0.2:40001"), Remote: ap("198.51.100.7:443")},
		{Local: ap("10.0.0.2:40002"), Remote: ap("198.51.100.7:3333")},
		{Local: ap("10.0.0.2:40003"), Remote: ap("198.51.100.8:25")},
	})
	if !reflect.DeepEqual(w.Ports, []string{"5566"}) || !reflect.DeepEqual(w.Mining, []string{"198.51.100.7:3333"}) ||
		w.Outbound != 3 || w.OutboundIPs != 2 || w.MailIPs != 1 {
		t.Errorf("%+v", w)
	}
}

func TestUploadScans(t *testing.T) {
	var u uploadScans
	t0 := time.Unix(1_800_000_000, 0)
	if !u.due("a", "x", t0) {
		t.Error("a new website is looked at")
	}
	u.set("a", uploadScan{at: t0, where: "x", res: files.PHPScan{Files: []string{"f"}, Total: 1}})
	if u.due("a", "x", t0.Add(time.Minute)) || !u.due("a", "y", t0.Add(time.Minute)) || !u.due("a", "x", t0.Add(uploadScanEvery)) {
		t.Error("due only when the folders change or time has passed")
	}
	u.again("a")
	if !u.due("a", "x", t0.Add(time.Minute)) || u.get("a").Total != 1 {
		t.Error("looked at again, the finding kept until then")
	}
	u.only(map[string]bool{})
	if u.get("a").Total != 0 {
		t.Error("a deleted website is remembered")
	}
}
