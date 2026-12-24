package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"vpanel/internal/acme"
	"vpanel/internal/jobs"
	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
)

// Customers' domains: names a SaaS attaches to one of its websites through
// the remote API (or the administrator by hand) once the customer has
// pointed them here, typically through Cloudflare for SaaS. Each one gets
// its own Let's Encrypt certificate and its own HTTPS server block, so one
// customer whose name fails validation never holds up another, and they do
// not count against the site's 30 names.

var (
	errNoCustom = rpc.NewError(http.StatusNotFound, "not_found", "Website không có tên miền khách này")
	// customRetry is how long a failed first certificate waits before the
	// panel tries again by itself.
	customRetry = time.Hour
)

type customRow struct {
	domain  string
	site    string
	cert    rpc.SiteCert
	created int64
	addedBy string
}

func customJobKey(domain string) string { return certJobKeyBase + "custom:" + domain }

func scanCustom(rows *sql.Rows) ([]customRow, error) {
	defer rows.Close()
	var out []customRow
	for rows.Next() {
		var r customRow
		var cert string
		if err := rows.Scan(&r.domain, &r.site, &cert, &r.created, &r.addedBy); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(cert), &r.cert)
		out = append(out, r)
	}
	return out, rows.Err()
}

const customCols = "domain, site, cert, created_at, added_by"

// siteCustoms: a site's customers' domains, oldest first.
func (c *Core) siteCustoms(ctx context.Context, site string) ([]customRow, error) {
	rows, err := c.db.QueryContext(ctx, "SELECT "+customCols+" FROM site_domains WHERE site = ? ORDER BY created_at, domain", site)
	if err != nil {
		return nil, err
	}
	return scanCustom(rows)
}

func (c *Core) allCustoms(ctx context.Context) ([]customRow, error) {
	rows, err := c.db.QueryContext(ctx, "SELECT "+customCols+" FROM site_domains ORDER BY site, domain")
	if err != nil {
		return nil, err
	}
	return scanCustom(rows)
}

func (c *Core) loadCustom(ctx context.Context, domain string) (customRow, error) {
	rows, err := c.db.QueryContext(ctx, "SELECT "+customCols+" FROM site_domains WHERE domain = ?", domain)
	if err != nil {
		return customRow{}, err
	}
	out, err := scanCustom(rows)
	if err != nil {
		return customRow{}, err
	}
	if len(out) == 0 {
		return customRow{}, errNoCustom
	}
	return out[0], nil
}

func (c *Core) saveCustomCert(ctx context.Context, domain string, cert rpc.SiteCert) error {
	b, _ := json.Marshal(cert)
	_, err := c.db.ExecContext(ctx, "UPDATE site_domains SET cert = ? WHERE domain = ?", string(b), domain)
	return err
}

// customNginx is what the renderer needs to know about a site's
// customers' domains.
func (c *Core) customNginx(ctx context.Context, site string) ([]nginx.CustomDomain, error) {
	rows, err := c.siteCustoms(ctx, site)
	if err != nil {
		return nil, err
	}
	out := make([]nginx.CustomDomain, 0, len(rows))
	for _, r := range rows {
		out = append(out, nginx.CustomDomain{Name: r.domain, HasCert: r.cert.Mode != ""})
	}
	return out, nil
}

func (c *Core) customView(r customRow) rpc.CustomDomain {
	v := rpc.CustomDomain{Domain: r.domain, Site: r.site, Error: r.cert.LastError, ExpiresAt: r.cert.NotAfter,
		RenewAt: r.cert.RenewAt, Issuer: r.cert.Issuer, Test: r.cert.Test, LastTry: r.cert.LastTry,
		CreatedAt: r.created, AddedBy: r.addedBy, Job: c.jobs.Latest(customJobKey(r.domain))}
	switch {
	case r.cert.Mode != "":
		v.SSL = "active"
	case v.Job != nil && v.Job.State == "running", r.cert.LastError == "":
		v.SSL = "pending"
	default:
		v.SSL = "failed"
	}
	return v
}

