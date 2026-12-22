package core

import (
	"context"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpanel/internal/files"
	"vpanel/internal/health"
	"vpanel/internal/nginx"
	"vpanel/internal/phprt"
	"vpanel/internal/procwatch"
)

// Signs that a PHP website has been taken over: PHP code where only uploads
// belong, other programs or a port in its php-fpm's service, connections to
// mining pools, to mail servers or to very many machines.

const (
	uploadScanEvery = 15 * time.Minute
	// A program of the system has to stay this long to be reported: mail()
	// starts sendmail for a moment, and that is not a break-in.
	strangerFor = 45 * time.Second
)

// ownPHPDirs are folders inside the upload folders where a framework writes
// PHP of its own (Laravel's compiled views and caches).
var ownPHPDirs = []string{"storage/framework"}

type uploadScan struct {
	at    time.Time
	where string // the folders looked at
	res   files.PHPScan
}

// uploadScans holds the last scan of each website, by name.
type uploadScans struct {
	mu sync.Mutex
	m  map[string]uploadScan
}

// due reports whether the website's folders have to be looked at.
func (u *uploadScans) due(site, where string, now time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	s, ok := u.m[site]
	return !ok || s.where != where || now.Sub(s.at) >= uploadScanEvery
}

func (u *uploadScans) set(site string, s uploadScan) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.m == nil {
		u.m = map[string]uploadScan{}
	}
	u.m[site] = s
}

func (u *uploadScans) get(site string) files.PHPScan {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.m[site].res
}

// again has the website looked at at the next turn. What was found stays
// until then.
func (u *uploadScans) again(site string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if s, ok := u.m[site]; ok {
		s.at = time.Time{}
		u.m[site] = s
	}
}

// only forgets the websites that are not in names.
func (u *uploadScans) only(names map[string]bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for k := range u.m {
		if !names[k] {
			delete(u.m, k)
		}
	}
}

// watchUploads looks through the upload folders of the PHP websites, one
// website at a time and apart from the health checks: a folder may hold very
// many files.
func (c *Core) watchUploads(ctx context.Context) {
	if c.dev {
		return
	}
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		c.scanUploads(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (c *Core) scanUploads(ctx context.Context) {
	all, err := c.allSites(ctx)
	if err != nil {
		return
	}
	names := map[string]bool{}
	for _, r := range all {
		if r.s.Kind != nginx.KindPHP {
			continue
		}
		names[r.s.Name] = true
		dirs := slices.Concat(nginx.DefaultNoExecDirs, r.s.NoExecDirs)
		where := r.s.Root + "\n" + strings.Join(dirs, "\n")
		if !c.uploads.due(r.s.Name, where, c.now()) {
			continue
		}
		at := c.now()
		res, err := c.fs.ScanPHP(ctx, r.s.Root, dirs, ownPHPDirs)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			c.log.Warn("upload folders not checked", "site", r.s.Name, "err", err)
		}
		c.uploads.set(r.s.Name, uploadScan{at: at, where: where, res: res})
	}
	c.uploads.only(names)
}

// watchPHP looks at every PHP website once. It runs under mon.runMu.
func (c *Core) watchPHP(ctx context.Context, now time.Time) []health.PHPWatch {
	all, err := c.allSites(ctx)
	if err != nil {
		return nil
	}
	var socks map[uint64]procwatch.Conn
	var out []health.PHPWatch
	alive := map[string]bool{}
	for _, r := range all {
		if r.s.Kind != nginx.KindPHP {
			continue
		}
		if socks == nil {
			socks = procwatch.Sockets()
		}
		alive[r.s.Name] = true
		snap := procwatch.Unit(phprt.UnitName(r.s.Name), socks)
		w := phpConns(snap.Conns)
		w.Site, w.Domain = r.s.Name, r.s.Domains[0]
		w.Strangers, c.mon.phpProcs[r.s.Name] = phpStrangers(snap.Procs, c.mon.phpProcs[r.s.Name], r.s.PHPAllowExec, now)
		found := c.uploads.get(r.s.Name)
		// Files deleted since the scan are not reported any more.
		w.Uploads = c.fs.StillThere(found.Files)
		if len(w.Uploads) > 0 {
			w.UploadsAll = found.Total - (len(found.Files) - len(w.Uploads))
		}
		w.Partial = found.Partial
		out = append(out, w)
	}
	for k := range c.mon.phpProcs {
		if !alive[k] {
			delete(c.mon.phpProcs, k)
		}
	}
	return out
}

// phpStrangers names the programs in a website's service that are not
// php-fpm. One that is not part of the system (put there by the website) is
// reported at once; one of the system when it stays, and not at all when the
// website may run commands. seen is when each process was first met; the
// second result replaces it.
func phpStrangers(procs []procwatch.Proc, seen map[int]time.Time, allowExec bool, now time.Time) ([]string, map[int]time.Time) {
	next := map[int]time.Time{}
	names := map[string]bool{}
	for _, p := range procs {
		exe := strings.TrimSuffix(p.Exe, " (deleted)")
		if exe == "" || strings.HasPrefix(exe, "/usr/sbin/php-fpm") || strings.HasPrefix(exe, "/usr/bin/php-fpm") {
			continue
		}
		first, ok := seen[p.PID]
		if !ok {
			first = now
		}
		next[p.PID] = first
		system := false
		for _, d := range []string{"/usr/", "/bin/", "/sbin/", "/opt/"} {
			system = system || strings.HasPrefix(exe, d)
		}
		if system && (allowExec || now.Sub(first) < strangerFor) {
			continue
		}
		name := p.Comm
		if name == "" {
			name = exe
		}
		names[name] = true
	}
	return sortedKeys(names), next
}

// phpConns sums up a website's sockets.
func phpConns(conns []procwatch.Conn) health.PHPWatch {
	var w health.PHPWatch
	ports, mining := map[string]bool{}, map[string]bool{}
	remotes, mail := map[netip.Addr]bool{}, map[netip.Addr]bool{}
	for _, cn := range conns {
		if cn.Listen {
			ports[strconv.Itoa(int(cn.Local.Port()))] = true
			continue
		}
		to := cn.Remote.Addr()
		if to.IsLoopback() {
			continue
		}
		w.Outbound++
		remotes[to] = true
		if cn.Remote.Port() == 25 {
			mail[to] = true
		}
		if procwatch.MiningPorts[cn.Remote.Port()] {
			mining[cn.Remote.String()] = true
		}
	}
	w.Ports, w.Mining = sortedKeys(ports), sortedKeys(mining)
	w.OutboundIPs, w.MailIPs = len(remotes), len(mail)
	return w
}

func sortedKeys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
