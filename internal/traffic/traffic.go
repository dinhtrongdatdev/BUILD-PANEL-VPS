// Package traffic reads the websites' nginx access logs and keeps, for each
// website, what reached it over the last hour minute by minute: requests,
// response codes, bytes, response time, and the addresses, paths and
// browsers that sent the most. Nothing is written to disk: a restart of the
// panel reads the end of each log again.
package traffic

import (
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Window is how many minutes are kept.
const Window = 60

// How many distinct values a minute keeps while it is being filled, and
// once it is over. The rest is only counted: under a flood from very many
// addresses the lists stay small and the totals stay right.
const (
	liveIPs, liveCounted = 2000, 500
	liveUAs              = 200
	keptIPs, keptPaths   = 100, 50
	keptUAs              = 20
	maxPathLen, maxUALen = 200, 200
)

// Entry is one request from the log.
type Entry struct {
	Time    time.Time
	IP      string
	Method  string
	Path    string // without the query string
	Status  int
	Bytes   int64
	UA      string
	Dur     float64 // seconds; -1 = not in the log
	Proxied bool    // the address came from a proxy's header (Cloudflare)
	Blocked bool    // refused because the address is banned
}

// Parse reads one line of nginx's combined format, optionally followed by
// $request_time and $realip_remote_addr (the panel's "vpanel" format).
func Parse(line string) (Entry, bool) {
	var e Entry
	e.Dur = -1
	sp := strings.IndexByte(line, ' ')
	if sp <= 0 {
		return e, false
	}
	e.IP = line[:sp]
	lb, rb := strings.IndexByte(line, '['), strings.IndexByte(line, ']')
	if lb < 0 || rb < lb {
		return e, false
	}
	t, err := time.Parse("02/Jan/2006:15:04:05 -0700", line[lb+1:rb])
	if err != nil {
		return e, false
	}
	e.Time = t
	rest := line[rb+1:]
	req, rest, ok := quoted(rest)
	if !ok {
		return e, false
	}
	if f := strings.Fields(req); len(f) >= 2 {
		e.Method, e.Path = clip(f[0], 16), f[1]
		if i := strings.IndexByte(e.Path, '?'); i >= 0 {
			e.Path = e.Path[:i]
		}
		e.Path = clip(e.Path, maxPathLen)
	}
	f := strings.Fields(rest)
	if len(f) < 2 {
		return e, false
	}
	if e.Status, err = strconv.Atoi(f[0]); err != nil || e.Status < 100 || e.Status > 999 {
		return e, false
	}
	e.Bytes, _ = strconv.ParseInt(f[1], 10, 64)
	// Referrer, then the browser.
	if _, rest, ok = quoted(rest); !ok {
		return e, true
	}
	ua, rest, ok := quoted(rest)
	if !ok {
		return e, true
	}
	e.UA = clip(ua, maxUALen)
	f = strings.Fields(rest)
	if len(f) >= 1 {
		if d, err := strconv.ParseFloat(f[0], 64); err == nil && d >= 0 {
			e.Dur = d
		}
	}
	if len(f) >= 2 && f[1] != "-" && f[1] != e.IP {
		e.Proxied = true
	}
	return e, true
}

// quoted returns the first "..." in s (nginx escapes quotes inside as \x22)
// and what follows it.
func quoted(s string) (string, string, bool) {
	a := strings.IndexByte(s, '"')
	if a < 0 {
		return "", s, false
	}
	b := strings.IndexByte(s[a+1:], '"')
	if b < 0 {
		return "", s, false
	}
	return s[a+1 : a+1+b], s[a+2+b:], true
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// ---- counting ----

type ipCount struct {
	n       int
	proxied bool
	blocked int  // of n, refused because the address is banned
	n4      int  // of n, answered 4xx
	bot     bool // says it is a search engine's
	// path is the one asked for more than half of the time, if there is one:
	// each request for it adds a vote, each other takes one (Boyer and
	// Moore), so a flood from many addresses needs no list per address.
	path  string
	votes int
}

func (c *ipCount) add(e Entry) {
	c.n++
	c.proxied = c.proxied || e.Proxied
	if e.Blocked {
		c.blocked++
		return
	}
	if e.Status/100 == 4 {
		c.n4++
	}
	c.bot = c.bot || claimsBot(e.UA)
	switch {
	case c.votes == 0:
		c.path, c.votes = strings.Clone(e.Path), 1
	case c.path == e.Path:
		c.votes++
	default:
		c.votes--
	}
}

// minute is what a website received in one minute.
type minute struct {
	at                  int64 // Unix minute
	req, s2, s3, s4, s5 int
	s429, blocked       int
	bytes               int64
	dur                 float64
	durN                int
	ips                 map[string]*ipCount
	paths, uas          map[string]int
	ipsOver, pathsOver  int // requests from values not kept
	uasOver             int
	distinctOver        int // distinct addresses not kept (at least)
	compacted           bool
	apis                map[string]*apiCount
	apisOver            int
	apiDur              float64 // of all APIs, the ones not kept too
}

func newMinute(at int64) *minute {
	return &minute{at: at, ips: map[string]*ipCount{}, paths: map[string]int{}, uas: map[string]int{},
		apis: map[string]*apiCount{}}
}

func (m *minute) add(e Entry) {
	m.req++
	if e.Blocked {
		m.blocked++
	}
	switch e.Status / 100 {
	case 2:
		m.s2++
	case 3:
		m.s3++
	case 4:
		m.s4++
	case 5:
		m.s5++
	}
	if e.Status == 429 {
		m.s429++
	}
	m.bytes += max(e.Bytes, 0)
	if e.Dur >= 0 {
		m.dur += e.Dur
		m.durN++
	}
	if c, ok := m.ips[e.IP]; ok {
		c.add(e)
	} else if len(m.ips) < liveIPs {
		c := &ipCount{}
		c.add(e)
		m.ips[e.IP] = c
	} else {
		// Not kept: counted, but not as a distinct address (it may
		// repeat), so the number of addresses is a lower bound.
		m.ipsOver++
	}
	if e.Path != "" {
		if _, ok := m.paths[e.Path]; ok || len(m.paths) < liveCounted {
			m.paths[e.Path]++
		} else {
			m.pathsOver++
		}
	}
	m.addAPI(e)
	if e.UA != "" {
		if _, ok := m.uas[e.UA]; ok || len(m.uas) < liveUAs {
			m.uas[e.UA]++
		} else {
			m.uasOver++
		}
	}
}

// compact keeps only the values that sent the most, once the minute is over.
func (m *minute) compact() {
	if m.compacted {
		return
	}
	m.compacted = true
	if len(m.ips) > keptIPs {
		type kv struct {
			k string
			v *ipCount
		}
		all := make([]kv, 0, len(m.ips))
		for k, v := range m.ips {
			all = append(all, kv{k, v})
		}
		sort.Slice(all, func(i, j int) bool { return all[i].v.n > all[j].v.n })
		keep := make(map[string]*ipCount, keptIPs)
		for i, x := range all {
			if i < keptIPs {
				keep[x.k] = x.v
			} else {
				m.ipsOver += x.v.n
				m.distinctOver++
			}
		}
		m.ips = keep
	}
	m.pathsOver += trim(m.paths, keptPaths)
	m.uasOver += trim(m.uas, keptUAs)
	m.compactAPIs()
}

// trim keeps the n largest counts of a map and returns the sum of the rest.
func trim(m map[string]int, n int) int {
	if len(m) <= n {
		return 0
	}
	vals := make([]int, 0, len(m))
	for _, v := range m {
		vals = append(vals, v)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(vals)))
	cut, over := vals[n-1], 0
	kept := 0
	for k, v := range m {
		if v > cut || (v == cut && kept < n) {
			kept++
			continue
		}
		over += v
		delete(m, k)
	}
	return over
}

type site struct {
	mins []*minute // oldest first, at most Window
}

// Tracker holds every website's last hour.
type Tracker struct {
	mu    sync.Mutex
	sites map[string]*site
	now   func() time.Time
	since time.Time
}

func NewTracker() *Tracker {
	return &Tracker{sites: map[string]*site{}, now: time.Now, since: time.Now()}
}

// SetClock replaces the clock (tests).
func (t *Tracker) SetClock(now func() time.Time) { t.now, t.since = now, now() }

// Since is when counting started.
func (t *Tracker) Since() time.Time { return t.since }

// Add counts a request. One older than the window is ignored.
func (t *Tracker) Add(name string, e Entry) {
	at := e.Time.Unix() / 60
	t.mu.Lock()
	defer t.mu.Unlock()
	cur := t.now().Unix() / 60
	if at <= cur-Window || at > cur+1 {
		return
	}
	s := t.sites[name]
	if s == nil {
		s = &site{}
		t.sites[name] = s
	}
	// Lines arrive in order, nearly always for the newest minute.
	for i := len(s.mins) - 1; i >= 0; i-- {
		if s.mins[i].at == at {
			s.mins[i].add(e)
			return
		}
		if s.mins[i].at < at {
			m := newMinute(at)
			m.add(e)
			s.mins = append(s.mins[:i+1], append([]*minute{m}, s.mins[i+1:]...)...)
			return
		}
	}
	m := newMinute(at)
	m.add(e)
	s.mins = append([]*minute{m}, s.mins...)
}

// Tidy drops what fell out of the window, compacts finished minutes and
// forgets websites that are gone (keep says which exist).
func (t *Tracker) Tidy(keep func(string) bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	cur := t.now().Unix() / 60
	for name, s := range t.sites {
		if keep != nil && !keep(name) {
			delete(t.sites, name)
			continue
		}
		i := 0
		for i < len(s.mins) && s.mins[i].at <= cur-Window {
			i++
		}
		s.mins = s.mins[i:]
		for _, m := range s.mins {
			if m.at < cur {
				m.compact()
			}
		}
		if len(s.mins) == 0 {
			delete(t.sites, name)
		}
	}
}

// Stats sums a website's last minutes.
type Stats struct {
	Req, S2, S3, S4, S5 int
	S429, Blocked       int
	Bytes               int64
	AvgDur              float64 // seconds; -1 = unknown
	IPs                 int     // distinct addresses (at least)
	TopIP               string
	TopIPReq            int
	TopProxied          bool
	Proxied             int // requests whose address came through a proxy
	// Series: requests per minute, oldest first, the last one the current
	// (unfinished) minute; Err5 the same for 5xx answers.
	Series, Err5 []int
}

// Count is a value and how many requests it sent.
type Count struct {
	Value   string
	N       int
	Proxied bool
}

// Detail is a website's lists over a window.
type Detail struct {
	Stats
	IPList, Paths, UAs   []Count
	IPsOther, PathsOther int // requests from values not listed
	UAsOther             int
}

func (t *Tracker) collect(name string, window int, d *Detail, lists bool) {
	window = max(1, min(window, Window))
	cur := t.now().Unix() / 60
	from := cur - int64(window) + 1
	d.Series, d.Err5 = make([]int, window), make([]int, window)
	d.AvgDur = -1
	s := t.sites[name]
	if s == nil {
		return
	}
	ips := map[string]*ipCount{}
	paths, uas := map[string]int{}, map[string]int{}
	var dur float64
	var durN, over int
	for _, m := range s.mins {
		if m.at < from || m.at > cur {
			continue
		}
		d.Req += m.req
		d.S2, d.S3, d.S4, d.S5 = d.S2+m.s2, d.S3+m.s3, d.S4+m.s4, d.S5+m.s5
		d.S429 += m.s429
		d.Blocked += m.blocked
		d.Bytes += m.bytes
		dur, durN = dur+m.dur, durN+m.durN
		d.Series[m.at-from] += m.req
		d.Err5[m.at-from] += m.s5
		over += m.distinctOver
		d.IPsOther += m.ipsOver
		for k, v := range m.ips {
			c := ips[k]
			if c == nil {
				c = &ipCount{}
				ips[k] = c
			}
			c.n += v.n
			c.proxied = c.proxied || v.proxied
			if v.proxied {
				d.Proxied += v.n
			}
		}
		if lists {
			d.PathsOther += m.pathsOver
			d.UAsOther += m.uasOver
			for k, v := range m.paths {
				paths[k] += v
			}
			for k, v := range m.uas {
				uas[k] += v
			}
		}
	}
	if durN > 0 {
		d.AvgDur = dur / float64(durN)
	}
	d.IPs = len(ips) + over
	for k, v := range ips {
		if v.n > d.TopIPReq || (v.n == d.TopIPReq && k < d.TopIP) {
			d.TopIP, d.TopIPReq, d.TopProxied = k, v.n, v.proxied
		}
	}
	if !lists {
		return
	}
	d.IPList = make([]Count, 0, len(ips))
	for k, v := range ips {
		d.IPList = append(d.IPList, Count{k, v.n, v.proxied})
	}
	d.Paths, d.UAs = top(paths), top(uas)
	sortCounts(d.IPList)
	if len(d.IPList) > 50 {
		for _, c := range d.IPList[50:] {
			d.IPsOther += c.N
		}
		d.IPList = d.IPList[:50]
	}
	d.Paths, d.PathsOther = cut(d.Paths, 30, d.PathsOther)
	d.UAs, d.UAsOther = cut(d.UAs, 20, d.UAsOther)
}

func top(m map[string]int) []Count {
	out := make([]Count, 0, len(m))
	for k, v := range m {
		out = append(out, Count{Value: k, N: v})
	}
	sortCounts(out)
	return out
}

func sortCounts(c []Count) {
	sort.Slice(c, func(i, j int) bool {
		if c[i].N != c[j].N {
			return c[i].N > c[j].N
		}
		return c[i].Value < c[j].Value
	})
}

func cut(c []Count, n, other int) ([]Count, int) {
	if len(c) <= n {
		return c, other
	}
	for _, x := range c[n:] {
		other += x.N
	}
	return c[:n], other
}

// Summary is every website's totals over the last window minutes.
func (t *Tracker) Summary(window int) map[string]Stats {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[string]Stats, len(t.sites))
	for name := range t.sites {
		var d Detail
		t.collect(name, window, &d, false)
		out[name] = d.Stats
	}
	return out
}

