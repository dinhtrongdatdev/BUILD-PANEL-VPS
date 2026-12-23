package traffic

import (
	"fmt"
	"testing"
	"time"
)

func same(ip string) string { return ip }

func TestLearn(t *testing.T) {
	now := int64(500_000) // an hour
	var rows []HourRow
	for i := int64(1); i <= 14*24; i++ {
		h := now - i
		r := HourRow{Hour: h, HourStat: HourStat{Minutes: 58, ReqMed: 20, ReqP95: 60, IPP95: 15}}
		if d := (h - now) % 24; d == 0 || d == -1 || d == -23 { // the busy hours
			r.ReqMed, r.ReqP95, r.IPP95 = 400, 900, 150
		}
		rows = append(rows, r)
	}
	u := Learn(rows, now)
	if u != (Usual{Hours: 336, Req: 400, High: 900, IP: 150}) {
		t.Fatalf("%+v", u)
	}
	if quiet := Learn(rows, now+8); quiet.Req != 20 || quiet.High != 60 {
		t.Errorf("the quiet hours: %+v", quiet)
	}
	if site, ip := u.Limits(-1); site != 2700 || ip != 450 {
		t.Errorf("limits %d %d", site, ip)
	}
	// Three days of attack, whether it was noticed or not, change nothing.
	for _, noticed := range []bool{false, true} {
		hit := append([]HourRow{}, rows...)
		for i := range 72 {
			hit[i].ReqMed, hit[i].ReqP95, hit[i].Attack = 50_000, 60_000, noticed
			if noticed {
				hit[i].IPP95 = 20_000
			}
		}
		if got := Learn(hit, now); got.Req != 400 || got.High != 900 || got.IP != 150 {
			t.Errorf("noticed=%v: %+v", noticed, got)
		}
	}
	// A website that was suspected all the time still learns.
	for i := range rows {
		rows[i].Attack = true
	}
	if got := Learn(rows, now); got.Hours != 336 || got.Req != 400 {
		t.Errorf("always suspected: %+v", got)
	}
	// Small websites keep a floor; new ones a provisional limit.
	if site, ip := (Usual{Hours: 24, Req: 1, High: 2, IP: 1}).Limits(-1); site != minSiteRate || ip != minIPRate {
		t.Error(site, ip)
	}
	if site, ip := (Usual{Hours: 5}).Limits(-1); site != 0 || ip != startIPRate {
		t.Error(site, ip)
	}
	if site, _ := (Usual{}).Limits(100); site != 500 {
		t.Error(site)
	}
	if got := Learn(nil, now); got != (Usual{}) {
		t.Error(got)
	}
}

func TestHour(t *testing.T) {
	start := time.Unix(1_700_000_000/3600*3600, 0)
	clock := start.Add(-5 * time.Minute)
	tr := NewTracker()
	tr.SetClock(func() time.Time { return clock })
	for m := range 60 {
		clock = start.Add(time.Duration(m) * time.Minute)
		for i := range 10 {
			tr.Add("a", Entry{Time: clock, IP: fmt.Sprintf("10.0.0.%d", i%5), Status: 200})
		}
		for range 100 {
			tr.Add("a", Entry{Time: clock, IP: "192.0.2.1", Status: 200}) // the partner's
			tr.Add("a", Entry{Time: clock, IP: "192.0.2.2", Status: 403, Blocked: true})
		}
	}
	clock = start.Add(61 * time.Minute)
	h, ok := tr.Hour("a", start.Unix()/3600, func(ip string) bool { return ip == "192.0.2.1" })
	if !ok || h.Minutes < 57 || h.ReqMed != 110 || h.ReqP95 != 110 || h.IPP95 != 2 {
		t.Errorf("%+v %v", h, ok)
	}
	if h, ok := tr.Hour("nobody", start.Unix()/3600, nil); !ok || h.ReqMed != 0 {
		t.Errorf("a website without visitors: %+v %v", h, ok)
	}
	if _, ok := tr.Hour("a", start.Unix()/3600-1, nil); ok {
		t.Error("an hour nobody watched")
	}
}

func TestHeavy(t *testing.T) {
	clock := time.Unix(1_700_000_030, 0)
	tr := NewTracker()
	tr.SetClock(func() time.Time { return clock })
	add := func(n int, e Entry) {
		e.Time = clock
		for range n {
			tr.Add("a", e)
		}
	}
	add(400, Entry{IP: "203.0.113.5", Path: "/wp-login.php", Status: 404, Proxied: true})
	add(50, Entry{IP: "203.0.113.5", Path: "/", Status: 200, Proxied: true})
	for i := range 450 { // reads many pages
		add(1, Entry{IP: "203.0.113.6", Path: fmt.Sprintf("/p/%d", i), Status: 200, UA: "Mozilla/5.0 (compatible; Googlebot/2.1)"})
	}
	add(200, Entry{IP: "2001:db8::1", Path: "/api", Status: 200})
	add(210, Entry{IP: "2001:db8::2", Path: "/api", Status: 200})
	add(900, Entry{IP: "203.0.113.7", Path: "/", Status: 403, Blocked: true})
	add(299, Entry{IP: "203.0.113.8", Path: "/", Status: 200})
	v6 := func(ip string) string {
		if ip[0] == '2' && ip[3] == '1' {
			return "net"
		}
		return ip
	}
	got := tr.Heavy("a", 300, v6)
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	a, b, c := got[0], got[1], got[2]
	if a.IP != "203.0.113.5" || a.N != 450 || !a.Proxied || a.Path != "/wp-login.php" || a.Focus < 0.85 || a.Err4 < 0.85 || a.Bot {
		t.Errorf("%+v", a)
	}
	if b.IP != "203.0.113.6" || b.Focus > 0.6 || b.Err4 != 0 || !b.Bot {
		t.Errorf("%+v", b)
	}
	if c.IP != "2001:db8::2" || c.N != 410 {
		t.Errorf("an IPv6 network: %+v", c)
	}
	if r := tr.Rate("a"); r != 450+450+410+299 {
		t.Errorf("rate %d", r)
	}
	if got := tr.Heavy("a", 10_000, same); len(got) != 0 {
		t.Error(got)
	}
	if p, bot := tr.Seen("203.0.113.5"); !p || bot {
		t.Error(p, bot)
	}
	if k := tr.ProxiedSites(time.Hour, same); len(k) != 1 || len(k["203.0.113.5"]) != 1 || k["203.0.113.5"][0] != "a" {
		t.Error(k)
	}
	clock = clock.Add(3 * time.Minute)
	if got := tr.Heavy("a", 1, same); len(got) != 0 {
		t.Error("an old flood", got)
	}
}
