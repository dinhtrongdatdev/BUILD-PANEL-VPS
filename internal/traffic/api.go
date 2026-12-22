package traffic

import (
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"

	"vpanel/internal/nginx"
)

// An API is a path with the parts that name one record replaced by "*"
// (/api/user/17 and /api/user/42 are /api/user/*), so that its requests are
// counted together. Images, scripts and other files are not APIs.

const (
	liveAPIs = 500
	keptAPIs = 40
)

type apiCount struct {
	n, s4, s5, s429 int
	dur             float64
	durN            int
}

func (a *apiCount) add(b *apiCount) {
	a.n, a.s4, a.s5, a.s429 = a.n+b.n, a.s4+b.s4, a.s5+b.s5, a.s429+b.s429
	a.dur, a.durN = a.dur+b.dur, a.durN+b.durN
}

// API is one API's numbers over a window. S4 leaves out 429, which S429
// counts. Load is its part (0–1) of all the time the website spent
// answering.
type API struct {
	Path         string
	N            int
	S4, S5, S429 int
	AvgDur       float64 // seconds; -1 = unknown
	Load         float64
	AtOnce       float64 // requests being answered at a time, on average
}

var (
	reDigits = regexp.MustCompile(`^[0-9]+(?:\.[a-z]{2,5})?$`)
	reUUID   = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	reHex    = regexp.MustCompile(`(?i)^[0-9a-f]{16,}$`)
)

// isID tells a part of a path that names a record: a number, a UUID, a
// hash, an address or a random token.
func isID(s string) bool {
	if reDigits.MatchString(s) || reUUID.MatchString(s) || strings.Contains(s, "@") {
		return true
	}
	if len(s) < 16 || !strings.ContainsAny(s, "0123456789") {
		return false
	}
	return reHex.MatchString(s) || (strings.ToLower(s) != s && strings.ToUpper(s) != s)
}

// APIPath is the API a requested path belongs to ("" = a file).
func APIPath(p string) string {
	if u, err := url.PathUnescape(p); err == nil {
		p = u // nginx compares the decoded path too
	}
	if !strings.HasPrefix(p, "/") || nginx.IsAsset(p) || strings.HasPrefix(p, "/.well-known/acme-challenge/") {
		return ""
	}
	parts := []string{}
	for _, s := range strings.Split(p, "/") {
		if s == "" {
			continue
		}
		if isID(s) {
			s = "*"
		}
		parts = append(parts, s)
	}
	return "/" + strings.Join(parts, "/")
}

func (m *minute) addAPI(e Entry) {
	p := APIPath(e.Path)
	if p == "" {
		return
	}
	one := apiCount{n: 1}
	switch {
	case e.Status == 429:
		one.s429 = 1
	case e.Status/100 == 4:
		one.s4 = 1
	case e.Status/100 == 5:
		one.s5 = 1
	}
	// A refused request takes no time and a WebSocket lasts for hours:
	// neither says how fast the API is.
	if e.Dur >= 0 && e.Status != 429 && e.Status != 101 {
		one.dur, one.durN = e.Dur, 1
		m.apiDur += e.Dur
	}
	if a := m.apis[p]; a != nil {
		a.add(&one)
	} else if len(m.apis) < liveAPIs {
		m.apis[strings.Clone(p)] = &one // not the whole line of the log
	} else {
		m.apisOver++
	}
}

func (m *minute) compactAPIs() {
	if len(m.apis) <= keptAPIs {
		return
	}
	names := make([]string, 0, len(m.apis))
	for k := range m.apis {
		names = append(names, k)
	}
	// Half by requests, half by time: a slow API that is seldom called may
	// be what weighs on the server.
	keep := map[string]bool{}
	sort.Slice(names, func(i, j int) bool { return m.apis[names[i]].n > m.apis[names[j]].n })
	for _, k := range names[:keptAPIs/2] {
		keep[k] = true
	}
	sort.Slice(names, func(i, j int) bool { return m.apis[names[i]].dur > m.apis[names[j]].dur })
	for _, k := range names {
		if len(keep) == keptAPIs {
			break
		}
		keep[k] = true
	}
	for _, k := range names {
		if !keep[k] {
			m.apisOver += m.apis[k].n
			delete(m.apis, k)
		}
	}
}

// APIs are a website's APIs over the last window minutes, the most called
// first, and how many requests went to ones not kept.
func (t *Tracker) APIs(name string, window int) ([]API, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	window = max(1, min(window, Window))
	cur := t.now().Unix() / 60
	from := cur - int64(window) + 1
	sum := map[string]*apiCount{}
	total, over := 0.0, 0
	if s := t.sites[name]; s != nil {
		for _, m := range s.mins {
			if m.at < from || m.at > cur {
				continue
			}
			total, over = total+m.apiDur, over+m.apisOver
			for k, v := range m.apis {
				if sum[k] == nil {
					sum[k] = &apiCount{}
				}
				sum[k].add(v)
			}
		}
	}
	out := make([]API, 0, len(sum))
	for k, v := range sum {
		a := API{Path: k, N: v.n, S4: v.s4, S5: v.s5, S429: v.s429, AvgDur: -1, AtOnce: v.dur / float64(window*60)}
		if v.durN > 0 {
			a.AvgDur = v.dur / float64(v.durN)
		}
		if total > 0 {
			a.Load = v.dur / total
		}
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b API) int {
		if a.N != b.N {
			return b.N - a.N
		}
		return strings.Compare(a.Path, b.Path)
	})
	return out, over
}
