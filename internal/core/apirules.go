package core

import (
	"context"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"slices"
	"strings"
	"time"

	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
	"vpanel/internal/traffic"
	"vpanel/internal/validate"
	"vpanel/internal/version"
)

// The level of each API of a website: "first" (room is kept for it),
// "limit" or none. Kept apart from the website's settings, like its rate
// limit.

const (
	apiFirst = "first"
	apiLimit = "limit"
	apisKept = 60
)

func apiKey(site string) string { return "site.api." + site }

// apiRules is what is stored for a website.
type apiRules struct {
	Rules  []nginx.APIRule `json:"rules"`
	Others int             `json:"others"`
}

func (c *Core) siteAPIs(ctx context.Context, site string) apiRules {
	var r apiRules
	_, _ = c.db.SettingJSON(ctx, apiKey(site), &r)
	return r
}

// defaultOthers is how many requests at once the rest of a website may
// have when one of its APIs comes first: for PHP all its processes but a
// fifth. How many another application takes is not known.
func (c *Core) defaultOthers(ctx context.Context, r siteRow) int {
	if r.s.Kind == nginx.KindPHP {
		n := c.sitePHP(ctx, r.s).MaxChildren
		return max(1, n-max(1, n/5))
	}
	return 200
}

func (c *Core) sitesAPIRule(ctx context.Context, call *rpc.Call, req *rpc.SiteAPIReq) (*rpc.SiteAPIResp, error) {
	path, err := nginx.NormalizeAPIPath(req.Path)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	rule, what := nginx.APIRule{Path: path}, "bình thường"
	switch req.Level {
	case "":
	case apiFirst:
		if req.Others < 1 || req.Others > nginx.MaxAPIConns {
			return nil, rpc.Invalid(fmt.Sprintf("Số request cùng lúc của phần còn lại phải từ 1 đến %d", nginx.MaxAPIConns))
		}
		rule.First, what = true, fmt.Sprintf("ưu tiên, phần còn lại tối đa %d request cùng lúc", req.Others)
	case apiLimit:
		if req.PerMin < 0 || req.PerMin > nginx.MaxAPIPerMin || req.Conns < 0 || req.Conns > nginx.MaxAPIConns {
			return nil, rpc.Invalid("Giới hạn không hợp lệ")
		}
		if req.PerMin == 0 && req.Conns == 0 {
			return nil, rpc.Invalid("Đặt ít nhất một giới hạn")
		}
		rule.PerMin, rule.Conns = req.PerMin, req.Conns
		what = fmt.Sprintf("giới hạn %d request/phút mỗi IP, %d request cùng lúc (0 = không giới hạn)", req.PerMin, req.Conns)
	default:
		return nil, rpc.Invalid("Mức của API không hợp lệ")
	}

	if req.CacheSec < 0 || req.CacheSec > nginx.MaxCacheSec {
		return nil, rpc.Invalid(fmt.Sprintf("Thời gian đệm phải từ 1 đến %d giây", nginx.MaxCacheSec))
	}
	if rule.CacheSec = req.CacheSec; rule.CacheSec > 0 {
		what += fmt.Sprintf(", đệm kết quả %d giây", rule.CacheSec)
	}

	r, err := c.setAPIRule(ctx, call, req, rule, what)
	if err != nil || rule.CacheSec == 0 || c.dev {
		return &rpc.SiteAPIResp{}, err
	}
	return tryKept(ctx, r, path), nil
}

func (c *Core) setAPIRule(ctx context.Context, call *rpc.Call, req *rpc.SiteAPIReq, rule nginx.APIRule, what string) (siteRow, error) {
	path := rule.Path
	siteMu.Lock()
	defer siteMu.Unlock()
	r, err := c.loadSite(ctx, req.Name)
	if err != nil {
		return r, err
	}
	if r.ng.Mode == nginx.ModeFull && r.ng.Full != "" {
		return r, rpc.Invalid("Website đang dùng file nginx tự viết nên panel không đặt mức cho API được")
	}
	prev := c.siteAPIs(ctx, r.s.Name)
	next := apiRules{Others: prev.Others}
	next.Rules = slices.DeleteFunc(slices.Clone(prev.Rules), func(x nginx.APIRule) bool { return x.Path == path })
	if req.Level != "" || rule.CacheSec > 0 {
		next.Rules = append(next.Rules, rule)
	}
	if rule.First {
		next.Others = req.Others
	} else if !slices.ContainsFunc(next.Rules, func(x nginx.APIRule) bool { return x.First }) {
		next.Others = 0
	}
	if rule.CacheSec > 0 && r.s.Kind == nginx.KindStatic {
		return r, rpc.Invalid("Website tĩnh không có API để đệm")
	}
	if err := c.db.SetSettingJSON(ctx, apiKey(r.s.Name), next); err != nil {
		return r, err
	}
	conf, err := c.renderSite(ctx, r)
	if err == nil {
		err = c.web.Apply(ctx, map[string]string{nginx.SiteFile(r.s.Name): conf})
	}
	if err != nil {
		_ = c.db.SetSettingJSON(ctx, apiKey(r.s.Name), prev)
		c.record(ctx, call, "site.api", r.s.Name+" "+path, firstLineOf(err), false)
		return r, rpc.Invalid(err.Error())
	}
	c.record(ctx, call, "site.api", r.s.Name+" "+path, what, true)
	return r, nil
}

