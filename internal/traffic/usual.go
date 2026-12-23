package traffic

import (
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

// What a website usually receives, learned hour by hour over two weeks, and
// the addresses that send far more than its visitors do. Medians, not means:
// an attack that lasts a day does not move what is usual.

const (
	LearnDays    = 14
	LearnedHours = 24     // before that the thresholds are provisional
	SureHours    = 7 * 24 // every hour of the day seen several times
	minHourMins  = 20     // an hour watched for less is not kept

	factor      = 3   // times what is usual at the busy moments
	minSiteRate = 300 // requests per minute no website is said to be flooded under
	minIPRate   = 300 // and one address: a page brings dozens of files
	// While learning: against the last hour, and for one address.
	startFactor = 5
	startIPRate = 600
)

// HourStat is one hour of a website, in requests per minute: the middle
// minute, one of its busiest (95th percentile), and in that same sense what
// the busiest address sent. Requests of banned addresses are left out.
type HourStat struct {
	Minutes, ReqMed, ReqP95, IPP95 int
}

// percentile of sorted values; 0 for none.
func percentile(v []int, p float64) int {
	if len(v) == 0 {
		return 0
	}
	return v[min(len(v)-1, max(0, int(math.Ceil(p*float64(len(v))))-1))]
}

// Hour sums up one hour (Unix time / 3600) of a website; ok is false while
// too little of it was watched. Addresses that skip reports are not counted
// as visitors.
func (t *Tracker) Hour(name string, hour int64, skip func(ip string) bool) (h HourStat, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	cur := t.now().Unix() / 60
	from := max(hour*60, cur-Window+1, t.since.Unix()/60+1)
	to := min(hour*60+59, cur-1)
	n := to - from + 1
	if n < minHourMins {
		return h, false
	}
	req, top := make([]int, n), make([]int, n) // a minute without requests is one of 0
	if s := t.sites[name]; s != nil {
		for _, m := range s.mins {
			if m.at < from || m.at > to {
				continue
			}
			req[m.at-from] = m.req - m.blocked
			for ip, c := range m.ips {
				if x := c.n - c.blocked; x > top[m.at-from] && (skip == nil || !skip(ip)) {
					top[m.at-from] = x
				}
			}
		}
	}
	slices.Sort(req)
	slices.Sort(top)
	return HourStat{int(n), percentile(req, 0.5), percentile(req, 0.95), percentile(top, 0.95)}, true
}

// HourRow is an hour as stored.
type HourRow struct {
	Hour int64
	HourStat
	Attack bool
}

// Usual is what a website usually receives at one hour of the day, in
// requests per minute: Req in an ordinary minute, High in a busy one, IP
// from its busiest visitor. Hours: how many hours were learned from.
type Usual struct {
	Hours         int
	Req, High, IP int
}

// Learn reads the last days' rows for the hour of the day that hour is.
func Learn(rows []HourRow, hour int64) Usual {
	// Hours of an attack are left out while enough others are left, so that
	// a website under attack every day still learns.
	calm := slices.DeleteFunc(slices.Clone(rows), func(r HourRow) bool { return r.Attack })
	if len(calm)*2 >= len(rows) {
		rows = calm
	}
	u := Usual{Hours: len(rows)}
	near := slices.DeleteFunc(slices.Clone(rows), func(r HourRow) bool {
		d := (r.Hour - hour) % 24
		return d != 0 && d != 1 && d != -1 && d != 23 && d != -23
	})
	if len(near) < 3 {
		near = rows
	}
	pick := func(rows []HourRow, p float64, f func(HourRow) int) int {
		v := make([]int, len(rows))
		for i, r := range rows {
			v[i] = f(r)
		}
		slices.Sort(v)
		return percentile(v, p)
	}
	u.Req = pick(near, 0.5, func(r HourRow) int { return r.ReqMed })
	u.High = pick(near, 0.5, func(r HourRow) int { return r.ReqP95 })
	// An office or a partner's system that comes at any hour is a visitor
	// like the others, so not only this hour counts.
	u.IP = pick(rows, 0.9, func(r HourRow) int { return r.IPP95 })
	return u
}

// Limits are the requests per minute above which the website (0 = not known
// yet) and one address are out of the ordinary. recent: the average of the
// last hour, -1 = not known.
func (u Usual) Limits(recent float64) (site, ip int) {
	if u.Hours >= LearnedHours {
		return max(minSiteRate, factor*max(u.High, u.Req)), max(minIPRate, factor*u.IP)
	}
	if recent >= 0 {
		site = max(minSiteRate, int(startFactor*recent))
	}
	return site, startIPRate
}

// Rate is what the website receives now, in requests per minute: the last
// whole minute, or the current one if that is more already. Requests of
// banned addresses are left out.
func (t *Tracker) Rate(name string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := 0
	if s := t.sites[name]; s != nil {
		cur := t.now().Unix() / 60
		for _, m := range s.mins {
			if m.at == cur || m.at == cur-1 {
				n = max(n, m.req-m.blocked)
			}
		}
	}
	return n
}

// Heavy is an address that sends a lot: N requests in one minute, 4xx of
// them answered with an error (Err4, 0–1), Focus (0–1, at least) of them for
// Path. Bot: it says it is a search engine's.
type Heavy struct {
	IP      string
	N       int
	Proxied bool
	Path    string
	Focus   float64
	Err4    float64
	Bot     bool
}

// Heavy lists the addresses that sent limit requests or more within the last
// whole minute or the current one, the most first. key gives addresses that
// are one visitor the same name (an IPv6 network).
func (t *Tracker) Heavy(name string, limit int, key func(ip string) string) []Heavy {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.sites[name]
	if s == nil {
		return nil
	}
	best := map[string]Heavy{}
	cur := t.now().Unix() / 60
	for _, m := range s.mins {
		if m.at != cur && m.at != cur-1 || m.req-m.blocked < limit {
			continue
		}
		type group struct {
			n, n4, most  int
			top          *ipCount
			ip           string
			proxied, bot bool
		}
		by := map[string]*group{}
		for ip, c := range m.ips {
			n := c.n - c.blocked
			if n <= 0 {
				continue
			}
			k := key(ip)
			g := by[k]
			if g == nil {
				g = &group{}
				by[k] = g
			}
			g.n, g.n4 = g.n+n, g.n4+c.n4
			g.proxied, g.bot = g.proxied || c.proxied, g.bot || c.bot
			if n > g.most || n == g.most && ip < g.ip {
				g.most, g.top, g.ip = n, c, ip
			}
		}
		for k, g := range by {
			if g.n < limit || g.n <= best[k].N {
				continue
			}
			h := Heavy{IP: g.ip, N: g.n, Proxied: g.proxied, Path: g.top.path, Err4: float64(g.n4) / float64(g.n), Bot: g.bot}
			// v votes left of n requests: the path had (n+v)/2 or more.
			h.Focus = float64(g.most+g.top.votes) / 2 / float64(g.most)
			best[k] = h
		}
	}
	out := make([]Heavy, 0, len(best))
	for _, h := range best {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].N > out[j].N || out[i].N == out[j].N && out[i].IP < out[j].IP })
	return out
}

