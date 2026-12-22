package traffic

import (
	"fmt"
	"math"
	"testing"
	"time"
)

func TestAPIPath(t *testing.T) {
	for in, want := range map[string]string{
		"/":                    "/",
		"/api/user/17":         "/api/user/*",
		"/api/user/17/orders/": "/api/user/*/orders",
		"//api///x":            "/api/x",
		"/api/v1/search":       "/api/v1/search",
		"/api/f/3f2504e0-4f89-11d3-9a0c-0305e82c3301": "/api/f/*",
		"/api/o/507f1f77bcf86cd799439011":             "/api/o/*",
		"/api/t/V1StGXR8Z5jdHi6BmyT":                  "/api/t/*",
		"/u/an%40shop.vn":                             "/u/*",
		"/tin/top-10-iphone-2024-reviews":             "/tin/top-10-iphone-2024-reviews",
		"/t%C3%ACm":                                   "/tìm",
		"/tin/123.html":                               "/tin/*",
		"/a/logo.PNG":                                 "",
		"/.well-known/acme-challenge/x":               "",
		"http://x/y":                                  "",
	} {
		if got := APIPath(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

func TestAPIs(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	tr := NewTracker()
	tr.SetClock(func() time.Time { return now })
	add := func(at time.Time, path string, status int, dur float64) {
		tr.Add("shop", Entry{Time: at, IP: "203.0.113.9", Path: path, Status: status, Dur: dur})
	}
	past := now.Add(-2 * time.Minute)
	for i := range 100 {
		add(past, fmt.Sprintf("/api/user/%d", i), 200, 0.1)
		add(past, fmt.Sprintf("/x%d", i), 404, 0) // a scanner
	}
	for range 5 {
		add(past, "/api/report", 500, 6) // rare and slow: has to survive the minute
	}
	add(past, "/api/report", 429, 0)
	add(past, "/ws", 101, 7200)
	tr.Tidy(nil)
	add(now, "/api/user/7", 401, 0.1)
	add(now, "/logo.png", 200, 0.1)
	got, other := tr.APIs("shop", 5)
	by := map[string]API{}
	n := other
	for _, a := range got {
		by[a.Path] = a
		n += a.N
	}
	if n != 208 {
		t.Errorf("%d requests of 208", n)
	}
	if a := by["/api/user/*"]; got[0].Path != a.Path || a.N != 101 || a.S4 != 1 || math.Abs(a.AvgDur-0.1) > 1e-9 {
		t.Errorf("%+v", a)
	}
	a := by["/api/report"]
	if a.N != 6 || a.S5 != 5 || a.S429 != 1 || a.S4 != 0 || math.Abs(a.AvgDur-6) > 1e-9 || a.Load < 0.7 || math.Abs(a.AtOnce-0.1) > 1e-9 {
		t.Errorf("%+v", a)
	}
	if got, other = tr.APIs("nobody", 5); len(got) != 0 || other != 0 {
		t.Error("an unknown website has none")
	}
}
