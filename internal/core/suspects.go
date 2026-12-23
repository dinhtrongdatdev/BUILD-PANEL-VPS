package core

import (
	"cmp"
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

// The list of suspected addresses, one row for each address whatever number
// of websites it went to, by page and by filter: an attack may come from
// thousands.

const (
	suspectsPage   = 20
	suspectsRecent = 600 // seconds: it is still coming
	suspectSites   = 5   // named in a row
)

// suspects reads the addresses that fit f, the most urgent first, and counts
// them by state (the state of f aside).
func (c *Core) suspects(ctx context.Context, f rpc.SuspectsFilter) (list []rpc.TrafficSuspect, counts rpc.SuspectCounts, sites []rpc.SuspectSite, err error) {
	q := strings.TrimSpace(f.Query)
	if len(q) > 64 {
		return nil, counts, nil, rpc.Invalid("Từ khóa tìm không hợp lệ")
	}
	switch f.State {
	case "", "now", "open", "banned":
	default:
		return nil, counts, nil, rpc.Invalid("Bộ lọc không hợp lệ")
	}
	switch f.Via {
	case "", "cf", "direct":
	default:
		return nil, counts, nil, rpc.Invalid("Bộ lọc không hợp lệ")
	}
	all, err := c.allSites(ctx)
	if err != nil {
		return nil, counts, nil, err
	}
	domain := map[string]string{}
	for _, r := range all {
		domain[r.s.Name] = r.s.Name
		if len(r.s.Domains) > 0 {
			domain[r.s.Name] = r.s.Domains[0]
		}
	}
	now := c.now().Unix()
	atCF := c.atCloudflare(ctx)
	rows, err := c.db.QueryContext(ctx, `SELECT s.site, s.ipkey, s.ip, s.proxied, s.first, s.last, s.peak, s.ip_limit, s.level, s.reason, COALESCE(b.until, 0)
	   FROM traffic_suspects s LEFT JOIN bans b ON b.ip = s.ipkey AND b.until > ? AND b.soft = 0
	  ORDER BY s.level DESC, s.peak DESC`, now)
	if err != nil {
		return nil, counts, nil, err
	}
	defer rows.Close()
	at, perSite := map[string]int{}, map[string]int{}
	for rows.Next() {
		var s rpc.TrafficSuspect
		var key string
		if err := rows.Scan(&s.Site, &key, &s.IP, &s.Proxied, &s.First, &s.Last, &s.Peak, &s.IPLimit, &s.Level, &s.Reason, &s.Until); err != nil {
			return nil, counts, nil, err
		}
		perSite[s.Site]++
		if f.Site != "" && s.Site != f.Site || f.Via != "" && s.Proxied != (f.Via == "cf") || q != "" && !strings.Contains(s.IP, q) && !strings.Contains(key, q) {
			continue
		}
		d := domain[s.Site]
		if d == "" {
			d = s.Site
		}
		i, ok := at[key]
		if !ok { // the first is the worst: its reason is shown
			s.Domain, s.Banned, s.AtCloudflare, s.Sites = d, s.Until > 0, atCF[key], []string{d}
			at[key] = len(list)
			list = append(list, s)
			continue
		}
		x := &list[i]
		x.First, x.Last, x.Peak = min(x.First, s.First), max(x.Last, s.Last), max(x.Peak, s.Peak)
		x.Proxied = x.Proxied || s.Proxied
		if x.MoreSites++; len(x.Sites) < suspectSites {
			x.Sites = append(x.Sites, d)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, counts, nil, err
	}
	is := func(s rpc.TrafficSuspect, state string) bool {
		switch state {
		case "now":
			return !s.Banned && s.Level == 2 && now-s.Last < suspectsRecent
		case "open":
			return !s.Banned
		case "banned":
			return s.Banned
		}
		return true
	}
	out := []rpc.TrafficSuspect{}
	for _, s := range list {
		counts.All++
		if is(s, "now") {
			counts.Now++
		}
		if s.Banned {
			counts.Banned++
		} else {
			counts.Open++
		}
		if is(s, f.State) {
			out = append(out, s)
		}
	}
	slices.SortStableFunc(out, func(a, b rpc.TrafficSuspect) int {
		an, bn := is(a, "now"), is(b, "now")
		if an != bn {
			if an {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(b.Last/suspectsRecent, a.Last/suspectsRecent), cmp.Compare(b.Level, a.Level),
			cmp.Compare(b.Peak, a.Peak), cmp.Compare(a.IP, b.IP))
	})
	for n, count := range perSite {
		d := domain[n]
		if d == "" {
			d = n
		}
		sites = append(sites, rpc.SuspectSite{Name: n, Domain: d, N: count})
	}
	slices.SortFunc(sites, func(a, b rpc.SuspectSite) int { return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(a.Domain, b.Domain)) })
	return out, counts, sites, nil
}

func (c *Core) trafficSuspects(ctx context.Context, _ *rpc.Call, req *rpc.TrafficSuspectsReq) (*rpc.TrafficSuspectsResp, error) {
	list, counts, sites, err := c.suspects(ctx, req.SuspectsFilter)
	if err != nil {
		return nil, err
	}
	limit := req.Limit
	if limit <= 0 || limit > 200 {
		limit = suspectsPage
	}
	from := min(max(req.Offset, 0), len(list))
	out := &rpc.TrafficSuspectsResp{Items: list[from:min(from+limit, len(list))], Total: len(list), Counts: counts,
		Sites: sites, Never: c.neverList(ctx)}
	if out.Sites == nil {
		out.Sites = []rpc.SuspectSite{}
	}
	out.Blocked, out.BlockError = c.blocks.state()
	return out, nil
}

// trafficBanAll bans every address that fits a filter and is not banned yet.
func (c *Core) trafficBanAll(ctx context.Context, call *rpc.Call, req *rpc.TrafficBanAllReq) (*rpc.TrafficBanAllResp, error) {
	if req.State == "banned" {
		return nil, rpc.Invalid("Các IP này đang bị chặn")
	}
	list, _, _, err := c.suspects(ctx, req.SuspectsFilter)
	if err != nil {
		return nil, err
	}
	var ips []string
	for _, s := range list {
		if !s.Banned && len(ips) < nginx.MaxBlocked {
			ips = append(ips, s.IP)
		}
	}
	if len(ips) == 0 {
		return nil, rpc.Invalid("Không còn IP nào khớp bộ lọc mà chưa bị chặn")
	}
	res, err := c.banAll(ctx, call, ips, req.Hours, req.Reason)
	if err != nil {
		return nil, err
	}
	out := &rpc.TrafficBanAllResp{Done: res.Done, Refused: []rpc.BanResult{}}
	for _, r := range res.Results {
		if !r.OK {
			if out.Failed++; len(out.Refused) < 20 {
				out.Refused = append(out.Refused, r)
			}
		}
	}
	return out, nil
}

// banAll is manualBan for many addresses, given to the firewall together.
func (c *Core) banAll(ctx context.Context, call *rpc.Call, ips []string, hours int, reason string) (*rpc.BanManyResp, error) {
	if hours < 1 || hours > 8760 {
		return nil, rpc.Invalid("Thời gian chặn phải từ 1 đến 8760 giờ")
	}
	out := &rpc.BanManyResp{Results: []rpc.BanResult{}}
	var done []string
	var addrs []netip.Addr
	for _, ip := range ips {
		r := rpc.BanResult{IP: validate.Clip(ip, 64)}
		if addr, err := c.keepBan(ctx, call, ip, hours, reason); err != nil {
			r.Error = errText(err)
		} else {
			r.OK = true
			out.Done++
			done, addrs = append(done, r.IP), append(addrs, addr)
		}
		out.Results = append(out.Results, r)
	}
	if out.Done == 0 {
		return out, nil
	}
	c.blocks.changed()
	if err := c.fw.BanAll(ctx, addrs, time.Duration(hours)*time.Hour); err != nil {
		return nil, dbFail(err)
	}
	c.record(ctx, call, "firewall.ban", fmt.Sprintf("%d địa chỉ", out.Done),
		validate.Clip(fmt.Sprintf("%d giờ: %s; %s", hours, reason, strings.Join(done, ", ")), 500), true)
	return out, nil
}
