package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"vpanel/internal/cloudflare"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

// Banned addresses that come through Cloudflare are given to Cloudflare as
// well, so that they stop there and cost the VPS nothing. The administrator
// connects an account with an API token. An address goes to the domains it
// was seen on, not to all of them: a rule takes a call each, and nginx
// refuses it everywhere meanwhile.

const (
	keyCFConns  = "cloudflare.conns"
	keyCFTag    = "cloudflare.tag"
	maxCFConns  = 10
	maxCFRules  = 10_000 // of one connection; an account may have 50,000
	cfPushEvery = 15 * time.Second
	cfPassOps   = 25 // calls in one round, so that nobody waits long for the lock
	cfTidyEvery = 24 * time.Hour
	cfNote      = "VPanel "
	cfProbeIP   = "192.0.2.123" // of a documentation network: nobody's
)

// cfConn is one token and the domains it manages.
type cfConn struct {
	ID       string   `json:"id"`
	Token    string   `json:"token"` // sealed
	Zones    []cfZone `json:"zones"`
	Added    int64    `json:"added"`
	Removing bool     `json:"removing,omitempty"` // its rules are being taken back
	Levels   bool     `json:"levels"`             // it may change the security level
}

type cfZone struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Account string `json:"account"`
	Active  bool   `json:"active"`
}

type cfPush struct {
	kick chan struct{}
	run  sync.Mutex // one round, or one change of the connections, at a time

	mu     sync.Mutex
	health map[string]*cfHealth
}

// cfHealth is how a connection does.
type cfHealth struct {
	err    string
	pause  time.Time
	okAt   time.Time
	tidied time.Time
	cap    *rateCap
}

func (p *cfPush) changed() {
	select {
	case p.kick <- struct{}{}:
	default:
	}
}

func (p *cfPush) of(id string) *cfHealth {
	if p.health == nil {
		p.health = map[string]*cfHealth{}
	}
	h := p.health[id]
	if h == nil {
		// Cloudflare takes 1,200 calls in five minutes from an account's
		// owner, whatever program makes them: half of that is left.
		h = &cfHealth{cap: &rateCap{rate: 1.8, burst: 60}}
		p.health[id] = h
	}
	return h
}

// cfClient speaks to Cloudflare (VPANEL_CF_API, which only root can set in
// the core's environment, names a stand-in on this machine for the tests).
func (c *Core) cfClient(token string) *cloudflare.Client {
	h := guardedClient()
	base := os.Getenv("VPANEL_CF_API")
	if strings.HasPrefix(base, "http://127.0.0.1:") {
		h = &http.Client{}
	} else {
		base = ""
	}
	return &cloudflare.Client{Base: base, Token: token, HTTP: h}
}

func (c *Core) cfConns(ctx context.Context) []cfConn {
	var list []cfConn
	_, _ = c.db.SettingJSON(ctx, keyCFConns, &list)
	return list
}

func (c *Core) openCF(k cfConn) (*cloudflare.Client, error) {
	token, err := c.openSecret("cloudflare:"+k.ID, k.Token)
	if err != nil {
		return nil, err
	}
	return c.cfClient(token), nil
}

// cfTag marks this panel's rules: another VPS may serve the same domain.
func (c *Core) cfTag(ctx context.Context) (string, error) {
	var tag string
	if ok, _ := c.db.SettingJSON(ctx, keyCFTag, &tag); ok && tag != "" {
		return tag, nil
	}
	tag = randHex(4)
	return tag, c.db.SetSettingJSON(ctx, keyCFTag, tag)
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// cfZoneOf finds the domain a host name belongs to, the longest that fits.
func cfZoneOf(conns []cfConn, host string) (conn int, z cfZone, ok bool) {
	host = strings.TrimPrefix(strings.ToLower(host), "*.")
	for i, k := range conns {
		if k.Removing {
			continue
		}
		for _, x := range k.Zones {
			if (host == x.Name || strings.HasSuffix(host, "."+x.Name)) && len(x.Name) > len(z.Name) {
				conn, z, ok = i, x, true
			}
		}
	}
	return conn, z, ok
}

type cfAt struct {
	conn int
	zone string
}

// siteZones are the domains at Cloudflare of each website.
func (c *Core) siteZones(ctx context.Context, conns []cfConn) map[string][]cfAt {
	all, err := c.allSites(ctx)
	if err != nil {
		return nil
	}
	out := map[string][]cfAt{}
	for _, r := range all {
		for _, d := range r.s.Domains {
			if i, z, ok := cfZoneOf(conns, d); ok && !slices.Contains(out[r.s.Name], cfAt{i, z.ID}) {
				out[r.s.Name] = append(out[r.s.Name], cfAt{i, z.ID})
			}
		}
	}
	return out
}

// ---- the rounds ----

func (c *Core) watchCFPush(ctx context.Context) {
	if c.dev {
		return
	}
	t := time.NewTicker(cfPushEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.push.kick:
		case <-t.C:
		}
		c.pushCloudflare(ctx)
	}
}

