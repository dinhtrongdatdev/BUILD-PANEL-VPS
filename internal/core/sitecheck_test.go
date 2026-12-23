package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vpanel/internal/health"
	"vpanel/internal/rpc"
)

func TestSiteCheck(t *testing.T) {
	h := newHarness(t)
	c, ctx := h.core, context.Background()
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}
	var status, asked atomic.Int32
	var last string // one website: asked one at a time
	status.Store(502)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if q := r.URL.Query().Get("vpanel-check"); q == "" || q == last {
			t.Errorf("a page cache may answer %q", r.URL)
		} else {
			last = q
		}
		if r.Host != "a.example.com" || !strings.HasPrefix(r.UserAgent(), siteCheckUA) {
			t.Errorf("asked for %q as %q", r.Host, r.UserAgent())
		}
		if n := int(status.Load()); n == 302 {
			http.Redirect(w, r, "https://elsewhere.example.com/", n) // must not be followed
		} else {
			w.WriteHeader(n)
		}
	}))
	defer srv.Close()
	old := siteAddr
	t.Cleanup(func() { siteAddr = old })
	siteAddr = func(bool) string { return srv.Listener.Addr().String() }

	s, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{"*.example.com", "a.example.com"}, Kind: "static"})
	if err != nil {
		t.Fatal(err)
	}
	down := func() []health.SiteDown {
		t.Helper()
		all, err := c.allSites(ctx)
		if err != nil {
			t.Fatal(err)
		}
		d, _ := c.sitesDown(ctx, all)
		return d
	}
	step := func(d time.Duration) { h.now = h.now.Add(d); c.checkSites(ctx) }

	step(0)
	if len(down()) != 0 {
		t.Fatal("reported after one failure")
	}
	step(30 * time.Second)
	if asked.Load() != 1 {
		t.Fatal("asked again too soon")
	}
	step(siteCheckAgain)
	if d := down(); len(d) != 1 || d[0].Site != s.Name || d[0].What != "lỗi 502" {
		t.Fatalf("down: %+v", d)
	}
	if _, err := c.sitesPause(ctx, call, &rpc.SitePauseReq{Name: s.Name, On: true}); err != nil {
		t.Fatal(err)
	}
	if len(down()) != 0 {
		t.Fatal("a paused website is not down")
	}
	n := asked.Load()
	step(siteCheckEvery)
	if asked.Load() != n {
		t.Fatal("a paused website was opened")
	}
	if _, err := c.sitesPause(ctx, call, &rpc.SitePauseReq{Name: s.Name}); err != nil {
		t.Fatal(err)
	}
	for _, code := range []int32{302, 401, 404} {
		status.Store(code)
		step(siteCheckEvery)
		if len(down()) != 0 {
			t.Fatalf("%d is an answer", code)
		}
	}
	srv.Close()
	step(siteCheckEvery)
	step(siteCheckAgain)
	if d := down(); len(d) != 1 || !strings.Contains(d[0].What, "không trả lời") {
		t.Fatalf("closed: %+v", d)
	}
}