// customOwner says which site already uses a name, as its own domain or
// as a customer's.
func (c *Core) customOwner(ctx context.Context, domain string) (site string, custom bool, err error) {
	all, err := c.allSites(ctx)
	if err != nil {
		return "", false, err
	}
	for _, r := range all {
		for _, d := range r.s.Domains {
			if d == domain {
				return r.s.Name, false, nil
			}
		}
	}
	r, err := c.loadCustom(ctx, domain)
	if errors.Is(err, errNoCustom) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return r.site, true, nil
}

// applySiteFile re-renders a site and hands the file to nginx.
func (c *Core) applySiteFile(ctx context.Context, name string) error {
	r, err := c.loadSite(ctx, name)
	if err != nil {
		return err
	}
	conf, err := c.renderSite(ctx, r)
	if err != nil {
		return err
	}
	return c.web.Apply(ctx, map[string]string{nginx.SiteFile(name): conf})
}

func conflict(msg string) *rpc.Error { return rpc.NewError(http.StatusConflict, "conflict", msg) }

// addCustom attaches domain to site and starts its certificate. Adding a
// name the site already has changes nothing (Created stays false), so a
// caller can safely retry.
func (c *Core) addCustom(ctx context.Context, call *rpc.Call, site, domain, actor string) (*rpc.CustomDomainResp, error) {
	if _, ok := c.web.Installed(ctx); !ok && !c.dev {
		return nil, errNoNginx
	}
	d, err := nginx.NormalizeDomain(domain)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	siteMu.Lock()
	r, err := c.loadSite(ctx, site)
	if err != nil {
		siteMu.Unlock()
		return nil, err
	}
	owner, custom, err := c.customOwner(ctx, d)
	if err != nil {
		siteMu.Unlock()
		return nil, err
	}
	switch {
	case owner == r.s.Name && custom:
		row, err := c.loadCustom(ctx, d)
		siteMu.Unlock()
		if err != nil {
			return nil, err
		}
		return &rpc.CustomDomainResp{CustomDomain: c.customView(row)}, nil
	case owner == r.s.Name:
		siteMu.Unlock()
		return nil, conflict(fmt.Sprintf("%s đã là tên miền chính của website %s", d, owner))
	case owner != "":
		siteMu.Unlock()
		return nil, conflict(fmt.Sprintf("Tên miền %s đã thuộc website khác", d))
	}
	if r.ng.Mode == nginx.ModeFull && r.ng.Full != "" {
		siteMu.Unlock()
		return nil, rpc.Invalid("Website " + r.s.Name + " đang dùng file nginx tự viết nên panel không thêm được tên miền khách; chuyển về cấu hình của panel trước")
	}
	var n int
	if err := c.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM site_domains WHERE site = ?", r.s.Name).Scan(&n); err != nil {
		siteMu.Unlock()
		return nil, err
	}
	if n >= nginx.MaxCustomDomains {
		siteMu.Unlock()
		return nil, rpc.Invalid(fmt.Sprintf("Website đã có %d tên miền khách, không thêm được nữa", n))
	}
	row := customRow{domain: d, site: r.s.Name, created: c.now().Unix(), addedBy: actor}
	if _, err := c.db.ExecContext(ctx, "INSERT INTO site_domains(domain, site, cert, created_at, added_by) VALUES(?, ?, '{}', ?, ?)",
		d, r.s.Name, row.created, actor); err != nil {
		siteMu.Unlock()
		return nil, err
	}
	if err := c.applySiteFile(ctx, r.s.Name); err != nil {
		_, _ = c.db.ExecContext(ctx, "DELETE FROM site_domains WHERE domain = ?", d)
		siteMu.Unlock()
		c.record(ctx, call, "site.domain_add", r.s.Name, d+": "+firstLineOf(err), false)
		return nil, rpc.Invalid(err.Error())
	}
	siteMu.Unlock()
	c.record(ctx, call, "site.domain_add", r.s.Name, d, true)
	c.startCustomCert(call, d, "", "Chứng chỉ SSL cho "+d)
	return &rpc.CustomDomainResp{CustomDomain: c.customView(row), Created: true}, nil
}