// Detail is one website's totals and lists over the last window minutes.
func (t *Tracker) Detail(name string, window int) Detail {
	t.mu.Lock()
	defer t.mu.Unlock()
	var d Detail
	t.collect(name, window, &d, true)
	return d
}

// Proxied reports whether an address reached a website through Cloudflare
// in the last few minutes.
func (t *Tracker) Proxied(name, ip string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.sites[name]
	if s == nil {
		return false
	}
	cur := t.now().Unix() / 60
	for _, m := range s.mins {
		if c, ok := m.ips[ip]; ok && m.at >= cur-5 && c.proxied {
			return true
		}
	}
	return false
}

// MinuteStat is what a website received in one minute. Dur is the sum of the
// response times, in seconds, of the Timed requests.
type MinuteStat struct {
	At                 int64 // Unix minute
	Req, S4, S5, Timed int
	Bytes              int64
	Dur                float64
}

// Minutes lists a website's minutes after `after`, up to and including `to`
// (Unix minutes), oldest first. One without requests is left out.
func (t *Tracker) Minutes(name string, after, to int64) []MinuteStat {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.sites[name]
	if s == nil {
		return nil
	}
	var out []MinuteStat
	for _, m := range s.mins {
		if m.at > after && m.at <= to {
			out = append(out, MinuteStat{At: m.at, Req: m.req, S4: m.s4, S5: m.s5, Timed: m.durN, Bytes: m.bytes, Dur: m.dur})
		}
	}
	return out
}

// Baseline is a website's average requests per minute over the minutes of
// the window before the last `recent`, counting only minutes since
// counting started; ok is false while fewer than `need` such minutes exist.
func (t *Tracker) Baseline(name string, recent, need int) (float64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	cur := t.now().Unix() / 60
	start := max(cur-Window+1, t.since.Unix()/60+1) // the first whole minute
	end := cur - int64(recent)                      // last minute counted
	n := end - start + 1
	if n < int64(need) {
		return 0, false
	}
	total := 0
	if s := t.sites[name]; s != nil {
		for _, m := range s.mins {
			if m.at >= start && m.at <= end {
				total += m.req
			}
		}
	}
	return float64(total) / float64(n), true
}
