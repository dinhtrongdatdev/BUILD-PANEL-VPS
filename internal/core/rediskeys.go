package core

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"vpanel/internal/nginx"
	"vpanel/internal/redisd"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

// The keys of a project, a website or everybody: found, read, deleted.

const (
	redisSearchTime = 8 * time.Second
	redisDeleteTime = 35 * time.Second
	redisTTLMax     = 365 * 24 * 3600
)

// redisWalks limits how many walks through all keys run at a time.
var redisWalks = make(chan struct{}, 2)

func redisWalk(ctx context.Context) (func(), error) {
	select {
	case redisWalks <- struct{}{}:
		return func() { <-redisWalks }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(10 * time.Second):
		return nil, rpc.Invalid("Redis đang được quét ở chỗ khác: hãy thử lại sau ít giây")
	}
}

func siteRedisKey(site string) string { return "site.redis." + site }

func (c *Core) siteRedisPrefix(ctx context.Context, site string) string {
	v, _, _ := c.db.Setting(ctx, siteRedisKey(site))
	return v
}

// redisAccess is as whom, and to which keys, a request may go.
func (c *Core) redisAccess(ctx context.Context, sc rpc.RedisScope) (redisd.Access, error) {
	none := redisd.Access{}
	if _, ok := c.redis.Installed(ctx); !ok && !c.dev {
		return none, errNotInstalled
	}
	s, err := c.redisSettings(ctx)
	if err != nil {
		return none, err
	}
	switch {
	case sc.Project != "" && sc.Site != "":
		return none, rpc.Invalid("Chọn project hoặc website, không cả hai")
	case sc.Project != "":
		for _, u := range s.Users {
			if u.Name == sc.Project {
				return u.Access(), nil
			}
		}
		return none, rpc.Invalid("Project này chưa có user Redis riêng")
	case sc.Site != "":
		p := c.siteRedisPrefix(ctx, sc.Site)
		if redisd.ValidPrefix(p) != nil {
			return none, rpc.Invalid("Website này chưa đặt tiền tố khóa Redis")
		}
		return s.Admin(p), nil
	}
	return s.Admin(""), nil
}

func redisWhere(sc rpc.RedisScope) string {
	switch {
	case sc.Project != "":
		return "project " + sc.Project
	case sc.Site != "":
		return "website " + sc.Site
	}
	return "toàn máy chủ"
}