// removeCustom detaches a customer's domain and deletes its certificate.
func (c *Core) removeCustom(ctx context.Context, call *rpc.Call, site, domain string) error {
	d, err := nginx.NormalizeDomain(domain)
	if err != nil {
		return errNoCustom
	}
	siteMu.Lock()
	defer siteMu.Unlock()
	row, err := c.loadCustom(ctx, d)
	if err != nil {
		return err
	}
	if row.site != site {
		return errNoCustom
	}
	if _, err := c.db.ExecContext(ctx, "DELETE FROM site_domains WHERE domain = ?", d); err != nil {
		return err
	}
	if err := c.applySiteFile(ctx, site); err != nil {
		b, _ := json.Marshal(row.cert)
		_, _ = c.db.ExecContext(ctx, "INSERT INTO site_domains(domain, site, cert, created_at, added_by) VALUES(?, ?, ?, ?, ?)",
			row.domain, row.site, string(b), row.created, row.addedBy)
		c.record(ctx, call, "site.domain_remove", site, d+": "+firstLineOf(err), false)
		return rpc.Invalid(err.Error())
	}
	if !c.dev {
		_ = os.RemoveAll(nginx.CustomCertDir(d))
	}
	c.record(ctx, call, "site.domain_remove", site, d, true)
	return nil
}

// dropSiteCustoms forgets a deleted site's customers' domains.
func (c *Core) dropSiteCustoms(ctx context.Context, site string) {
	rows, err := c.siteCustoms(ctx, site)
	if err != nil {
		return
	}
	for _, r := range rows {
		if !c.dev {
			_ = os.RemoveAll(nginx.CustomCertDir(r.domain))
		}
	}
	_, _ = c.db.ExecContext(ctx, "DELETE FROM site_domains WHERE site = ?", site)
}

// startCustomCert runs issueCustomCert as a job; false if one is running.
func (c *Core) startCustomCert(call *rpc.Call, domain, replaces, title string) bool {
	_, err := c.jobs.Start("ssl", customJobKey(domain), title,
		func(ctx context.Context, log jobs.Log) error { return c.issueCustomCert(ctx, log, domain, replaces) },
		func(err error) {
			action, d := "site.domain_ssl", domain
			if replaces != "" || call == nil {
				action = "site.domain_ssl_renew"
			}
			if err != nil {
				d += ": " + firstLineOf(err)
			}
			site := ""
			if r, lerr := c.loadCustom(context.Background(), domain); lerr == nil {
				site = r.site
			}
			c.record(context.Background(), call, action, site, d, err == nil)
		})
	return err == nil
}

// obtain asks the CA for a certificate (tests replace it).
func (c *Core) obtain(ctx context.Context, domains []string, email, replaces string) (*acme.Issued, error) {
	if c.obtainHook != nil {
		return c.obtainHook(ctx, domains, email, replaces)
	}
	return c.acme.Obtain(ctx, domains, email, replaces)
}

