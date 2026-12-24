package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpanel/internal/acme"
	"vpanel/internal/jobs"
	"vpanel/internal/nginx"
	"vpanel/internal/phprt"
	"vpanel/internal/rpc"
	"vpanel/internal/tail"
)

// Websites: nginx server blocks made from rpc.SiteSettings, with
// certificates from Let's Encrypt (or uploaded) renewed by themselves.

var (
	errNoSite      = rpc.NewError(http.StatusNotFound, "not_found", "Không tìm thấy website")
	errNoNginx     = rpc.Invalid("Chưa cài nginx: cài trong Ứng dụng → Nginx trước")
	reEmail        = regexp.MustCompile(`^[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9.-]{1,190}\.[A-Za-z]{2,24}$`)
	siteMu         sync.Mutex // serialises changes to sites and nginx files
	renewEvery     = 6 * time.Hour
	certJobKeyBase = "ssl:"
)

type siteRow struct {
	s       rpc.SiteSettings
	cert    rpc.SiteCert
	ng      rpc.SiteNginx
	created int64
}

func (c *Core) allSites(ctx context.Context) ([]siteRow, error) {
	rows, err := c.db.QueryContext(ctx, "SELECT settings, cert, nginx, created_at FROM sites ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []siteRow
	for rows.Next() {
		var rs, rc, rn string
		var r siteRow
		if err := rows.Scan(&rs, &rc, &rn, &r.created); err != nil {
			return nil, err
		}
		if json.Unmarshal([]byte(rs), &r.s) != nil {
			continue
		}
		_ = json.Unmarshal([]byte(rc), &r.cert)
		_ = json.Unmarshal([]byte(rn), &r.ng)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (c *Core) loadSite(ctx context.Context, name string) (siteRow, error) {
	var r siteRow
	if nginx.ValidName(name) != nil {
		return r, errNoSite
	}
	var rs, rc, rn string
	err := c.db.QueryRowContext(ctx, "SELECT settings, cert, nginx, created_at FROM sites WHERE name = ?", name).Scan(&rs, &rc, &rn, &r.created)
	if errors.Is(err, sql.ErrNoRows) {
		return r, errNoSite
	}
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal([]byte(rs), &r.s); err != nil {
		return r, err
	}
	_ = json.Unmarshal([]byte(rc), &r.cert)
	_ = json.Unmarshal([]byte(rn), &r.ng)
	return r, nil
}

func (c *Core) saveCert(ctx context.Context, name string, cert rpc.SiteCert) error {
	b, _ := json.Marshal(cert)
	_, err := c.db.ExecContext(ctx, "UPDATE sites SET cert = ? WHERE name = ?", string(b), name)
	return err
}

// target is where a site's requests go.
func (c *Core) siteTarget(ctx context.Context, s rpc.SiteSettings) (string, error) {
	switch s.Kind {
	case nginx.KindStatic, nginx.KindPHP:
		return s.Root, nil
	case nginx.KindProxy:
		return s.Upstream, nil
	case nginx.KindProject:
		p, _, err := c.loadProject(ctx, s.Project)
		if err != nil {
			return "", rpc.Invalid("Không có project tên " + s.Project)
		}
		if p.Port <= 0 {
			return "", rpc.Invalid("Project " + s.Project + " chưa đặt port")
		}
		return "http://127.0.0.1:" + strconv.Itoa(p.Port), nil
	}
	return "", rpc.Invalid("Loại website không hợp lệ")
}

// render makes the site's nginx file: the administrator's own in mode
// "full", the panel's (with the snippets) otherwise.
func (c *Core) renderSite(ctx context.Context, r siteRow) (string, error) {
	if c.sitePaused(ctx, r.s.Name) > 0 {
		return c.renderPaused(ctx, r)
	}
	if r.ng.Mode == nginx.ModeFull && r.ng.Full != "" {
		return r.ng.Full, nil
	}
	return c.renderPanelSite(ctx, r)
}

// renderPaused is the file of a paused website: its names and certificates,
// and nothing that depends on what is behind it.
func (c *Core) renderPaused(ctx context.Context, r siteRow) (string, error) {
	customs, err := c.customNginx(ctx, r.s.Name)
	if err != nil {
		return "", err
	}
	return nginx.RenderSite(nginx.Site{Name: r.s.Name, Domains: r.s.Domains, Kind: nginx.KindProxy, Upstream: "http://127.0.0.1:9",
		Paused: true, HTTPS: r.cert.Mode != "", ForceHTTPS: r.s.ForceHTTPS, HSTS: r.s.HSTS, Custom: customs,
		CloudflareOnly: c.siteCloudflare(ctx, r.s.Name)}, c.web.HostOptions(ctx))
}

func (c *Core) renderPanelSite(ctx context.Context, r siteRow) (string, error) {
	target, err := c.siteTarget(ctx, r.s)
	if err != nil {
		return "", err
	}
	ns := nginx.Site{Name: r.s.Name, Domains: r.s.Domains, Kind: r.s.Kind, HTTPS: r.cert.Mode != "",
		ForceHTTPS: r.s.ForceHTTPS, HSTS: r.s.HSTS, MaxBodyMB: r.s.MaxBodyMB, TimeoutSec: r.s.TimeoutSec, Streaming: r.s.Streaming,
		AllowHidden:  r.s.AllowHidden,
		CustomServer: r.ng.Server, CustomLocation: r.ng.Location}
	rule := c.siteRate(ctx, r.s.Name)
	ns.RateLimit, ns.RateBurst = rule.Rate, rule.Burst
	ns.CloudflareOnly = c.siteCloudflare(ctx, r.s.Name)
	apis := c.siteAPIs(ctx, r.s.Name)
	ns.APIRules, ns.OthersMax = apis.Rules, apis.Others
	if ns.Custom, err = c.customNginx(ctx, r.s.Name); err != nil {
		return "", err
	}
	switch r.s.Kind {
	case nginx.KindStatic:
		ns.Root = target
	case nginx.KindPHP:
		ns.Root, ns.PHPSocket, ns.FastCGICache, ns.CacheMinutes, ns.NoExecDirs =
			target, phprt.Socket(r.s.Name), r.s.FastCGICache, r.s.CacheMinutes, r.s.NoExecDirs
		// PHP's own limit stops a script first; nginx waits a little longer.
		ns.TimeoutSec = c.sitePHP(ctx, r.s).TimeoutSec + 10
	default:
		ns.Upstream = target
		if r.s.Kind == nginx.KindProject {
			if p, _, err := c.loadProject(ctx, r.s.Project); err == nil {
				ns.CopyPorts, ns.Sticky = p.CopyPorts, p.Sticky
			}
		}
	}
	return nginx.RenderSite(ns, c.web.HostOptions(ctx))
}

// normalizeSite checks settings and fills defaults.
func (c *Core) normalizeSite(ctx context.Context, s rpc.SiteSettings, existing string) (rpc.SiteSettings, error) {
	var doms []string
	seen := map[string]bool{}
	for _, d := range s.Domains {
		if strings.TrimSpace(d) == "" {
			continue
		}
		n, err := nginx.NormalizeSiteDomain(d)
		if err != nil {
			return s, rpc.Invalid(err.Error())
		}
		if !seen[n] {
			seen[n] = true
			doms = append(doms, n)
		}
	}
	if len(doms) == 0 || len(doms) > 30 {
		return s, rpc.Invalid("Cần từ 1 đến 30 tên miền")
	}
	s.Domains = doms
	// "*.example.com" names the site wildcard-example-com, its folder
	// wildcard.example.com.
	base := strings.Replace(doms[0], "*", "wildcard", 1)
	if existing != "" {
		s.Name = existing
	} else if s.Name == "" {
		s.Name = strings.Trim(strings.ReplaceAll(base, ".", "-"), "-")
		if len(s.Name) > 63 {
			s.Name = strings.Trim(s.Name[:63], "-")
		}
	}
	if err := nginx.ValidName(s.Name); err != nil {
		return s, rpc.Invalid(err.Error())
	}
	if s.Name == "check" { // GET /api/sites/check is the DNS check
		return s, rpc.Invalid("Tên website \"check\" được dành riêng, hãy chọn tên khác")
	}
	if pmaReserved(s.Name) && existing == "" {
		return s, rpc.Invalid("Tên website \"" + s.Name + "\" được dành cho phpMyAdmin, hãy chọn tên khác")
	}
	switch s.Kind {
	case nginx.KindStatic:
		if strings.TrimSpace(s.Root) == "" {
			s.Root = nginx.WebRoot + "/" + base
		}
		s.Upstream, s.Project = "", ""
	case nginx.KindPHP:
		if strings.TrimSpace(s.Root) == "" {
			s.Root = nginx.WebRoot + "/" + base
		}
		s.Upstream, s.Project, s.Streaming = "", "", false
		if !phprt.ValidMinor(s.PHP) {
			return s, rpc.Invalid("Hãy chọn phiên bản PHP cho website")
		}
		if !c.php.IsInstalled(s.PHP) && !c.dev {
			return s, rpc.Invalid("Chưa cài PHP " + s.PHP + ": cài trong Ứng dụng → PHP trước")
		}
		if s.PHPMemoryMB != 0 && (s.PHPMemoryMB < 32 || s.PHPMemoryMB > 4096) {
			return s, rpc.Invalid("Giới hạn RAM mỗi yêu cầu PHP phải từ 32 đến 4096 MB")
		}
		if s.PHPChildren < 0 || s.PHPChildren > 256 {
			return s, rpc.Invalid("Số tiến trình PHP phải từ 1 đến 256")
		}
		if s.TimeoutSec != 0 && (s.TimeoutSec < 5 || s.TimeoutSec > 3600) {
			return s, rpc.Invalid("Thời gian chạy tối đa của PHP phải từ 5 đến 3600 giây")
		}
		if s.CacheMinutes < 0 || s.CacheMinutes > 1440 {
			return s, rpc.Invalid("Thời gian giữ cache phải từ 1 đến 1440 phút")
		}
		dirs, err := nginx.NormalizeNoExec(s.NoExecDirs)
		if err != nil {
			return s, rpc.Invalid(err.Error())
		}
		s.NoExecDirs = dirs
	case nginx.KindProxy:
		u, err := nginx.NormalizeUpstream(s.Upstream)
		if err != nil {
			return s, rpc.Invalid(err.Error())
		}
		s.Upstream, s.Root, s.Project = u, "", ""
	case nginx.KindProject:
		if _, _, err := c.loadProject(ctx, s.Project); err != nil {
			return s, rpc.Invalid("Không có project tên " + s.Project)
		}
		s.Root, s.Upstream = "", ""
	default:
		return s, rpc.Invalid("Loại website phải là static, php, proxy hoặc project")
	}
	if s.Kind != nginx.KindPHP {
		s.PHP, s.PHPMemoryMB, s.PHPChildren, s.PHPAllowExec = "", 0, 0, false
		s.FastCGICache, s.CacheMinutes, s.NoExecDirs = false, 0, nil
	}
	if s.Kind != nginx.KindProxy && s.Kind != nginx.KindProject {
		s.AllowHidden = false
	}
	// Every domain belongs to one site only.
	all, err := c.allSites(ctx)
	if err != nil {
		return s, err
	}
	for _, o := range all {
		if o.s.Name == s.Name {
			continue
		}
		for _, d := range o.s.Domains {
			if seen[d] {
				return s, rpc.Invalid(fmt.Sprintf("Tên miền %s đã thuộc website %s", d, o.s.Name))
			}
		}
	}
	customs, err := c.allCustoms(ctx)
	if err != nil {
		return s, err
	}
	for _, cr := range customs {
		if seen[cr.domain] {
			return s, rpc.Invalid(fmt.Sprintf("Tên miền %s đang là tên miền khách của website %s; gỡ nó ở đó trước", cr.domain, cr.site))
		}
	}
	// Let the renderer check the rest (paths, sizes, timeouts).
	if _, err := nginx.RenderSite(nginx.Site{Name: s.Name, Domains: s.Domains, Kind: s.Kind, Root: s.Root,
		Upstream: firstNonEmpty(s.Upstream, "http://127.0.0.1:1"), MaxBodyMB: s.MaxBodyMB, TimeoutSec: s.TimeoutSec,
		PHPSocket: phprt.Socket(s.Name), NoExecDirs: s.NoExecDirs, CacheMinutes: s.CacheMinutes}, nginx.Options{}); err != nil {
		return s, rpc.Invalid(err.Error())
	}
	return s, nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (c *Core) siteView(ctx context.Context, r siteRow) rpc.Site {
	var use unitUse
	if r.s.Kind == nginx.KindPHP && !c.dev {
		use.state, use.memMB = c.unitInfo(ctx, phprt.UnitName(r.s.Name))
	}
	return c.siteViewWith(ctx, r, use)
}

// siteViewWith is siteView with the state of the website's php-fpm (PHP
// websites) already read.
func (c *Core) siteViewWith(ctx context.Context, r siteRow, use unitUse) rpc.Site {
	v := rpc.Site{SiteSettings: r.s, CreatedAt: r.created, Cert: r.cert, RateLimit: c.siteRate(ctx, r.s.Name),
		CloudflareOnly: c.siteCloudflare(ctx, r.s.Name), PausedAt: c.sitePausedAt(ctx, r.s.Name),
		DetachedAt: c.siteDetached(ctx, r.s.Name), RedisPrefix: c.siteRedisPrefix(ctx, r.s.Name)}
	v.Target, _ = c.siteTarget(ctx, r.s)
	if v.Domains == nil {
		v.Domains = []string{}
	}
	if v.Cert.Domains == nil {
		v.Cert.Domains = []string{}
	}
	v.Job = c.jobs.Latest(certJobKeyBase + r.s.Name)
	if v.NoExecDirs == nil {
		v.NoExecDirs = []string{}
	}
	if r.s.Kind == nginx.KindPHP {
		v.PHPState = c.sitePHPState(ctx, r.s, use)
	}
	return v
}

// sitePHPDefaults: what the form offers for a new PHP website.
func (c *Core) sitePHPDefaults(ctx context.Context) rpc.SitePHPDefaults {
	p := c.phpPlan()
	out := rpc.SitePHPDefaults{Versions: []string{}, MemoryLimitMB: p.SiteMemoryLimitMB, Children: p.SiteMaxChildren,
		PM: p.PM, NoExecDirs: nginx.DefaultNoExecDirs}
	for _, v := range c.php.Installed(ctx) {
		out.Versions = append(out.Versions, v.Minor)
	}
	return out
}

// serverIPs are this machine's global addresses.
func serverIPs() []string {
	out := []string{}
	ifs, err := net.InterfaceAddrs()
	if err != nil {
		return out
	}
	for _, a := range ifs {
		p, err := netip.ParsePrefix(a.String())
		if err != nil {
			continue
		}
		ip := p.Addr()
		if ip.IsGlobalUnicast() && !ip.IsPrivate() || ip.IsGlobalUnicast() && ip.Is4() {
			if !ip.IsLinkLocalUnicast() {
				out = append(out, ip.String())
			}
		}
	}
	sort.Strings(out)
	return out
}

func (c *Core) webServer(ctx context.Context) rpc.WebServer {
	ws := rpc.WebServer{ServerIPs: serverIPs()}
	if v, ok := c.web.Installed(ctx); ok {
		ws.Installed, ws.Version = true, v
		st, _ := c.unitInfo(ctx, nginx.Unit)
		ws.Running = st == "active"
	}
	return ws
}

func (c *Core) sitesList(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.SitesResp, error) {
	all, err := c.allSites(ctx)
	if err != nil {
		return nil, err
	}
	out := &rpc.SitesResp{Sites: []rpc.Site{}, Server: c.webServer(ctx), PHP: c.sitePHPDefaults(ctx)}
	// One question to systemd for every PHP website, not one each.
	var units []string
	for _, r := range all {
		if r.s.Kind == nginx.KindPHP && !c.dev {
			units = append(units, phprt.UnitName(r.s.Name))
		}
	}
	uses := c.unitInfos(ctx, units)
	for _, r := range all {
		out.Sites = append(out.Sites, c.siteViewWith(ctx, r, uses[phprt.UnitName(r.s.Name)]))
	}
	return out, nil
}

func (c *Core) sitesGet(ctx context.Context, _ *rpc.Call, req *rpc.SiteNameReq) (*rpc.Site, error) {
	r, err := c.loadSite(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	v := c.siteView(ctx, r)
	return &v, nil
}

// prepareRoot creates a static site's folder with a placeholder page.
func (c *Core) prepareRoot(s rpc.SiteSettings) {
	if (s.Kind != nginx.KindStatic && s.Kind != nginx.KindPHP) || c.dev {
		return
	}
	if err := c.fs.MkdirAll(s.Root); err != nil {
		return
	}
	if s.Kind == nginx.KindPHP {
		c.preparePHPRoot(s)
		return
	}
	idx := s.Root + "/index.html"
	if _, err := os.Stat(idx); err == nil {
		return
	}
	page := "<!doctype html><meta charset=\"utf-8\"><title>" + s.Domains[0] + "</title>" +
		"<p style=\"font:16px system-ui;margin:3em auto;max-width:36em\">Website <b>" + s.Domains[0] +
		"</b> đã được tạo. Tải file của bạn lên thư mục " + s.Root + " bằng trình quản lý file.</p>\n"
	_, _ = c.fs.Write(&rpc.FileWriteReq{Path: idx, Content: page, Create: true})
}

func (c *Core) sitesCreate(ctx context.Context, call *rpc.Call, req *rpc.SiteSettings) (*rpc.Site, error) {
	if _, ok := c.web.Installed(ctx); !ok && !c.dev {
		return nil, errNoNginx
	}
	siteMu.Lock()
	defer siteMu.Unlock()
	s, err := c.normalizeSite(ctx, *req, "")
	if err != nil {
		return nil, err
	}
	if _, err := c.loadSite(ctx, s.Name); err == nil {
		return nil, rpc.Invalid("Đã có website tên " + s.Name)
	}
	c.dropSiteState(ctx, s.Name)
	r := siteRow{s: s, created: c.now().Unix()}
	conf, err := c.renderSite(ctx, r)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	c.prepareRoot(s)
	if s.Kind == nginx.KindPHP {
		if err := c.applySitePHP(ctx, s, true); err != nil {
			c.record(ctx, call, "site.create", s.Name, firstLineOf(err), false)
			c.dropSitePHP(ctx, s)
			return nil, rpc.Invalid(err.Error())
		}
	}
	undoPHP := func() {
		if s.Kind == nginx.KindPHP {
			c.dropSitePHP(ctx, s)
		}
	}
	if err := c.web.Apply(ctx, map[string]string{nginx.SiteFile(s.Name): conf}); err != nil {
		c.record(ctx, call, "site.create", s.Name, firstLineOf(err), false)
		undoPHP()
		return nil, rpc.Invalid(err.Error())
	}
	b, _ := json.Marshal(s)
	if _, err := c.db.ExecContext(ctx, "INSERT INTO sites(name, settings, cert, created_at) VALUES(?, ?, '{}', ?)",
		s.Name, string(b), r.created); err != nil {
		_ = c.web.Apply(ctx, map[string]string{nginx.SiteFile(s.Name): ""})
		undoPHP()
		return nil, err
	}
	c.record(ctx, call, "site.create", s.Name, strings.Join(s.Domains, ", ")+" → "+s.Kind, true)
	v := c.siteView(ctx, r)
	return &v, nil
}

func (c *Core) sitesUpdate(ctx context.Context, call *rpc.Call, req *rpc.SiteSettings) (_ *rpc.Site, err error) {
	siteMu.Lock()
	defer siteMu.Unlock()
	r, err := c.loadSite(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	s, err := c.normalizeSite(ctx, *req, r.s.Name)
	if err != nil {
		return nil, err
	}
	next := siteRow{s: s, cert: r.cert, ng: r.ng, created: r.created}
	// Another target: a website taken off its project is in use again.
	if at := c.siteDetached(ctx, s.Name); at > 0 && (s.Kind != r.s.Kind || s.Project != r.s.Project) {
		if err := c.db.SetSettingJSON(ctx, detachedKey(s.Name), 0); err != nil {
			return nil, err
		}
		defer func() {
			if err != nil {
				_ = c.db.SetSettingJSON(ctx, detachedKey(s.Name), at)
			}
		}()
	}
	// A certificate that no longer covers every name stays usable for the
	// names it has; a new one is needed for the rest.
	conf, err := c.renderSite(ctx, next)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	c.prepareRoot(s)
	wasPHP, isPHP := r.s.Kind == nginx.KindPHP, s.Kind == nginx.KindPHP
	if isPHP {
		if err := c.applySitePHP(ctx, s, !wasPHP || r.s.Root != s.Root); err != nil {
			c.record(ctx, call, "site.update", s.Name, firstLineOf(err), false)
			if wasPHP {
				_ = c.applySitePHP(ctx, r.s, false)
			}
			return nil, rpc.Invalid(err.Error())
		}
	}
	if err := c.web.Apply(ctx, map[string]string{nginx.SiteFile(s.Name): conf}); err != nil {
		c.record(ctx, call, "site.update", s.Name, firstLineOf(err), false)
		if wasPHP {
			_ = c.applySitePHP(ctx, r.s, false)
		} else if isPHP {
			c.dropSitePHP(ctx, s)
		}
		return nil, rpc.Invalid(err.Error())
	}
	if wasPHP && (!isPHP || r.s.Root != s.Root) {
		// The old folder is not the website's any more.
		if !isPHP {
			c.dropSitePHP(ctx, r.s)
		} else if !c.dev {
			_ = c.fs.ChownTree(r.s.Root, 0, 0)
			_ = os.Chmod(c.apps.ExecPath(r.s.Root), 0o755)
		}
	}
	b, _ := json.Marshal(s)
	if _, err := c.db.ExecContext(ctx, "UPDATE sites SET settings = ? WHERE name = ?", string(b), s.Name); err != nil {
		return nil, err
	}
	c.record(ctx, call, "site.update", s.Name, strings.Join(s.Domains, ", "), true)
	v := c.siteView(ctx, next)
	return &v, nil
}

func (c *Core) sitesDelete(ctx context.Context, call *rpc.Call, req *rpc.SiteDeleteReq) (*rpc.Empty, error) {
	siteMu.Lock()
	defer siteMu.Unlock()
	r, err := c.loadSite(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if err := c.web.Apply(ctx, map[string]string{nginx.SiteFile(r.s.Name): ""}); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	if !c.dev {
		_ = os.RemoveAll(nginx.SiteCertDir(r.s.Name))
		_ = os.RemoveAll(nginx.APICacheDir(r.s.Name))
	}
	c.dropSiteCustoms(ctx, r.s.Name)
	if r.s.Kind == nginx.KindPHP {
		c.dropSitePHP(ctx, r.s)
	}
	if req.DeleteFiles && (r.s.Kind == nginx.KindStatic || r.s.Kind == nginx.KindPHP) && r.s.Root != nginx.WebRoot {
		if err := c.fs.Delete(&rpc.FileDeleteReq{Paths: []string{r.s.Root}}); err != nil {
			c.log.Warn("site files not moved to the recycle bin", "site", r.s.Name, "err", err)
		}
	}
	if _, err := c.db.ExecContext(ctx, "DELETE FROM sites WHERE name = ?", r.s.Name); err != nil {
		return nil, err
	}
	_, _ = c.db.ExecContext(ctx, "DELETE FROM site_nginx_history WHERE site = ?", r.s.Name)
	c.dropSiteState(ctx, r.s.Name)
	c.cf.set(r.s.Name, nil)
	detail := "giữ thư mục"
	if req.DeleteFiles {
		detail = "chuyển thư mục vào thùng rác"
	}
	c.record(ctx, call, "site.delete", r.s.Name, detail, true)
	return &rpc.Empty{}, nil
}

// dropSiteState forgets what is kept about a website beside its row. A new
// one starts with it too: one deleted by 0.31.1 left its Redis prefix behind.
func (c *Core) dropSiteState(ctx context.Context, name string) {
	for _, k := range []string{rateKey(name), cloudflareKey(name), apiKey(name), pausedKey(name), detachedKey(name), siteRedisKey(name), guardKey(name)} {
		if _, err := c.db.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", k); err != nil {
			c.log.Warn("website's setting not deleted", "key", k, "err", err)
		}
	}
	for _, t := range []string{"site_hours", "traffic_suspects"} {
		if _, err := c.db.ExecContext(ctx, "DELETE FROM "+t+" WHERE site = ?", name); err != nil {
			c.log.Warn("website's traffic not deleted", "table", t, "err", err)
		}
	}
	c.dropWatch(ctx, watchSite, name)
	c.usual.forget(name)
}

// sitesForProject: sites that send requests to a project. One taken off it
// does not, and does not keep the project from being deleted.
func (c *Core) sitesForProject(ctx context.Context, project string) []string {
	var out []string
	all, _ := c.allSites(ctx)
	for _, r := range all {
		if r.s.Kind == nginx.KindProject && r.s.Project == project && c.siteDetached(ctx, r.s.Name) == 0 {
			out = append(out, r.s.Name)
		}
	}
	return out
}

// reapplyProjectSites rewrites the sites of a project (its port changed).
func (c *Core) reapplyProjectSites(ctx context.Context, project string) error {
	siteMu.Lock()
	defer siteMu.Unlock()
	var failed error
	files := map[string]string{}
	all, _ := c.allSites(ctx)
	for _, r := range all {
		if r.s.Kind != nginx.KindProject || r.s.Project != project {
			continue
		}
		conf, err := c.renderSite(ctx, r)
		if err != nil {
			failed = fmt.Errorf("website %s: %w", r.s.Name, err)
			continue
		}
		files[nginx.SiteFile(r.s.Name)] = conf
	}
	if len(files) > 0 {
		if err := c.web.Apply(ctx, files); err != nil {
			failed = err
		}
	}
	if failed != nil {
		c.log.Warn("project sites not updated", "project", project, "err", failed)
	}
	return failed
}

// ---- certificates ----

func writeCert(name string, cert, key []byte) error {
	return writeCertTo(nginx.SiteCertDir(name), cert, key)
}

// writeCertTo puts a certificate and its key in dir (root-only).
func writeCertTo(dir string, cert, key []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o700)
	for _, f := range []struct {
		n    string
		data []byte
		mode os.FileMode
	}{{"privkey.pem", key, 0o600}, {"fullchain.pem", cert, 0o644}} {
		p := filepath.Join(dir, f.n)
		if err := os.WriteFile(p+".tmp", f.data, f.mode); err != nil {
			return err
		}
		_ = os.Chmod(p+".tmp", f.mode)
		if err := os.Rename(p+".tmp", p); err != nil {
			return err
		}
	}
	return nil
}

// installCert puts a certificate in place and turns the site's HTTPS on;
// if nginx refuses it, the previous files come back.
func (c *Core) installCert(ctx context.Context, r siteRow, cert, key []byte, info acme.Info, mode, email string) (siteRow, error) {
	dir := nginx.SiteCertDir(r.s.Name)
	oldCert, errC := os.ReadFile(filepath.Join(dir, "fullchain.pem"))
	oldKey, errK := os.ReadFile(filepath.Join(dir, "privkey.pem"))
	if !c.dev {
		if err := writeCert(r.s.Name, cert, key); err != nil {
			return r, err
		}
	}
	next := r
	next.cert = rpc.SiteCert{Mode: mode, Issuer: info.Issuer, IssuerOrg: info.IssuerOrg, Domains: info.Domains,
		NotBefore: info.NotBefore.Unix(), NotAfter: info.NotAfter.Unix(), KeyType: info.KeyType, Email: email,
		Test: mode == "letsencrypt" && !c.acme.Production()}
	conf, err := c.renderSite(ctx, next)
	if err == nil {
		err = c.web.Apply(ctx, map[string]string{nginx.SiteFile(r.s.Name): conf})
	}
	if err != nil {
		if c.dev {
			return r, err
		}
		if errC == nil && errK == nil {
			_ = writeCert(r.s.Name, oldCert, oldKey)
		} else {
			_ = os.RemoveAll(dir)
		}
		return r, err
	}
	if err := c.saveCert(ctx, r.s.Name, next.cert); err != nil {
		return r, err
	}
	return next, nil
}

func (c *Core) sitesSSL(ctx context.Context, call *rpc.Call, req *rpc.SiteSSLReq) (*rpc.SiteSSLResp, error) {
	r, err := c.loadSite(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	if _, ok := c.web.Installed(ctx); !ok && !c.dev {
		return nil, errNoNginx
	}
	switch req.Mode {
	case "letsencrypt":
		if !req.AgreeTOS {
			return nil, rpc.Invalid("Cần đồng ý với thỏa thuận thuê bao của Let's Encrypt để xin chứng chỉ")
		}
		email := strings.TrimSpace(req.Email)
		if email != "" && !reEmail.MatchString(email) {
			return nil, rpc.Invalid("Email không hợp lệ")
		}
		if w := wildcardOf(r.s.Domains); w != "" {
			return nil, rpc.Invalid(errWildcardLE(w))
		}
		name := r.s.Name
		j, err := c.jobs.Start("ssl", certJobKeyBase+name, "Chứng chỉ SSL cho "+r.s.Domains[0],
			func(ctx context.Context, log jobs.Log) error { return c.issueCert(ctx, log, name, email, "") },
			func(err error) {
				d := strings.Join(r.s.Domains, ", ")
				if err != nil {
					d += ": " + firstLineOf(err)
				}
				c.record(context.Background(), call, "site.ssl", name, d, err == nil)
			})
		if err != nil {
			return nil, rpc.Invalid("Đang xin chứng chỉ cho website này rồi")
		}
		return &rpc.SiteSSLResp{Job: &j}, nil
	case "custom":
		cert, key := []byte(strings.TrimSpace(req.Cert)+"\n"), []byte(strings.TrimSpace(req.Key)+"\n")
		if len(cert) > 64<<10 || len(key) > 16<<10 {
			return nil, rpc.Invalid("File chứng chỉ quá lớn")
		}
		info, err := checkPair(cert, key)
		if err != nil {
			return nil, rpc.Invalid(err.Error())
		}
		siteMu.Lock()
		next, err := c.installCert(ctx, r, cert, key, info, "custom", "")
		siteMu.Unlock()
		c.record(ctx, call, "site.ssl", r.s.Name, "tải lên chứng chỉ "+info.Issuer, err == nil)
		if err != nil {
			return nil, rpc.Invalid(err.Error())
		}
		v := c.siteView(ctx, next)
		return &rpc.SiteSSLResp{Site: &v}, nil
	case "none":
		siteMu.Lock()
		defer siteMu.Unlock()
		next := r
		next.cert = rpc.SiteCert{}
		next.s.ForceHTTPS, next.s.HSTS = false, false
		conf, err := c.renderSite(ctx, next)
		if err == nil {
			err = c.web.Apply(ctx, map[string]string{nginx.SiteFile(r.s.Name): conf})
		}
		if err != nil {
			return nil, rpc.Invalid(err.Error())
		}
		if !c.dev {
			_ = os.RemoveAll(nginx.SiteCertDir(r.s.Name))
		}
		_ = c.saveCert(ctx, r.s.Name, next.cert)
		b, _ := json.Marshal(next.s)
		_, _ = c.db.ExecContext(ctx, "UPDATE sites SET settings = ? WHERE name = ?", string(b), r.s.Name)
		c.record(ctx, call, "site.ssl", r.s.Name, "gỡ chứng chỉ", true)
		v := c.siteView(ctx, next)
		return &rpc.SiteSSLResp{Site: &v}, nil
	}
	return nil, rpc.Invalid("Chế độ SSL phải là letsencrypt, custom hoặc none")
}

// wildcardOf returns the first "*." name of domains, "" when there is none.
func wildcardOf(domains []string) string {
	for _, d := range domains {
		if nginx.IsWildcard(d) {
			return d
		}
	}
	return ""
}

// errWildcardLE says why Let's Encrypt is not offered for a wildcard name.
func errWildcardLE(w string) string {
	return "Website có tên miền wildcard " + w + ": Let's Encrypt chỉ cấp loại này qua DNS, panel chưa hỗ trợ. " +
		"Hãy tải lên chứng chỉ phủ " + w + " (ví dụ Cloudflare Origin CA)"
}

// issueCert obtains (or renews) a site's certificate and installs it.
func (c *Core) issueCert(ctx context.Context, log jobs.Log, name, email, replaces string) error {
	r, err := c.loadSite(ctx, name)
	if err != nil {
		return err
	}
	if w := wildcardOf(r.s.Domains); w != "" {
		err := errors.New(errWildcardLE(w))
		r.cert.LastError, r.cert.LastTry = err.Error(), c.now().Unix()
		_ = c.saveCert(ctx, name, r.cert)
		return err
	}
	log.Printf("Xin chứng chỉ cho %s từ %s", strings.Join(r.s.Domains, ", "), c.acme.DirURL)
	for _, d := range r.s.Domains {
		chk := checkDomain(ctx, d)
		if chk.Error != "" {
			log.Printf("Cảnh báo: %s: %s", d, chk.Error)
		} else if !chk.PointsHere {
			log.Printf("Cảnh báo: %s trỏ về %s, không phải VPS này (%s); Let's Encrypt có thể không kiểm tra được",
				d, strings.Join(chk.Addresses, ", "), strings.Join(chk.ServerIPs, ", "))
		}
	}
	iss, err := c.acme.Obtain(ctx, r.s.Domains, email, replaces)
	now := c.now().Unix()
	if err != nil {
		r.cert.LastError, r.cert.LastTry = err.Error(), now
		_ = c.saveCert(ctx, name, r.cert)
		return err
	}
	log.Printf("Đã cấp: %s (%s), hết hạn %s", iss.Info.Issuer, iss.Info.KeyType, iss.Info.NotAfter.Format("02/01/2006 15:04"))
	siteMu.Lock()
	r, err = c.loadSite(ctx, name)
	if err == nil {
		r, err = c.installCert(ctx, r, iss.Cert, iss.Key, iss.Info, "letsencrypt", email)
	}
	siteMu.Unlock()
	if err != nil {
		return fmt.Errorf("cài chứng chỉ vào nginx: %w", err)
	}
	at, _, rerr := c.acme.Renewal(ctx, iss.Cert, email, c.now())
	if rerr != nil {
		at = iss.Info.NotAfter.Add(-iss.Info.NotAfter.Sub(iss.Info.NotBefore) / 3)
	}
	r.cert.RenewAt, r.cert.LastError, r.cert.LastTry = at.Unix(), "", now
	_ = c.saveCert(ctx, name, r.cert)
	log.Printf("HTTPS đã bật. Panel sẽ tự gia hạn (dự kiến %s).", at.Format("02/01/2006"))
	return nil
}

// checkPair validates an uploaded certificate and key.
func checkPair(cert, key []byte) (acme.Info, error) {
	info, err := acme.ParseInfo(cert)
	if err != nil {
		return info, errors.New("chứng chỉ không hợp lệ (cần PEM, chứng chỉ của website đứng đầu)")
	}
	if _, err := tlsPair(cert, key); err != nil {
		return info, errors.New("khóa riêng không khớp với chứng chỉ")
	}
	if time.Now().After(info.NotAfter) {
		return info, errors.New("chứng chỉ đã hết hạn")
	}
	return info, nil
}

// renewCerts renews Let's Encrypt certificates that are due.
func (c *Core) renewCerts(ctx context.Context) {
	all, err := c.allSites(ctx)
	if err != nil {
		return
	}
	now := c.now()
	for _, r := range all {
		if r.cert.Mode != "letsencrypt" {
			continue
		}
		if c.jobs.Latest(certJobKeyBase+r.s.Name) != nil && c.jobs.Latest(certJobKeyBase+r.s.Name).State == "running" {
			continue
		}
		chain, err := os.ReadFile(filepath.Join(nginx.SiteCertDir(r.s.Name), "fullchain.pem"))
		if err != nil {
			continue
		}
		at, ariID, err := c.acme.Renewal(ctx, chain, r.cert.Email, now)
		if err == nil {
			r.cert.RenewAt = at.Unix()
			_ = c.saveCert(ctx, r.s.Name, r.cert)
		}
		// After a failure, try again an hour later, not at every check.
		if now.Before(at) || (r.cert.LastError != "" && now.Unix()-r.cert.LastTry < 3600) {
			continue
		}
		name, email := r.s.Name, r.cert.Email
		_, _ = c.jobs.Start("ssl", certJobKeyBase+name, "Gia hạn SSL cho "+r.s.Domains[0],
			func(ctx context.Context, log jobs.Log) error { return c.issueCert(ctx, log, name, email, ariID) },
			func(err error) {
				d := "gia hạn tự động"
				if err != nil {
					d += ": " + firstLineOf(err)
				}
				c.record(context.Background(), nil, "site.ssl_renew", name, d, err == nil)
			})
	}
}

func (c *Core) watchCerts(ctx context.Context) {
	if c.dev {
		return
	}
	// Customers' domains are looked at every hour (a first certificate
	// that failed is retried that often); websites' own every renewEvery.
	t := time.NewTicker(customRetry)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return
	case <-time.After(2 * time.Minute):
	}
	var last time.Time
	for {
		if time.Since(last) >= renewEvery {
			c.renewCerts(ctx)
			last = time.Now()
		}
		c.renewCustomCerts(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// ---- logs and DNS ----

func (c *Core) sitesLogs(ctx context.Context, _ *rpc.Call, req *rpc.SiteLogsReq) (*rpc.ServiceLogsResp, error) {
	r, err := c.loadSite(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	p := nginx.AccessLog(r.s.Name)
	switch {
	case req.Source == "error":
		p = nginx.ErrorLog(r.s.Name)
	case req.Source == "php" && r.s.Kind == nginx.KindPHP:
		p = phprt.ErrorLog(r.s.Name)
	case req.Source == "slow" && r.s.Kind == nginx.KindPHP:
		p = phprt.SlowLog(r.s.Name)
	case req.Source != "" && req.Source != "access":
		return nil, rpc.Invalid("Nguồn nhật ký không hợp lệ")
	}
	if !tail.ValidCursor(req.After) {
		return nil, rpc.Invalid("Con trỏ nhật ký không hợp lệ")
	}
	got, cursor, err := tail.Read(p, logLines(req.Lines), req.After)
	if err != nil {
		return nil, dbFail(err)
	}
	out := &rpc.ServiceLogsResp{Entries: make([]rpc.LogEntry, 0, len(got)), Cursor: cursor}
	for _, l := range got {
		pri := 6
		if req.Source == "php" {
			pri = 4
			if strings.Contains(l, "Fatal error") || strings.Contains(l, "Parse error") {
				pri = 3
			}
		} else if req.Source == "error" {
			pri = 3
			if strings.Contains(l, "[warn]") || strings.Contains(l, "[notice]") {
				pri = 4
			}
		} else if f := strings.Fields(l); len(f) > 8 && len(f[8]) == 3 && f[8][0] >= '4' {
			pri = 4 // 4xx and 5xx responses
		}
		out.Entries = append(out.Entries, rpc.LogEntry{Priority: pri, Message: l})
	}
	return out, nil
}

// checkDomain resolves a name and compares it with this machine.
func checkDomain(ctx context.Context, domain string) rpc.DomainCheck {
	out := rpc.DomainCheck{Domain: domain, Addresses: []string{}, ServerIPs: serverIPs()}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(cctx, "ip", domain)
	if err != nil {
		out.Error = "Tên miền chưa có bản ghi DNS (A/AAAA) hoặc không phân giải được"
		return out
	}
	mine := map[string]bool{}
	for _, s := range out.ServerIPs {
		mine[s] = true
	}
	for _, a := range ips {
		s := a.Unmap().String()
		out.Addresses = append(out.Addresses, s)
		if mine[s] {
			out.PointsHere = true
		}
	}
	return out
}

func (c *Core) sitesCheck(ctx context.Context, _ *rpc.Call, req *rpc.DomainCheckReq) (*rpc.DomainCheck, error) {
	d, err := nginx.NormalizeDomain(req.Domain)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	out := checkDomain(ctx, d)
	return &out, nil
}