// keyText shows a key or value: control characters and bytes that are not
// text as escapes.
func keyText(s string, lines bool) string {
	var b strings.Builder
	for i, r := range s {
		switch {
		case r == unicode.ReplacementChar && !strings.HasPrefix(s[i:], string(r)):
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case lines && (r == '\n' || r == '\t'), unicode.IsPrint(r):
			b.WriteRune(r)
		case r < 0x80:
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
	}
	return b.String()
}

func redisKeyView(k redisd.Key) rpc.RedisKey {
	return rpc.RedisKey{RedisKeyRef: rpc.RedisKeyRef{DB: k.DB, ID: base64.RawURLEncoding.EncodeToString([]byte(k.Name))},
		Name: keyText(k.Name, false), Type: k.Type, TTL: k.TTL, Bytes: k.Bytes}
}

func redisKeyOf(r rpc.RedisKeyRef) (redisd.Key, error) {
	b, err := base64.RawURLEncoding.DecodeString(r.ID)
	if err != nil {
		return redisd.Key{}, rpc.Invalid("Khóa không hợp lệ")
	}
	return redisd.Key{DB: r.DB, Name: string(b)}, nil
}

func (c *Core) redisKeys(ctx context.Context, _ *rpc.Call, req *rpc.RedisKeysReq) (*rpc.RedisKeysResp, error) {
	a, err := c.redisAccess(ctx, req.RedisScope)
	if err != nil {
		return nil, err
	}
	done, err := redisWalk(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	keys, total, complete, err := c.redis.Keys(ctx, a, req.Match, redisSearchTime)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	out := &rpc.RedisKeysResp{Prefix: a.Prefix, Total: total, Complete: complete, Keys: []rpc.RedisKey{}}
	for _, k := range keys {
		if k.Type != "none" {
			out.Keys = append(out.Keys, redisKeyView(k))
		}
	}
	return out, nil
}

func (c *Core) redisValue(ctx context.Context, _ *rpc.Call, req *rpc.RedisValueReq) (*rpc.RedisValue, error) {
	a, err := c.redisAccess(ctx, req.RedisScope)
	if err != nil {
		return nil, err
	}
	k, err := redisKeyOf(req.RedisKeyRef)
	if err != nil {
		return nil, err
	}
	v, err := c.redis.Value(ctx, a, k)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	out := &rpc.RedisValue{RedisKey: redisKeyView(v.Key), Length: v.Length, Items: []rpc.RedisItem{}}
	for _, it := range v.Items {
		out.Items = append(out.Items, rpc.RedisItem{Field: keyText(it.Field, false), Value: keyText(it.Value, true), Cut: it.Cut})
	}
	return out, nil
}

func (c *Core) redisKeysDelete(ctx context.Context, call *rpc.Call, req *rpc.RedisKeysDeleteReq) (*rpc.RedisKeysDeleteResp, error) {
	if (len(req.Keys) > 0) == (req.Match != "") {
		return nil, rpc.Invalid("Chọn khóa hoặc nhập mẫu cần xóa")
	}
	a, err := c.redisAccess(ctx, req.RedisScope)
	if err != nil {
		return nil, err
	}
	out := &rpc.RedisKeysDeleteResp{Complete: true}
	what := ""
	if req.Match != "" {
		done, err := redisWalk(ctx)
		if err != nil {
			return nil, err
		}
		defer done()
		what = "mẫu " + a.Prefix + req.Match
		out.Deleted, out.Complete, err = c.redis.DeleteMatching(ctx, a, req.Match, redisDeleteTime)
		if err != nil {
			c.record(ctx, call, "redis.delete", redisWhere(req.RedisScope), validate.Clip(what+": "+firstLineOf(err), 400), false)
			return nil, rpc.Invalid(err.Error())
		}
	} else {
		var keys []redisd.Key
		for _, r := range req.Keys {
			k, err := redisKeyOf(r)
			if err != nil {
				return nil, err
			}
			keys = append(keys, k)
		}
		if out.Deleted, err = c.redis.Delete(ctx, a, keys); err != nil {
			return nil, rpc.Invalid(err.Error())
		}
		what = keyText(keys[0].Name, false)
		if len(keys) > 1 {
			what += " và " + strconv.Itoa(len(keys)-1) + " khóa khác"
		}
	}
	c.record(ctx, call, "redis.delete", redisWhere(req.RedisScope), validate.Clip(fmt.Sprintf("%d khóa, %s", out.Deleted, what), 400), true)
	return out, nil
}

func (c *Core) redisTTL(ctx context.Context, call *rpc.Call, req *rpc.RedisTTLReq) (*rpc.Empty, error) {
	if req.TTL < 0 || req.TTL > redisTTLMax {
		return nil, rpc.Invalid("Thời hạn phải từ 1 giây đến 365 ngày")
	}
	a, err := c.redisAccess(ctx, req.RedisScope)
	if err != nil {
		return nil, err
	}
	k, err := redisKeyOf(req.RedisKeyRef)
	if err != nil {
		return nil, err
	}
	if err := c.redis.SetTTL(ctx, a, k, req.TTL); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	c.record(ctx, call, "redis.ttl", redisWhere(req.RedisScope), validate.Clip(fmt.Sprintf("%s: %d giây (0 = không hết hạn)", keyText(k.Name, false), req.TTL), 400), true)
	return &rpc.Empty{}, nil
}

func (c *Core) redisOverview(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.RedisOverview, error) {
	if _, ok := c.redis.Installed(ctx); !ok && !c.dev {
		return nil, errNotInstalled
	}
	s, err := c.redisSettings(ctx)
	if err != nil {
		return nil, err
	}
	done, err := redisWalk(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	o, err := c.redis.Overview(ctx, s, redisSearchTime)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	n := func(k string) int64 { v, _ := strconv.ParseInt(o.Info[k], 10, 64); return v }
	out := &rpc.RedisOverview{Groups: []rpc.RedisGroup{}, Keys: o.Keys, Exact: o.Exact, Hits: n("keyspace_hits"), Misses: n("keyspace_misses"),
		Evicted: n("evicted_keys"), Expired: n("expired_keys"), Clients: n("connected_clients"), Uptime: n("uptime_in_seconds")}
	owners := c.redisOwners(ctx, s)
	for _, g := range o.Groups {
		v := rpc.RedisGroup{Prefix: keyText(g.Prefix, false), Keys: g.Keys, Bytes: g.Bytes}
		for _, w := range owners {
			if strings.HasPrefix(g.Prefix, w.prefix) {
				v.Project, v.Site = w.Project, w.Site
			}
		}
		out.Groups = append(out.Groups, v)
	}
	return out, nil
}

type redisOwner struct {
	rpc.RedisScope
	prefix string
}

// redisOwners are the prefixes given to projects and websites.
func (c *Core) redisOwners(ctx context.Context, s redisd.Settings) []redisOwner {
	var out []redisOwner
	for _, u := range s.Users {
		out = append(out, redisOwner{rpc.RedisScope{Project: u.Name}, u.Prefix})
	}
	all, _ := c.allSites(ctx)
	for _, r := range all {
		if p := c.siteRedisPrefix(ctx, r.s.Name); p != "" {
			out = append(out, redisOwner{rpc.RedisScope{Site: r.s.Name}, p})
		}
	}
	return out
}

func (c *Core) redisFlush(ctx context.Context, call *rpc.Call, _ *rpc.Empty) (*rpc.Empty, error) {
	if _, ok := c.redis.Installed(ctx); !ok {
		return nil, errNotInstalled
	}
	s, err := c.redisSettings(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.redis.Flush(ctx, s); err != nil {
		c.record(ctx, call, "redis.flush", "", firstLineOf(err), false)
		return nil, rpc.Invalid(err.Error())
	}
	c.record(ctx, call, "redis.flush", "", "xóa toàn bộ Redis", true)
	return &rpc.Empty{}, nil
}

// sitesRedis says which keys are a website's. It does not change what the
// website itself does.
func (c *Core) sitesRedis(ctx context.Context, call *rpc.Call, req *rpc.SiteRedisReq) (*rpc.Site, error) {
	siteMu.Lock()
	defer siteMu.Unlock()
	r, err := c.loadSite(ctx, req.Name)
	if err != nil {
		return nil, err
	}
	p := strings.TrimSpace(req.Prefix)
	if p != "" {
		if r.s.Kind == nginx.KindProject {
			return nil, rpc.Invalid("Website của project dùng user Redis của project: mở trang project, tab Redis")
		}
		if err := redisd.ValidPrefix(p); err != nil {
			return nil, rpc.Invalid(err.Error())
		}
		s, err := c.redisSettings(ctx)
		if err != nil {
			return nil, err
		}
		for _, w := range c.redisOwners(ctx, s) {
			if w.Site != r.s.Name && (strings.HasPrefix(p, w.prefix) || strings.HasPrefix(w.prefix, p)) {
				return nil, rpc.Invalid("Tiền tố này trùng với " + w.prefix + " của " + redisWhere(w.RedisScope) + ", xóa cache sẽ mất cả khóa bên đó")
			}
		}
	}
	if err := c.db.SetSetting(ctx, siteRedisKey(r.s.Name), p); err != nil {
		return nil, err
	}
	c.record(ctx, call, "site.redis", r.s.Name, "tiền tố khóa "+p, true)
	v := c.siteView(ctx, r)
	return &v, nil
}
