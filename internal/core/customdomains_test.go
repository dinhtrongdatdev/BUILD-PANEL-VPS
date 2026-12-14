package core

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"vpanel/internal/acme"
	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
)

// waitJob waits for a customer's certificate job to finish.
func waitJob(t *testing.T, c *Core, domain string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if j := c.jobs.Latest(customJobKey(domain)); j != nil && j.State != "running" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("certificate job for %s did not finish", domain)
}

func TestRemoteAPICustomDomains(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	admin := &rpc.Call{Meta: rpc.Meta{ClientIP: adminIP}, Session: &rpc.Session{Username: "admin"}}

	fail := map[string]bool{}
	c.obtainHook = func(_ context.Context, domains []string, _, _ string) (*acme.Issued, error) {
		if fail[domains[0]] {
			return nil, errors.New("urn:ietf:params:acme:error:unauthorized: 404 for the challenge")
		}
		cert, key, err := acme.SelfSigned(domains)
		if err != nil {
			return nil, err
		}
		info, err := acme.ParseInfo(cert)
		return &acme.Issued{Cert: cert, Key: key, Info: info}, err
	}

	for _, s := range []rpc.SiteSettings{
		{Name: "shop", Domains: []string{"app.saas.test"}, Kind: "proxy", Upstream: "http://127.0.0.1:9000"},
		{Name: "other", Domains: []string{"other.saas.test"}, Kind: "proxy", Upstream: "http://127.0.0.1:9001"},
	} {
		if _, err := c.sitesCreate(ctx, admin, &s); err != nil {
			t.Fatal(err)
		}
	}

	// Tokens: limits are checked, the key is shown once and only its hash
	// is kept.
	if _, err := c.apiTokenCreate(ctx, admin, &rpc.APITokenCreateReq{Name: ""}); err == nil {
		t.Fatal("a token without a name was made")
	}
	if _, err := c.apiTokenCreate(ctx, admin, &rpc.APITokenCreateReq{Name: "x", Sites: []string{"nope"}}); err == nil {
		t.Fatal("a token for an unknown site was made")
	}
	if _, err := c.apiTokenCreate(ctx, admin, &rpc.APITokenCreateReq{Name: "x", AllowIPs: []string{"not-an-ip"}}); err == nil {
		t.Fatal("a token with a bad IP was made")
	}
	tok, err := c.apiTokenCreate(ctx, admin, &rpc.APITokenCreateReq{Name: "saas", Sites: []string{"shop"}, AllowIPs: []string{"203.0.113.7/24"}})
	if err != nil || !strings.HasPrefix(tok.Key, apiKeyPrefix) || tok.Token.AllowIPs[0] != "203.0.113.0/24" {
		t.Fatalf("create: %+v %v", tok, err)
	}
	var stored int
	_ = h.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM api_tokens WHERE hash = ? OR prefix = ?", tok.Key, tok.Key).Scan(&stored)
	if stored != 0 {
		t.Fatal("the key itself was stored")
	}

	api := rpc.Meta{ClientIP: "203.0.113.20", APIKey: tok.Key}
	add := func(m rpc.Meta, site, domain string) (*rpc.CustomDomainResp, error) {
		return call[rpc.CustomDomainReq, rpc.CustomDomainResp](h, rpc.MPAPIDomainAdd, m, &rpc.CustomDomainReq{Site: site, Domain: domain})
	}
	get := func(m rpc.Meta, site, domain string) (*rpc.CustomDomain, error) {
		return call[rpc.CustomDomainReq, rpc.CustomDomain](h, rpc.MPAPIDomainGet, m, &rpc.CustomDomainReq{Site: site, Domain: domain})
	}

	// Who may call.
	_, err = add(rpc.Meta{ClientIP: "203.0.113.20"}, "shop", "a.customer.test")
	wantCode(t, err, 401, "unauthorized")
	_, err = add(rpc.Meta{ClientIP: "203.0.113.20", APIKey: apiKeyPrefix + "wrong"}, "shop", "a.customer.test")
	wantCode(t, err, 401, "unauthorized")
	_, err = add(rpc.Meta{ClientIP: "198.51.100.99", APIKey: tok.Key}, "shop", "a.customer.test")
	wantCode(t, err, 403, "ip_not_allowed")
	_, err = add(api, "other", "a.customer.test")
	wantCode(t, err, 403, "site_not_allowed")
	// The key opens the remote API only, a session never opens it.
	_, err = call[rpc.Empty, rpc.Empty](h, rpc.MSitesList, api, &rpc.Empty{})
	wantCode(t, err, 401, "unauthorized")

	// Adding: the name is served at once and its certificate follows.
	r, err := add(api, "shop", "Shop.Customer.test")
	if err != nil || !r.Created || r.Domain != "shop.customer.test" || r.Site != "shop" || r.AddedBy != "api:saas" {
		t.Fatalf("add: %+v %v", r, err)
	}
	waitJob(t, c, "shop.customer.test")
	g, err := get(api, "shop", "shop.customer.test")
	if err != nil || g.SSL != "active" || g.ExpiresAt == 0 || g.Error != "" {
		t.Fatalf("after issue: %+v %v", g, err)
	}
	// Again: nothing new.
	if r, err := add(api, "shop", "shop.customer.test"); err != nil || r.Created || r.SSL != "active" {
		t.Fatalf("add again: %+v %v", r, err)
	}
	site, _ := c.loadSite(ctx, "shop")
	conf, err := c.renderSite(ctx, site)
	if err != nil || !strings.Contains(conf, "server_name app.saas.test shop.customer.test;") ||
		!strings.Contains(conf, "ssl_certificate "+nginx.CustomCertDir("shop.customer.test")+"/fullchain.pem;") {
		t.Fatalf("nginx file:\n%s %v", conf, err)
	}

	// A failed certificate is reported and leaves the name served.
	fail["bad.customer.test"] = true
	if _, err := add(api, "shop", "bad.customer.test"); err != nil {
		t.Fatal(err)
	}
	waitJob(t, c, "bad.customer.test")
	if g, err := get(api, "shop", "bad.customer.test"); err != nil || g.SSL != "failed" || !strings.Contains(g.Error, "unauthorized") {
		t.Fatalf("failed issue: %+v %v", g, err)
	}

	// One name, one site.
	_, err = add(api, "shop", "app.saas.test")
	wantCode(t, err, 409, "conflict")
	_, err = add(api, "shop", "other.saas.test")
	wantCode(t, err, 409, "conflict")
	_, err = add(api, "shop", "*.customer.test")
	wantCode(t, err, 400, "invalid")
	if _, err := c.sitesCreate(ctx, admin, &rpc.SiteSettings{Domains: []string{"shop.customer.test"}, Kind: "static"}); err == nil {
		t.Fatal("a customer's domain became another site's own")
	}
	if _, err := c.sitesCustomAdd(ctx, admin, &rpc.CustomDomainReq{Site: "other", Domain: "shop.customer.test"}); err == nil {
		t.Fatal("a customer's domain was given to two sites")
	}
	// A hand-written nginx file would drop the customers' names.
	if _, err := c.sitesNginxSet(ctx, admin, &rpc.SiteNginxSetReq{Name: "shop", SiteNginx: rpc.SiteNginx{Mode: "full",
		Full: "server {\n\tlisten 80;\n\tserver_name app.saas.test;\n}"}}); err == nil {
		t.Fatal("full nginx mode accepted with customers' domains")
	}

	list, err := c.sitesCustomList(ctx, admin, &rpc.CustomDomainReq{Site: "shop"})
	if err != nil || len(list.Domains) != 2 {
		t.Fatalf("list: %+v %v", list, err)
	}

	// Removing.
	if _, err := call[rpc.CustomDomainReq, rpc.Empty](h, rpc.MPAPIDomainRemove, api, &rpc.CustomDomainReq{Site: "shop", Domain: "bad.customer.test"}); err != nil {
		t.Fatal(err)
	}
	_, err = get(api, "shop", "bad.customer.test")
	wantCode(t, err, 404, "not_found")
	_, err = call[rpc.CustomDomainReq, rpc.Empty](h, rpc.MPAPIDomainRemove, api, &rpc.CustomDomainReq{Site: "shop", Domain: "bad.customer.test"})
	wantCode(t, err, 404, "not_found")

	// Deleting the site forgets its customers' names.
	if _, err := c.sitesDelete(ctx, admin, &rpc.SiteDeleteReq{Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	if rows, _ := c.allCustoms(ctx); len(rows) != 0 {
		t.Fatalf("customers' domains left: %+v", rows)
	}

	// A revoked token stops working.
	tl, _ := c.apiTokens(ctx, admin, &rpc.Empty{})
	if len(tl.Tokens) != 1 || tl.Tokens[0].LastIP != "203.0.113.20" || tl.Tokens[0].LastUsed == 0 {
		t.Fatalf("tokens: %+v", tl)
	}
	if _, err := c.apiTokenRevoke(ctx, admin, &rpc.APITokenRevokeReq{ID: tok.Token.ID}); err != nil {
		t.Fatal(err)
	}
	_, err = get(api, "other", "x.customer.test")
	wantCode(t, err, 401, "unauthorized")
}

func TestRemoteAPIWrongKeysGetBanned(t *testing.T) {
	h := newHarness(t)
	m := rpc.Meta{ClientIP: "192.0.2.50", APIKey: apiKeyPrefix + "guess"}
	var err error
	for i := 0; i < 30; i++ {
		_, err = call[rpc.CustomDomainReq, rpc.CustomDomain](h, rpc.MPAPIDomainGet, m, &rpc.CustomDomainReq{Site: "x", Domain: "a.test"})
		var e *rpc.Error
		if errors.As(err, &e) && e.Code == "banned" {
			return
		}
	}
	t.Fatalf("still not banned after 30 wrong keys: %v", err)
}
