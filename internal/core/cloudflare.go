package core

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"vpanel/internal/health"
	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

// Websites that take visitors from Cloudflare only: nginx drops whoever
// connects to the VPS directly, so an attacker who knows its address does
// not get around Cloudflare. Switched on for a website whose domains do not
// go through Cloudflare it would shut out every visitor, so DNS is looked
// at first, and again every few minutes while it is on.

const (
	keyCloudflareRanges = "nginx.cloudflare_ranges"
	cfCheckEvery        = 10 * time.Minute
	cfRangesEvery       = 24 * time.Hour
)

func cloudflareKey(site string) string { return "site.cloudflare." + site }

func (c *Core) siteCloudflare(ctx context.Context, site string) bool {
	var on bool
	_, _ = c.db.SettingJSON(ctx, cloudflareKey(site), &on)
	return on
}

// lookupIP resolves a domain (replaced in tests).
var lookupIP = func(ctx context.Context, domain string) ([]netip.Addr, error) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return net.DefaultResolver.LookupNetIP(cctx, "ip", domain)
}

type cfState int

const (
	cfYes     cfState = iota // every address is Cloudflare's
	cfNo                     // at least one is not
	cfUnknown                // does not resolve (right now)
)

// throughCloudflare tells where a domain leads. A wildcard is asked for with
// a name nobody uses.
func throughCloudflare(ctx context.Context, domain string) (cfState, []string) {
	name := domain
	if rest, ok := strings.CutPrefix(domain, "*."); ok {
		name = "vpanel-check." + rest
	}
	ips, err := lookupIP(ctx, name)
	if err != nil || len(ips) == 0 {
		return cfUnknown, nil
	}
	state, addrs := cfYes, []string{}
	for _, a := range ips {
		if !nginx.IsCloudflare(a) {
			state = cfNo
		}
		addrs = append(addrs, a.Unmap().String())
	}
	return state, addrs
}

// cloudflareProblems lists the website's domains (its customers' too) that
// do not go through Cloudflare. With sure, one that does not resolve is not
// listed.
func (c *Core) cloudflareProblems(ctx context.Context, r siteRow, sure bool) ([]rpc.CloudflareProblem, error) {
	customs, err := c.customNginx(ctx, r.s.Name)
	if err != nil {
		return nil, err
	}
	names := slices.Clone(r.s.Domains)
	for _, cd := range customs {
		names = append(names, cd.Name)
	}
	found := make([]*rpc.CloudflareProblem, len(names))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 16)
	for i, d := range names {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			state, addrs := throughCloudflare(ctx, d)
			if state == cfNo || state == cfUnknown && !sure {
				found[i] = &rpc.CloudflareProblem{Site: r.s.Name, Domain: d, Addresses: addrs}
			}
		})
	}
	wg.Wait()
	out := []rpc.CloudflareProblem{}
	for _, p := range found {
		if p != nil {
			if p.Addresses == nil {
				p.Addresses = []string{}
			}
			out = append(out, *p)
		}
	}
	return out, nil
}

// sitesCloudflare switches several websites to visitors from Cloudflare
// only, or back, in one checked change of nginx. Websites that are not
// ready stay as they are and are reported.
func (c *Core) sitesCloudflare(ctx context.Context, call *rpc.Call, req *rpc.SiteCloudflareReq) (*rpc.SiteCloudflareResp, error) {
	if len(req.Names) == 0 || len(req.Names) > 5000 {
		return nil, rpc.Invalid("Chọn ít nhất một website")
	}
	out := &rpc.SiteCloudflareResp{Problems: []rpc.CloudflareProblem{}}
	names := slices.Clone(req.Names)
	slices.Sort(names)
	names = slices.Compact(names)
	var ready []string
	var ask []siteRow
	for _, n := range names {
		r, err := c.loadSite(ctx, n)
		if err != nil {
			return nil, err
		}
		switch {
		case !req.On:
			ready = append(ready, n)
		case r.ng.Mode == nginx.ModeFull && r.ng.Full != "":
			out.Skipped++ // its own nginx file: the panel does not write it
		default:
			ask = append(ask, r)
		}
	}
	// Several websites at once: a name server that does not answer takes
	// five seconds for each domain.
	bad, errs := make([][]rpc.CloudflareProblem, len(ask)), make([]error, len(ask))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 16)
	for i, r := range ask {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			bad[i], errs[i] = c.cloudflareProblems(ctx, r, false)
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	for i, r := range ask {
		if len(bad[i]) > 0 {
			out.Problems = append(out.Problems, bad[i]...)
		} else {
			ready = append(ready, r.s.Name)
		}
	}
	if len(ready) == 0 {
		return out, nil
	}

	siteMu.Lock()
	defer siteMu.Unlock()
	files := map[string]string{}
	if !nginx.TrafficCurrent() {
		files[nginx.TrafficConf] = nginx.RenderTraffic() // it says who Cloudflare is
	}
	prev := map[string]bool{}
	restore := func() {
		for n, on := range prev {
			_ = c.db.SetSettingJSON(ctx, cloudflareKey(n), on)
		}
	}
	for _, n := range ready {
		r, err := c.loadSite(ctx, n)
		if err != nil {
			restore()
			return nil, err
		}
		prev[n] = c.siteCloudflare(ctx, n)
		if err := c.db.SetSettingJSON(ctx, cloudflareKey(n), req.On); err != nil {
			restore()
			return nil, err
		}
		conf, err := c.renderSite(ctx, r)
		if err != nil {
			restore()
			return nil, rpc.Invalid(err.Error())
		}
		files[nginx.SiteFile(n)] = conf
	}
	what := "tắt"
	if req.On {
		what = "bật"
	}
	list := validate.Clip(strings.Join(ready, ", "), 300)
	if err := c.web.Apply(ctx, files); err != nil {
		restore()
		c.record(ctx, call, "site.cloudflare", list, firstLineOf(err), false)
		return nil, rpc.Invalid(err.Error())
	}
	for _, n := range ready {
		c.cf.set(n, nil)
	}
	c.record(ctx, call, "site.cloudflare", list, what, true)
	out.Done = len(ready)
	return out, nil
}