// issueCustomCert obtains (or renews) one customer's certificate and
// gives the name its own HTTPS server.
func (c *Core) issueCustomCert(ctx context.Context, log jobs.Log, domain, replaces string) error {
	row, err := c.loadCustom(ctx, domain)
	if err != nil {
		return err
	}
	email := row.cert.Email
	if email == "" {
		if s, err := c.loadSite(ctx, row.site); err == nil {
			email = s.cert.Email
		}
	}
	log.Printf("Xin chứng chỉ cho %s từ %s", domain, c.acme.DirURL)
	if chk := checkDomain(ctx, domain); chk.Error != "" {
		log.Printf("Cảnh báo: %s: %s", domain, chk.Error)
	} else if !chk.PointsHere {
		log.Printf("%s trỏ về %s (qua proxy như Cloudflare là bình thường; Cloudflare cần chuyển /.well-known/acme-challenge/ về VPS này)",
			domain, strings.Join(chk.Addresses, ", "))
	}
	iss, err := c.obtain(ctx, []string{domain}, email, replaces)
	now := c.now().Unix()
	if err != nil {
		row.cert.LastError, row.cert.LastTry = firstLineOf(err), now
		_ = c.saveCustomCert(ctx, domain, row.cert)
		return err
	}
	log.Printf("Đã cấp: %s (%s), hết hạn %s", iss.Info.Issuer, iss.Info.KeyType, iss.Info.NotAfter.Format("02/01/2006 15:04"))

	siteMu.Lock()
	row, err = c.loadCustom(ctx, domain)
	if err != nil {
		siteMu.Unlock()
		return errors.New("tên miền đã bị gỡ trong lúc xin chứng chỉ")
	}
	dir := nginx.CustomCertDir(domain)
	oldCert, errC := os.ReadFile(filepath.Join(dir, "fullchain.pem"))
	oldKey, errK := os.ReadFile(filepath.Join(dir, "privkey.pem"))
	if !c.dev {
		if err := writeCertTo(dir, iss.Cert, iss.Key); err != nil {
			siteMu.Unlock()
			return err
		}
	}
	prev := row.cert
	row.cert = rpc.SiteCert{Mode: "letsencrypt", Issuer: iss.Info.Issuer, IssuerOrg: iss.Info.IssuerOrg, Domains: iss.Info.Domains,
		NotBefore: iss.Info.NotBefore.Unix(), NotAfter: iss.Info.NotAfter.Unix(), KeyType: iss.Info.KeyType, Email: email,
		Test: !c.acme.Production(), LastTry: now}
	if err := c.saveCustomCert(ctx, domain, row.cert); err != nil {
		siteMu.Unlock()
		return err
	}
	if err := c.applySiteFile(ctx, row.site); err != nil {
		if !c.dev {
			if errC == nil && errK == nil {
				_ = writeCertTo(dir, oldCert, oldKey)
			} else {
				_ = os.RemoveAll(dir)
			}
		}
		prev.LastError, prev.LastTry = "cài chứng chỉ vào nginx: "+firstLineOf(err), now
		_ = c.saveCustomCert(ctx, domain, prev)
		siteMu.Unlock()
		return fmt.Errorf("cài chứng chỉ vào nginx: %w", err)
	}
	siteMu.Unlock()

	at, rerr := iss.Info.NotAfter, errors.New("no CA")
	if c.obtainHook == nil {
		at, _, rerr = c.acme.Renewal(ctx, iss.Cert, email, c.now())
	}
	if rerr != nil {
		at = iss.Info.NotAfter.Add(-iss.Info.NotAfter.Sub(iss.Info.NotBefore) / 3)
	}
	row.cert.RenewAt = at.Unix()
	_ = c.saveCustomCert(ctx, domain, row.cert)
	log.Printf("HTTPS đã bật cho %s. Panel sẽ tự gia hạn (dự kiến %s).", domain, at.Format("02/01/2006"))
	return nil
}

// renewCustomCerts retries customers' first certificates that failed (or
// were cut short by a restart) and renews the ones that are due.
func (c *Core) renewCustomCerts(ctx context.Context) {
	rows, err := c.allCustoms(ctx)
	if err != nil {
		return
	}
	now := c.now()
	for _, r := range rows {
		if j := c.jobs.Latest(customJobKey(r.domain)); j != nil && j.State == "running" {
			continue
		}
		if r.cert.Mode == "" {
			if now.Unix()-r.cert.LastTry >= int64(customRetry.Seconds()) {
				c.startCustomCert(nil, r.domain, "", "Chứng chỉ SSL cho "+r.domain)
			}
			continue
		}
		chain, err := os.ReadFile(filepath.Join(nginx.CustomCertDir(r.domain), "fullchain.pem"))
		if err != nil {
			continue
		}
		at, ariID, err := c.acme.Renewal(ctx, chain, r.cert.Email, now)
		if err == nil {
			r.cert.RenewAt = at.Unix()
			_ = c.saveCustomCert(ctx, r.domain, r.cert)
		} else {
			at = time.Unix(r.cert.RenewAt, 0)
		}
		if now.Before(at) || (r.cert.LastError != "" && now.Unix()-r.cert.LastTry < int64(customRetry.Seconds())) {
			continue
		}
		c.startCustomCert(nil, r.domain, ariID, "Gia hạn SSL cho "+r.domain)
	}
}

