package web

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"vpanel/docs"
	"vpanel/internal/auth"
	"vpanel/internal/rpc"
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
	// The documentation needs a live key too, and names this address.
	for path, ct := range map[string]string{"/papi/v1/docs": "text/markdown", "/papi/v1/openapi.json": "application/json"} {
		r = s.do("GET", path, nil, nil)
		if r.status != 404 || r.body != "404 page not found\n" {
			t.Fatalf("%s without a key: %d %q", path, r.status, r.body)
		}
		if r = s.do("GET", path, nil, bearer("vpk_wrong")); r.status != 401 {
			t.Fatalf("%s with a wrong key: %d", path, r.status)
		}
		r = s.do("GET", path, nil, bearer(key))
		if r.status != 200 || !strings.HasPrefix(r.header.Get("Content-Type"), ct) ||
			strings.Contains(r.body, "https://"+docs.APIHost) || !strings.Contains(r.body, "/papi/v1") {
			t.Fatalf("%s: %d %s %.200q", path, r.status, r.header.Get("Content-Type"), r.body)
		}
	}
	// The key does not open the panel's own API.
	r = s.do("GET", "/api/sites", nil, bearer(key))
	if r.status != 404 || r.body != "404 page not found\n" {
		t.Fatalf("/api with a key: %d %q", r.status, r.body)
	}
}

// The documentation names every endpoint, field and error of the remote
// API, and no endpoint that does not exist.
func TestRemoteAPIDocsAreComplete(t *testing.T) {
	var spec struct {
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Schemas map[string]struct {
				Required   []string                   `json:"required"`
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal([]byte(docs.OpenAPI), &spec); err != nil {
		t.Fatal(err)
	}

	routes := (&Server{}).papiPaths()
	for pattern := range routes {
		if !strings.Contains(docs.API, "`"+pattern+"`") {
			t.Errorf("docs/api.md lacks %s", pattern)
		}
		method, path, _ := strings.Cut(pattern, " ")
		if _, ok := spec.Paths[strings.TrimPrefix(path, "/papi/v1")][strings.ToLower(method)]; !ok {
			t.Errorf("docs/openapi.json lacks %s", pattern)
		}
	}
	for path, ops := range spec.Paths {
		for method := range ops {
			if method == "parameters" {
				continue
			}
			if p := strings.ToUpper(method) + " /papi/v1" + path; routes[p] == nil {
				t.Errorf("docs/openapi.json has %s, which does not exist", p)
			}
		}
	}

	domain := spec.Components.Schemas["Domain"]
	typ := reflect.TypeOf(rpc.CustomDomain{})
	if len(domain.Properties) != typ.NumField() || len(domain.Required) != typ.NumField() {
		t.Errorf("openapi Domain has %d fields (%d required), the API answers %d", len(domain.Properties), len(domain.Required), typ.NumField())
	}
	for i := 0; i < typ.NumField(); i++ {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		if _, ok := domain.Properties[name]; !ok {
			t.Errorf("docs/openapi.json lacks the field %s", name)
		}
		if !strings.Contains(docs.API, "\""+name+"\"") {
			t.Errorf("docs/api.md lacks the field %s", name)
		}
	}

	for _, code := range []string{"invalid", "unauthorized", "ip_not_allowed", "site_not_allowed", "not_found",
		"conflict", "rate_limited", "banned", "internal", "unavailable"} {
		if !strings.Contains(docs.API, "`"+code+"`") || !strings.Contains(docs.OpenAPI, "\""+code+"\"") {
			t.Errorf("the documentation lacks the error %s", code)
		}
	}
}
