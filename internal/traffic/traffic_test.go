package traffic

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	e, ok := Parse(`203.0.113.9 - - [21/Dec/2026:17:09:14 +0700] "GET /shop/item?id=5&token=abc HTTP/2.0" 502 157 "https://x.vn/" "Mozilla/5.0 (X11) \x22odd\x22" 1.250 172.70.1.2`)
	if !ok || e.IP != "203.0.113.9" || e.Method != "GET" || e.Path != "/shop/item" || e.Status != 502 || e.Bytes != 157 ||
		e.UA != `Mozilla/5.0 (X11) \x22odd\x22` || e.Dur != 1.25 || !e.Proxied || e.Time.UTC().Hour() != 10 {
		t.Fatalf("vpanel format: %+v %v", e, ok)
	}
	// Plain combined format (a site whose nginx file the administrator wrote).
	e, ok = Parse(`2001:db8::1 - bob [21/Dec/2026:17:09:14 +0000] "POST /login HTTP/1.1" 200 12 "-" "curl/8.5"`)
	if !ok || e.IP != "2001:db8::1" || e.Status != 200 || e.UA != "curl/8.5" || e.Dur != -1 || e.Proxied {
		t.Fatalf("combined: %+v %v", e, ok)
	}
	// The same address twice (no proxy) and a garbage request line.
	e, ok = Parse(`198.51.100.7 - - [21/Dec/2026:17:09:14 +0000] "\x16\x03\x01" 400 0 "-" "-" 0.000 198.51.100.7`)
	if !ok || e.Proxied || e.Status != 400 || e.Path != "" {
		t.Fatalf("garbage request: %+v %v", e, ok)
	}
	for _, bad := range []string{"", "nothing here", `1.2.3.4 - - [bad date] "GET / HTTP/1.1" 200 1`, `1.2.3.4 - - [21/Dec/2026:17:09:14 +0000] "GET / HTTP/1.1" abc 1`} {
		if _, ok := Parse(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

func line(ip string, at time.Time, status int, path string) string {
	return fmt.Sprintf(`%s - - [%s] "GET %s HTTP/1.1" %d 1000 "-" "bot/%s" 0.100 %s`, ip, at.Format("02/Jan/2006:15:04:05 -0700"), path, status, ip, ip)
}

func TestTracker(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 30, 30, 0, time.UTC)
	tr := NewTracker()
	tr.SetClock(func() time.Time { return now })
	add := func(site, ip string, ago time.Duration, status int, path string) {
		e, ok := Parse(line(ip, now.Add(-ago), status, path))
		if !ok {
			t.Fatal("parse")
		}
		tr.Add(site, e)
	}
	for i := 0; i < 90; i++ {
		add("shop", "203.0.113.1", time.Duration(i%3)*time.Minute, 200, "/")
	}
	for i := 0; i < 10; i++ {
		add("shop", fmt.Sprintf("198.51.100.%d", i), 0, 502, "/api")
	}
	add("shop", "203.0.113.1", 2*time.Hour, 200, "/") // too old
	add("blog", "192.0.2.1", 10*time.Minute, 404, "/x")

	s := tr.Summary(5)
	sh := s["shop"]
	if sh.Req != 100 || sh.S5 != 10 || sh.S2 != 90 || sh.TopIP != "203.0.113.1" || sh.TopIPReq != 90 || sh.IPs != 11 ||
		sh.Bytes != 100000 || sh.AvgDur < 0.099 || sh.AvgDur > 0.101 || len(sh.Series) != 5 || sh.Series[4] != 40 || sh.Err5[4] != 10 {
		t.Fatalf("shop: %+v", sh)
	}
	if s["blog"].Req != 0 || tr.Summary(60)["blog"].S4 != 1 {
		t.Fatal("window")
	}
	d := tr.Detail("shop", 60)
	if len(d.IPList) != 11 || d.IPList[0] != (Count{"203.0.113.1", 90, false}) || d.Paths[0].Value != "/" || len(d.UAs) != 11 {
		t.Fatalf("detail: %+v", d)
	}
	if d := tr.Detail("nothing", 5); d.Req != 0 || len(d.Series) != 5 || d.AvgDur != -1 {
		t.Fatalf("unknown site: %+v", d)
	}

	// Finished minutes keep only the largest values; the totals stay right.
	for i := 0; i < 300; i++ {
		add("flood", fmt.Sprintf("10.0.%d.%d", i/250, i%250), time.Minute, 200, fmt.Sprintf("/p%d", i))
	}
	tr.Tidy(func(n string) bool { return n != "blog" })
	d = tr.Detail("flood", 5)
	if d.Req != 300 || len(d.IPList) != 50 || d.IPsOther != 250 || d.IPs != 300 || len(d.Paths) != 30 || d.PathsOther != 270 {
		t.Fatalf("compacted: req=%d ips=%d other=%d distinct=%d paths=%d/%d", d.Req, len(d.IPList), d.IPsOther, d.IPs, len(d.Paths), d.PathsOther)
	}
	if _, ok := tr.Summary(60)["blog"]; ok {
		t.Fatal("a removed website is still counted")
	}

	// The baseline waits for enough minutes since counting started.
	if _, ok := tr.Baseline("shop", 5, 20); ok {
		t.Fatal("baseline right after start")
	}
	tr.since = now.Add(-time.Hour)
	add("shop", "203.0.113.1", 30*time.Minute, 200, "/")
	if b, ok := tr.Baseline("shop", 5, 20); !ok || b <= 0 || b > 1 {
		t.Fatalf("baseline %v %v", b, ok)
	}
}

func TestFollower(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.log")
	write := func(s string, flag int) {
		f, err := os.OpenFile(p, flag|os.O_WRONLY|os.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString(s)
		f.Close()
	}
	read := func(f *Follower) []string {
		var got []string
		if err := f.Read(p, func(l string) { got = append(got, l) }); err != nil {
			t.Fatal(err)
		}
		return got
	}
	write("old1\nold2\n", os.O_TRUNC)
	f := NewFollower()
	f.First = 7 // "old2\n" and two bytes of old1: the cut line is dropped
	if got := read(f); strings.Join(got, ",") != "old2" {
		t.Fatalf("first look: %v", got)
	}
	write("new1\nhalf", os.O_APPEND)
	if got := read(f); strings.Join(got, ",") != "new1" {
		t.Fatalf("appended: %v", got)
	}
	write("-done\n", os.O_APPEND)
	if got := read(f); strings.Join(got, ",") != "half-done" {
		t.Fatalf("finished line: %v", got)
	}
	// Rotated: a new file under the same name.
	os.Rename(p, p+".1")
	write("rot1\n", os.O_TRUNC)
	if got := read(f); strings.Join(got, ",") != "rot1" {
		t.Fatalf("rotated: %v", got)
	}
	// Truncated in place.
	write("t\n", os.O_TRUNC)
	if got := read(f); strings.Join(got, ",") != "t" {
		t.Fatalf("truncated: %v", got)
	}
	// Too much at once: the oldest lines are skipped.
	f.Max = 12
	write("aaaa\nbbbb\ncccc\ndddd\n", os.O_APPEND)
	if got := read(f); strings.Join(got, ",") != "cccc,dddd" || f.Skipped == 0 {
		t.Fatalf("capped: %v skipped=%d", got, f.Skipped)
	}
	if err := f.Read(filepath.Join(dir, "missing"), func(string) {}); err == nil {
		t.Fatal("missing file")
	}
}
