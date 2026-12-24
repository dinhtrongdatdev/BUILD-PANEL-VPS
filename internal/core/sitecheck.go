package core

import (
	"context"
	"crypto/tls"
	"errors"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpanel/internal/health"
	"vpanel/internal/nginx"
	"vpanel/internal/version"
)

// Every website is opened now and then through this machine's nginx, the way
// a visitor would. That tells that nginx, the certificate's website and what
// is behind it answer; not that the domain leads here from the Internet.

const (
	siteCheckEvery = 5 * time.Minute
	siteCheckAgain = time.Minute // after a failure
	siteCheckFails = 2           // failures in a row before it is reported
	siteCheckAt    = 6           // websites opened at the same time
	siteCheckUA    = "VPanel-Check/"
)

type siteState struct {
	at    time.Time
	fails int
	what  string // the last failure
}

// siteChecks holds how each website answered last, by name.
type siteChecks struct {
	mu sync.Mutex
	m  map[string]siteState
	// off: nginx is not running, so no website is there to be opened
	off bool
}

func (s *siteChecks) due(site string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.m[site]
	wait := siteCheckEvery
	if st.fails > 0 {
		wait = siteCheckAgain
	}
	return !ok || now.Sub(st.at) >= wait
}

func (s *siteChecks) set(site, failure string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]siteState{}
	}
	st := s.m[site]
	st.at, st.what = now, failure
	if failure == "" {
		st.fails = 0
	} else {
		st.fails++
	}
	s.m[site] = st
}

// only forgets the websites that are not in names.
func (s *siteChecks) only(names map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.m {
		if !names[k] {
			delete(s.m, k)
		}
	}
}

func (s *siteChecks) setOff(off bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.off = off
}

// up tells whether a website answers; known is false for one that is not
// opened (paused, or only a wildcard name) or was not yet.
func (s *siteChecks) up(site string) (up, known bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.m[site]
	if s.off {
		return false, true
	}
	return st.fails < siteCheckFails, ok
}

// siteAddr is where a website is opened; replaced in tests.
var siteAddr = func(https bool) string {
	if https {
		return "127.0.0.1:443"
	}
	return "127.0.0.1:80"
}

// openSite opens a website's first page; "" = it answers. An answer below
// 500 (a redirect, a login, even a 404) is an answer. The query, new each
// time, keeps the page cache out of it: nginx goes on giving out a stored
// first page while PHP is dead.
func openSite(ctx context.Context, domain string, https bool) string {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, siteURL(domain, https)+"/?vpanel-check="+strconv.FormatUint(rand.Uint64(), 36), nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", siteCheckUA+version.Version)
	resp, err := siteClient(domain, https).Do(req)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "không trả lời sau 15 giây"
	case err != nil:
		return "nginx không trả lời cho website này"
	}
	resp.Body.Close()
	if resp.StatusCode >= 500 {
		return "lỗi " + strconv.Itoa(resp.StatusCode)
	}
	return ""
}

func siteURL(domain string, https bool) string {
	if https {
		return "https://" + domain
	}
	return "http://" + domain
}

// siteClient opens a website through this machine's nginx, wherever its
// domain leads. Redirects are not followed.
func siteClient(domain string, https bool) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", siteAddr(https))
			},
			// The certificate has a check of its own.
			TLSClientConfig: &tls.Config{ServerName: domain, InsecureSkipVerify: true},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (c *Core) watchSites(ctx context.Context) {
	if c.dev {
		return
	}
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		c.checkSites(ctx)
	}
}

func (c *Core) checkSites(ctx context.Context) {
	all, err := c.allSites(ctx)
	if err != nil {
		return
	}
	if !c.dev {
		state, _ := c.unitInfo(ctx, nginx.Unit)
		c.sites.setOff(state != "active")
		if state != "active" {
			c.sites.only(nil) // one check for nginx, not one for every website
			return
		}
	}
	names := map[string]bool{}
	slots := make(chan struct{}, siteCheckAt)
	var wg sync.WaitGroup
	for _, r := range all {
		domain := ""
		for _, d := range r.s.Domains {
			if !strings.HasPrefix(d, "*.") {
				domain = d
				break
			}
		}
		if domain == "" || c.sitePaused(ctx, r.s.Name) > 0 {
			continue
		}
		name, own := r.s.Name, r.ng.Mode == nginx.ModeFull && r.ng.Full != ""
		https := r.cert.Mode != ""
		names[name] = true
		if !c.sites.due(name, c.now()) {
			continue
		}
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			what := openSite(ctx, domain, https)
			if own && !strings.HasPrefix(what, "lỗi ") {
				what = "" // a file of the administrator's may listen elsewhere
			}
			if ctx.Err() == nil {
				c.sites.set(name, what, c.now())
			}
		}()
	}
	wg.Wait()
	c.sites.only(names)
}

// sitesDown are the websites that fail; checked is how many were opened.
func (c *Core) sitesDown(ctx context.Context, sites []siteRow) (down []health.SiteDown, checked int) {
	c.sites.mu.Lock()
	defer c.sites.mu.Unlock()
	for _, r := range sites {
		st, ok := c.sites.m[r.s.Name]
		if !ok {
			continue
		}
		checked++
		if st.fails >= siteCheckFails && c.sitePaused(ctx, r.s.Name) == 0 {
			down = append(down, health.SiteDown{Site: r.s.Name, Domain: r.s.Domains[0], What: st.what, Project: r.s.Project, PHP: r.s.Kind == nginx.KindPHP})
		}
	}
	return down, checked
}
