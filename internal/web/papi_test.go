package web

import (
	"context"
	"net/http"
	"testing"

	"vpanel/internal/auth"
)

func TestRemoteAPIBypassesTheGateOnlyWithAKey(t *testing.T) {
	s := newStack(t)
	key := "vpk_testkey0123456789"
	if _, err := s.db.ExecContext(context.Background(),
		"INSERT INTO api_tokens(name, hash, prefix, created_at) VALUES('saas', ?, 'vpk_te', 1)", auth.HashToken(key)); err != nil {
		t.Fatal(err)
	}
	bearer := func(k string) map[string]string {
		return map[string]string{"Authorization": "Bearer " + k, "Content-Type": "application/json"}
	}

	// No key, or one that is not ours: the stock 404, like any stranger.
	for _, h := range []map[string]string{nil, bearer("abc"), {"Authorization": "Basic eDp4"}} {
		r := s.do("GET", "/papi/v1/sites/shop/domains/a.customer.test", nil, h)
		if r.status != 404 || r.body != "404 page not found\n" {
			t.Errorf("%v: %d %q", h, r.status, r.body)
		}
	}
	// A wrong key is told so.
	r := s.do("GET", "/papi/v1/sites/shop/domains/a.customer.test", nil, bearer("vpk_wrong"))
	if r.status != 401 || r.errCode(t) != "unauthorized" {
		t.Fatalf("wrong key: %d %s", r.status, r.body)
	}
	// The right key reaches the core without the gate cookie or the
	// browser-only headers.
	r = s.do("POST", "/papi/v1/sites/shop/domains", `{"domain":"a.customer.test"}`, bearer(key))
	if r.status != http.StatusNotFound || r.errCode(t) != "not_found" {
		t.Fatalf("unknown site: %d %s", r.status, r.body)
	}
	r = s.do("GET", "/papi/v1/nothing", nil, bearer(key))
	if r.status != 404 || r.errCode(t) != "not_found" {
		t.Fatalf("unknown route: %d %s", r.status, r.body)
	}
	// The key does not open the panel's own API.
	r = s.do("GET", "/api/sites", nil, bearer(key))
	if r.status != 404 || r.body != "404 page not found\n" {
		t.Fatalf("/api with a key: %d %q", r.status, r.body)
	}
}