type cfRow struct {
	conn, zone, key, id string
	own                 bool
}

func (c *Core) cfRows(ctx context.Context) ([]cfRow, error) {
	rows, err := c.db.QueryContext(ctx, "SELECT conn, zone, ipkey, rule_id, own FROM cf_rules")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []cfRow
	for rows.Next() {
		var r cfRow
		if err := rows.Scan(&r.conn, &r.zone, &r.key, &r.id, &r.own); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// pushCloudflare makes Cloudflare's rules what the bans are: rules of bans
// that are over go first, then the new ones come.
func (c *Core) pushCloudflare(ctx context.Context) {
	c.push.run.Lock()
	defer c.push.run.Unlock()
	conns := c.cfConns(ctx)
	if len(conns) == 0 {
		return
	}
	tag, err := c.cfTag(ctx)
	if err != nil {
		return
	}
	rows, err := c.cfRows(ctx)
	if err != nil {
		return
	}
	keys := c.blockedKeys(ctx)
	banned := map[string]bool{}
	for _, k := range keys {
		banned[k] = true
	}
	have, n := map[string]bool{}, map[string]int{}
	gone := map[string][]cfRow{}
	for _, r := range rows {
		have[r.zone+" "+r.key] = true
		n[r.conn]++
		if i := slices.IndexFunc(conns, func(k cfConn) bool { return k.ID == r.conn }); i < 0 {
			_, _ = c.db.ExecContext(ctx, "DELETE FROM cf_rules WHERE conn = ?", r.conn)
		} else if !banned[r.key] || conns[i].Removing {
			gone[r.conn] = append(gone[r.conn], r)
		}
	}
	type job struct{ zone, key string }
	add := map[string][]job{}
	if len(keys) > 0 {
		zones := c.siteZones(ctx, conns)
		seen := c.traffic.ProxiedSites(time.Hour, validate.KeyOf)
		for _, k := range keys {
			for _, site := range seen[k] {
				for _, at := range zones[site] {
					id := conns[at.conn].ID
					if h := at.zone + " " + k; !have[h] && n[id] < maxCFRules {
						have[h] = true
						n[id]++
						add[id] = append(add[id], job{at.zone, k})
					}
				}
			}
		}
	}
	c.tidyAttacks(ctx)
	attacks := c.cfAttacks(ctx)
	for _, k := range conns {
		levels := levelsDue(attacks, k, c.now().Unix())
		c.push.mu.Lock()
		h := c.push.of(k.ID)
		wait := c.now().Before(h.pause)
		tidy := !k.Removing && c.now().Sub(h.tidied) >= cfTidyEvery
		c.push.mu.Unlock()
		if wait || len(gone[k.ID])+len(add[k.ID]) == 0 && !tidy && !levels && !k.Removing {
			continue
		}
		cl, err := c.openCF(k)
		if err != nil {
			c.cfSaid(k.ID, err)
			continue
		}
		ops := 0
		more := func() bool {
			if ops++; ops > cfPassOps || !h.cap.allow(c.now()) {
				time.AfterFunc(2*time.Second, c.push.changed)
				return false
			}
			return true
		}
		left := false
		if levels {
			err = c.cfLevels(ctx, cl, k)
		}
		for _, r := range gone[k.ID] {
			if err != nil {
				break
			}
			if r.own {
				if !more() {
					left = true
					break
				}
				if err = cl.Unblock(ctx, r.zone, r.id); err != nil {
					break
				}
			}
			_, _ = c.db.ExecContext(ctx, "DELETE FROM cf_rules WHERE zone = ? AND ipkey = ?", r.zone, r.key)
		}
		if k.Removing {
			var e *cloudflare.Error
			if err == nil && !left || errors.As(err, &e) && !e.Passing() { // a token that works no more has nothing to take back with
				c.cfForget(ctx, k.ID)
			} else if err != nil {
				c.cfSaid(k.ID, err)
			}
			continue
		}
		for _, j := range add[k.ID] {
			if err != nil || left || !more() {
				break
			}
			err = c.cfBlock(ctx, cl, k.ID, j.zone, j.key, cfNote+tag)
		}
		if err == nil && tidy {
			if err = c.cfTidy(ctx, cl, k, cfNote+tag); err == nil {
				c.push.mu.Lock()
				h.tidied = c.now()
				c.push.mu.Unlock()
			}
		}
		c.cfSaid(k.ID, err)
	}
}

func (c *Core) cfBlock(ctx context.Context, cl *cloudflare.Client, conn, zone, key, note string) error {
	id, err := cl.Block(ctx, zone, key, note)
	own := true
	var e *cloudflare.Error
	switch {
	case errors.Is(err, cloudflare.ErrDuplicate): // the administrator's, or another VPS's
		own = false
	case errors.As(err, &e) && !e.Denied() && !e.Passing(): // this one address
		c.log.Warn("Cloudflare did not take an address", "key", key, "err", err)
		own = false
	case err != nil:
		return err
	}
	_, err = c.db.ExecContext(ctx, "INSERT OR REPLACE INTO cf_rules(conn, zone, ipkey, rule_id, own, created) VALUES(?, ?, ?, ?, ?, ?)",
		conn, zone, key, id, own, c.now().Unix())
	if err != nil && own {
		_ = cl.Unblock(ctx, zone, id)
	}
	return err
}

// cfTidy removes this panel's rules that it does not know: one made just
// before the panel was stopped, or a check's that could not be undone.
func (c *Core) cfTidy(ctx context.Context, cl *cloudflare.Client, k cfConn, note string) error {
	rows, err := c.cfRows(ctx)
	if err != nil {
		return err
	}
	known, zones := map[string]bool{}, map[string]bool{}
	for _, r := range rows {
		known[r.id] = true
	}
	for _, ats := range c.siteZones(ctx, []cfConn{k}) {
		for _, at := range ats {
			zones[at.zone] = true
		}
	}
	for z := range zones {
		list, err := cl.Rules(ctx, z, note, maxCFRules)
		if err != nil {
			return err
		}
		for _, r := range list {
			if !known[r.ID] {
				if err := cl.Unblock(ctx, z, r.ID); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// cfSaid keeps how the last call went, and waits after a failure.
func (c *Core) cfSaid(id string, err error) {
	now := c.now()
	c.push.mu.Lock()
	defer c.push.mu.Unlock()
	h := c.push.of(id)
	if err == nil {
		h.err, h.okAt, h.pause = "", now, time.Time{}
		return
	}
	if h.err == "" {
		c.log.Warn("Cloudflare", "err", err)
	}
	h.err, h.pause = firstLineOf(err), now.Add(time.Minute)
	var e *cloudflare.Error
	if errors.As(err, &e) {
		switch {
		case e.Status == http.StatusTooManyRequests:
			h.pause = now.Add(max(e.Retry, 5*time.Minute))
		case e.Denied():
			h.pause = now.Add(10 * time.Minute)
		}
	}
}

func (c *Core) cfForget(ctx context.Context, id string) {
	list := slices.DeleteFunc(c.cfConns(ctx), func(k cfConn) bool { return k.ID == id })
	if err := c.db.SetSettingJSON(ctx, keyCFConns, list); err != nil {
		return
	}
	_, _ = c.db.ExecContext(ctx, "DELETE FROM cf_rules WHERE conn = ?", id)
	_ = c.changeAttacks(ctx, func(l []cfAttack) []cfAttack {
		return slices.DeleteFunc(l, func(a cfAttack) bool { return a.Conn == id })
	})
	c.push.mu.Lock()
	delete(c.push.health, id)
	c.push.mu.Unlock()
}

// cloudflareError is what the health page says of connections that fail.
func (c *Core) cloudflareError() string {
	c.push.mu.Lock()
	defer c.push.mu.Unlock()
	for _, h := range c.push.health {
		if h.err != "" && c.now().Sub(h.okAt) > 5*time.Minute {
			return h.err
		}
	}
	return ""
}

// ---- the page ----

func (c *Core) cloudflareGet(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.CloudflareResp, error) {
	conns := c.cfConns(ctx)
	out := &rpc.CloudflareResp{Conns: []rpc.CloudflareConn{}, Missing: []string{}}
	n := map[string]int{}
	rows, err := c.cfRows(ctx)
	if err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	for _, r := range rows {
		if r.own {
			n[r.conn]++
			keys[r.key] = true
		}
	}
	out.Blocked = len(keys)
	all, err := c.allSites(ctx)
	if err != nil {
		return nil, err
	}
	used := map[string]int{}
	for _, ats := range c.siteZones(ctx, conns) {
		for _, at := range ats {
			used[at.zone]++
		}
	}
	for _, k := range conns {
		v := rpc.CloudflareConn{ID: k.ID, Added: k.Added, Removing: k.Removing, Rules: n[k.ID], Levels: k.Levels, Zones: []rpc.CloudflareZone{}}
		var names []string
		for _, z := range k.Zones {
			if !slices.Contains(names, z.Account) {
				names = append(names, z.Account)
			}
			v.Zones = append(v.Zones, rpc.CloudflareZone{Name: z.Name, Active: z.Active, Sites: used[z.ID]})
		}
		slices.SortStableFunc(v.Zones, func(a, b rpc.CloudflareZone) int { return b.Sites - a.Sites })
		v.Account = validate.Clip(strings.Join(names, ", "), 200)
		c.push.mu.Lock()
		if h := c.push.health[k.ID]; h != nil {
			v.Error = h.err
		}
		c.push.mu.Unlock()
		out.Conns = append(out.Conns, v)
	}
	sum := c.traffic.Summary(60)
	for _, r := range all {
		if sum[r.s.Name].Proxied == 0 {
			continue
		}
		for _, d := range r.s.Domains {
			if _, _, ok := cfZoneOf(conns, d); !ok {
				out.Missing = append(out.Missing, d)
				break
			}
		}
	}
	return out, nil
}

// cloudflareBlocked lists the addresses Cloudflare refuses, newest first, a
// page at a time. It goes by the rules, not by the bans: one whose ban is
// over stays in the list until Cloudflare let go of it.
func (c *Core) cloudflareBlocked(ctx context.Context, _ *rpc.Call, req *rpc.BansReq) (*rpc.CloudflareBlockedResp, error) {
	q := strings.TrimSpace(req.Query)
	if len(q) > 45 || strings.ContainsAny(q, "%_\\") {
		return nil, rpc.Invalid("Từ khóa tìm không hợp lệ")
	}
	limit := req.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	out := &rpc.CloudflareBlockedResp{Items: []rpc.CloudflareBlocked{}}
	if err := c.db.QueryRowContext(ctx, "SELECT COUNT(DISTINCT ipkey) FROM cf_rules WHERE own = 1").Scan(&out.All); err != nil {
		return nil, err
	}
	const from = ` FROM cf_rules r LEFT JOIN bans b ON b.ip = r.ipkey
		WHERE r.own = 1 AND (r.ipkey LIKE ?1 OR b.addr LIKE ?1 OR b.reason LIKE ?1)`
	like := "%" + q + "%"
	if err := c.db.QueryRowContext(ctx, "SELECT COUNT(DISTINCT r.ipkey)"+from, like).Scan(&out.Total); err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, k := range c.cfConns(ctx) {
		for _, z := range k.Zones {
			names[z.ID] = z.Name
		}
	}
	rows, err := c.db.QueryContext(ctx, `SELECT r.ipkey, GROUP_CONCAT(r.zone), MIN(r.created) AS since, COALESCE(MAX(b.reason), ''),
		COALESCE(MAX(CASE WHEN b.until > ?2 AND b.soft = 0 THEN b.until END), 0)`+from+`
		GROUP BY r.ipkey ORDER BY since DESC, r.ipkey LIMIT ?3 OFFSET ?4`, like, c.now().Unix(), limit, max(req.Offset, 0))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		b := rpc.CloudflareBlocked{Domains: []string{}}
		var zones string
		if err := rows.Scan(&b.IP, &zones, &b.Since, &b.Reason, &b.Until); err != nil {
			return nil, err
		}
		for _, z := range strings.Split(zones, ",") {
			if n := names[z]; n != "" {
				b.Domains = append(b.Domains, n)
			}
		}
		slices.Sort(b.Domains)
		out.Items = append(out.Items, b)
	}
	return out, rows.Err()
}

var reCFToken = regexp.MustCompile(`^[A-Za-z0-9_-]{30,200}$`)

// cloudflareConnect checks a token (does it see domains, may it write rules)
// and keeps it. One that sees every domain of a connection made before
// takes its place.
func (c *Core) cloudflareConnect(ctx context.Context, call *rpc.Call, req *rpc.CloudflareConnectReq) (*rpc.CloudflareResp, error) {
	token := strings.TrimSpace(req.Token)
	switch {
	case strings.HasPrefix(token, "cfk_"):
		return nil, rpc.Invalid("Đây là Global API Key, có toàn quyền với tài khoản: hãy tạo API Token theo hướng dẫn")
	case !reCFToken.MatchString(token):
		return nil, rpc.Invalid("API Token không đúng định dạng")
	}
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	tag, err := c.cfTag(ctx)
	if err != nil {
		return nil, err
	}
	cl := c.cfClient(token)
	list, err := cl.Zones(ctx)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	if len(list) == 0 {
		return nil, rpc.Invalid("Token này không thấy tên miền nào: cần quyền Zone → Zone → Read cho các tên miền của bạn")
	}
	k := cfConn{ID: randHex(6), Added: c.now().Unix()}
	for _, z := range list {
		k.Zones = append(k.Zones, cfZone{ID: z.ID, Name: strings.ToLower(validate.Clip(z.Name, 253)),
			Account: validate.Clip(z.Account.Name, 100), Active: z.Status == "active" && !z.Paused})
	}
	// Whether it may write is only known by writing: a rule about an address
	// nobody has, taken back at once.
	try := k.Zones[0].ID
	for _, ats := range c.siteZones(ctx, []cfConn{k}) {
		try = ats[0].zone
		break
	}
	id, err := cl.Block(ctx, try, cfProbeIP, cfNote+tag+" check")
	switch {
	case errors.Is(err, cloudflare.ErrDuplicate):
	case err != nil:
		var e *cloudflare.Error
		if errors.As(err, &e) && e.Denied() {
			return nil, rpc.Invalid("Token chưa có quyền chặn IP: cần Zone → Firewall Services → Edit")
		}
		return nil, rpc.Invalid(err.Error())
	default:
		if err := cl.Unblock(ctx, try, id); err != nil {
			c.log.Warn("Cloudflare: the check's rule is left for later", "err", err)
		}
	}

	// The same way for the security level: it is set to what it is.
	if level, err := cl.Level(ctx, try); err == nil && level != "" {
		k.Levels = cl.SetLevel(ctx, try, level) == nil
	}

	c.push.run.Lock()
	defer c.push.run.Unlock()
	conns := c.cfConns(ctx)
	at := slices.IndexFunc(conns, func(o cfConn) bool {
		return !slices.ContainsFunc(o.Zones, func(z cfZone) bool {
			return !slices.ContainsFunc(k.Zones, func(n cfZone) bool { return n.ID == z.ID })
		})
	})
	if at >= 0 {
		k.ID, k.Added = conns[at].ID, conns[at].Added
	} else if len(conns) >= maxCFConns {
		return nil, rpc.Invalid(fmt.Sprintf("Tối đa %d kết nối", maxCFConns))
	}
	if k.Token, err = c.sealSecret("cloudflare:"+k.ID, token); err != nil {
		return nil, err
	}
	if at >= 0 {
		conns[at] = k
	} else {
		conns = append(conns, k)
	}
	if err := c.db.SetSettingJSON(ctx, keyCFConns, conns); err != nil {
		return nil, err
	}
	c.cfSaid(k.ID, nil)
	c.push.changed()
	c.record(ctx, call, "cloudflare.connect", k.Zones[0].Account, fmt.Sprintf("%d tên miền", len(k.Zones)), true)
	return c.cloudflareGet(ctx, call, &rpc.Empty{})
}

// cloudflareRemove takes back the rules of a connection, then forgets it.
func (c *Core) cloudflareRemove(ctx context.Context, call *rpc.Call, req *rpc.CloudflareRemoveReq) (*rpc.CloudflareResp, error) {
	c.push.run.Lock()
	conns := c.cfConns(ctx)
	i := slices.IndexFunc(conns, func(k cfConn) bool { return k.ID == req.ID })
	if i < 0 {
		c.push.run.Unlock()
		return nil, rpc.ErrNotFound
	}
	conns[i].Removing = true
	err := c.db.SetSettingJSON(ctx, keyCFConns, conns)
	c.push.run.Unlock()
	if err != nil {
		return nil, err
	}
	c.push.mu.Lock()
	c.push.of(req.ID).pause = time.Time{}
	c.push.mu.Unlock()
	c.push.changed()
	c.record(ctx, call, "cloudflare.remove", conns[i].Zones[0].Account, "", true)
	return c.cloudflareGet(ctx, call, &rpc.Empty{})
}

// atCloudflare are the addresses Cloudflare refuses.
func (c *Core) atCloudflare(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	rows, _ := c.cfRows(ctx)
	for _, r := range rows {
		if r.own {
			out[r.key] = true
		}
	}
	return out
}