// cfWatch holds, per website that takes Cloudflare only, the domains that
// were seen not to go through it.
type cfWatch struct {
	mu  sync.Mutex
	bad map[string][]string
}

func (w *cfWatch) set(site string, domains []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(domains) == 0 {
		delete(w.bad, site)
		return
	}
	if w.bad == nil {
		w.bad = map[string][]string{}
	}
	w.bad[site] = domains
}

func (w *cfWatch) get(site string) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.bad[site]
}

// watchCloudflare keeps Cloudflare's ranges up to date and looks whether the
// websites that depend on it still go through it. Nothing is asked of
// anybody while no website does.
func (c *Core) watchCloudflare(ctx context.Context) {
	if c.dev {
		return
	}
	t := time.NewTicker(cfCheckEvery)
	defer t.Stop()
	var ranges time.Time
	for {
		if c.checkCloudflare(ctx) && time.Since(ranges) >= cfRangesEvery {
			if err := c.refreshCloudflareRanges(ctx); err != nil {
				c.log.Warn("Cloudflare's addresses not refreshed", "err", err)
			} else {
				ranges = time.Now()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// checkCloudflare reports whether any website takes Cloudflare only.
func (c *Core) checkCloudflare(ctx context.Context) bool {
	all, err := c.allSites(ctx)
	if err != nil {
		return false
	}
	any := false
	for _, r := range all {
		if !c.siteCloudflare(ctx, r.s.Name) {
			c.cf.set(r.s.Name, nil)
			continue
		}
		any = true
		bad, err := c.cloudflareProblems(ctx, r, true)
		if err != nil {
			continue
		}
		var names []string
		for _, p := range bad {
			names = append(names, p.Domain)
		}
		c.cf.set(r.s.Name, names)
	}
	return any
}

func (c *Core) loadCloudflareRanges(ctx context.Context) {
	var saved []string
	if ok, _ := c.db.SettingJSON(ctx, keyCloudflareRanges, &saved); ok {
		nginx.AddCloudflareRanges(saved)
	}
}

func (c *Core) refreshCloudflareRanges(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, nginx.CloudflareIPsURL, nil)
	if err != nil {
		return err
	}
	resp, err := urlClient(false).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return err
	}
	ranges, err := nginx.ParseCloudflareIPs(b)
	if err != nil {
		return err
	}
	before := nginx.CloudflareRanges()
	nginx.AddCloudflareRanges(ranges)
	if slices.Equal(before, nginx.CloudflareRanges()) {
		return nil
	}
	c.log.Info("Cloudflare uses new addresses")
	if err := c.db.SetSettingJSON(ctx, keyCloudflareRanges, ranges); err != nil {
		return err
	}
	c.ensureTrafficConf(ctx)
	return nil
}

// cloudflareWatch is what the health page says about it.
func (c *Core) cloudflareWatch(sites []siteRow) []health.CloudflareWatch {
	var out []health.CloudflareWatch
	for _, r := range sites {
		if bad := c.cf.get(r.s.Name); len(bad) > 0 {
			out = append(out, health.CloudflareWatch{Site: r.s.Name, Domain: r.s.Domains[0], Direct: bad})
		}
	}
	return out
}