// ---- the administrator's handlers ----

func (c *Core) sitesCustomList(ctx context.Context, _ *rpc.Call, req *rpc.CustomDomainReq) (*rpc.CustomDomainsResp, error) {
	if _, err := c.loadSite(ctx, req.Site); err != nil {
		return nil, err
	}
	rows, err := c.siteCustoms(ctx, req.Site)
	if err != nil {
		return nil, err
	}
	out := &rpc.CustomDomainsResp{Domains: make([]rpc.CustomDomain, 0, len(rows))}
	for _, r := range rows {
		out.Domains = append(out.Domains, c.customView(r))
	}
	return out, nil
}

func (c *Core) sitesCustomAdd(ctx context.Context, call *rpc.Call, req *rpc.CustomDomainReq) (*rpc.CustomDomainResp, error) {
	return c.addCustom(ctx, call, req.Site, req.Domain, actorOf(call))
}

func (c *Core) sitesCustomRemove(ctx context.Context, call *rpc.Call, req *rpc.CustomDomainReq) (*rpc.Empty, error) {
	if err := c.removeCustom(ctx, call, req.Site, req.Domain); err != nil {
		return nil, err
	}
	return &rpc.Empty{}, nil
}

// sitesCustomSSL asks for a customer's certificate again now.
func (c *Core) sitesCustomSSL(ctx context.Context, call *rpc.Call, req *rpc.CustomDomainReq) (*rpc.CustomDomain, error) {
	d, err := nginx.NormalizeDomain(req.Domain)
	if err != nil {
		return nil, errNoCustom
	}
	row, err := c.loadCustom(ctx, d)
	if err != nil {
		return nil, err
	}
	if row.site != req.Site {
		return nil, errNoCustom
	}
	if !c.startCustomCert(call, d, "", "Chứng chỉ SSL cho "+d) {
		return nil, rpc.Invalid("Đang xin chứng chỉ cho tên miền này rồi")
	}
	v := c.customView(row)
	return &v, nil
}

// ---- the remote API ----

func (c *Core) papiDomainAdd(ctx context.Context, call *rpc.Call, req *rpc.CustomDomainReq) (*rpc.CustomDomainResp, error) {
	if err := tokenSite(call.Token, req.Site); err != nil {
		return nil, err
	}
	return c.addCustom(ctx, call, req.Site, req.Domain, actorOf(call))
}

func (c *Core) papiDomainGet(ctx context.Context, call *rpc.Call, req *rpc.CustomDomainReq) (*rpc.CustomDomain, error) {
	if err := tokenSite(call.Token, req.Site); err != nil {
		return nil, err
	}
	if _, err := c.loadSite(ctx, req.Site); err != nil {
		return nil, err
	}
	d, err := nginx.NormalizeDomain(req.Domain)
	if err != nil {
		return nil, errNoCustom
	}
	row, err := c.loadCustom(ctx, d)
	if err != nil {
		return nil, err
	}
	if row.site != req.Site {
		return nil, errNoCustom
	}
	v := c.customView(row)
	return &v, nil
}

func (c *Core) papiDomainRemove(ctx context.Context, call *rpc.Call, req *rpc.CustomDomainReq) (*rpc.Empty, error) {
	if err := tokenSite(call.Token, req.Site); err != nil {
		return nil, err
	}
	if _, err := c.loadSite(ctx, req.Site); err != nil {
		return nil, err
	}
	if err := c.removeCustom(ctx, call, req.Site, req.Domain); err != nil {
		return nil, err
	}
	return &rpc.Empty{}, nil
}

// papiDocs lets the web tier hand out the API's documentation: the call
// itself has checked the token, like every other one of the remote API.
func (c *Core) papiDocs(context.Context, *rpc.Call, *rpc.Empty) (*rpc.Empty, error) {
	return &rpc.Empty{}, nil
}

// actorOf names who made a call in records kept with the data.
func actorOf(call *rpc.Call) string {
	switch {
	case call == nil:
		return "system"
	case call.Token != nil:
		return "api:" + call.Token.Name
	case call.Session != nil:
		return call.Session.Username
	}
	return "system"
}