// tryKept asks for the API a few times, as a visitor who is not signed in,
// and tells whether nginx keeps its answer. An application can prevent it
// without anybody noticing (a session cookie on every answer).
func tryKept(ctx context.Context, r siteRow, path string) *rpc.SiteAPIResp {
	if strings.Contains(path, "*") || len(r.s.Domains) == 0 || strings.HasPrefix(r.s.Domains[0], "*") {
		return &rpc.SiteAPIResp{}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client := siteClient(r.s.Domains[0], r.cert.Mode != "")
	url := siteURL(r.s.Domains[0], r.cert.Mode != "") + (&neturl.URL{Path: path}).EscapedPath()
	out := &rpc.SiteAPIResp{}
	for i := range 4 {
		if i > 0 { // nginx's old workers may still answer right after a change
			select {
			case <-ctx.Done():
				return out
			case <-time.After(400 * time.Millisecond):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return out
		}
		req.Header.Set("User-Agent", siteCheckUA+version.Version)
		resp, err := client.Do(req)
		if err != nil {
			return out
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode != http.StatusOK:
			out.Kept, out.Why = "no", fmt.Sprintf("API trả mã %d khi chưa đăng nhập, chỉ kết quả thành công (200) mới được đệm", resp.StatusCode)
		case resp.Header.Get(nginx.APICacheHeader) == "HIT":
			return &rpc.SiteAPIResp{Kept: "yes"}
		case resp.Header.Get("Set-Cookie") != "":
			out.Kept, out.Why = "no", "app gửi cookie (Set-Cookie) kèm mỗi câu trả lời, thường là phiên đăng nhập được tạo sẵn cho mọi khách"
		case resp.Header.Get("Cache-Control") != "":
			out.Kept, out.Why = "no", "app báo không được giữ lại (Cache-Control: "+validate.Clip(resp.Header.Get("Cache-Control"), 100)+")"
		case resp.Header.Get(nginx.APICacheHeader) == "":
			out.Kept, out.Why = "", ""
		default:
			out.Kept, out.Why = "no", "app không cho giữ lại câu trả lời của API này"
		}
	}
	return out
}

// trafficAPIs is a website's APIs over the last minutes with their levels.
// One with a level is listed even when nobody called it.
func (c *Core) trafficAPIs(ctx context.Context, _ *rpc.Call, req *rpc.TrafficReq) (*rpc.TrafficAPIs, error) {
	w, err := trafficWindow(req.Window)
	if err != nil {
		return nil, err
	}
	r, err := c.loadSite(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	set := c.siteAPIs(ctx, r.s.Name)
	left := map[string]nginx.APIRule{}
	for _, x := range set.Rules {
		left[x.Path] = x
	}
	out := &rpc.TrafficAPIs{Window: w, Others: set.Others, OthersDefault: c.defaultOthers(ctx, r),
		Locked: r.ng.Mode == nginx.ModeFull && r.ng.Full != "", APIs: []rpc.TrafficAPI{}}
	list, other := c.traffic.APIs(r.s.Name, w)
	add := func(a traffic.API) {
		x := rpc.TrafficAPI{Path: a.Path, N: a.N, S4: a.S4, S5: a.S5, S429: a.S429, AvgMs: -1, Load: a.Load, AtOnce: a.AtOnce}
		if a.AvgDur >= 0 {
			x.AvgMs = int(a.AvgDur*1000 + 0.5)
		}
		if rule, ok := left[a.Path]; ok {
			delete(left, a.Path)
			x.PerMin, x.Conns, x.CacheSec = rule.PerMin, rule.Conns, rule.CacheSec
			switch {
			case rule.First:
				x.Level = apiFirst
			case rule.PerMin+rule.Conns > 0:
				x.Level = apiLimit
			}
		}
		out.APIs = append(out.APIs, x)
	}
	for i, a := range list {
		if _, ruled := left[a.Path]; ruled || i < apisKept || a.Load >= 0.05 {
			add(a)
		} else {
			other += a.N
		}
	}
	for _, x := range set.Rules {
		if _, ok := left[x.Path]; ok {
			add(traffic.API{Path: x.Path, AvgDur: -1})
		}
	}
	out.Other = other
	return out, nil
}