// Seen tells of an address whether it reached any website through Cloudflare
// within the last hour, and whether it said to be a search engine's.
func (t *Tracker) Seen(ip string) (proxied, bot bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, s := range t.sites {
		for _, m := range s.mins {
			if c := m.ips[ip]; c != nil {
				proxied, bot = proxied || c.proxied, bot || c.bot
			}
		}
	}
	return proxied, bot
}

// ProxiedSites are the addresses (named by key) that came through Cloudflare
// within the last minutes, with the websites they came to.
func (t *Tracker) ProxiedSites(within time.Duration, key func(ip string) string) map[string][]string {
	t.mu.Lock()
	defer t.mu.Unlock()
	from := t.now().Add(-within).Unix() / 60
	out := map[string][]string{}
	for name, s := range t.sites {
		for _, m := range s.mins {
			if m.at < from {
				continue
			}
			for ip, c := range m.ips {
				if !c.proxied {
					continue
				}
				k := key(ip)
				if l := out[k]; len(l) == 0 || l[len(l)-1] != name {
					out[k] = append(l, name)
				}
			}
		}
	}
	return out
}

// Bots are the search engines whose crawlers can be told by their name in
// DNS, by what is in their User-Agent.
var Bots = map[string][]string{
	"google":    {".googlebot.com", ".google.com"},
	"bingbot":   {".search.msn.com"},
	"applebot":  {".applebot.apple.com"},
	"yandexbot": {".yandex.com", ".yandex.net", ".yandex.ru"},
}

func claimsBot(ua string) bool {
	if len(ua) < 6 {
		return false
	}
	l := strings.ToLower(ua)
	for k := range Bots {
		if strings.Contains(l, k) {
			return true
		}
	}
	return false
}
