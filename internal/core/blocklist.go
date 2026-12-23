package core

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"vpanel/internal/firewall"
	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
	"vpanel/internal/traffic"
	"vpanel/internal/validate"
)

// A visitor who comes through Cloudflare cannot be stopped by the firewall:
// it sees Cloudflare. Such an address, once banned, is refused by nginx too.
// Only those are given to nginx, as every change of the list reloads it and
// the SSH guard alone bans many addresses a day.

const (
	keyNeverBan   = "traffic.never"
	maxNever      = 200
	blockRetry    = time.Minute // after nginx refused the list
	botKnownFor   = 24 * time.Hour
	botUnknownFor = 10 * time.Minute
)

type botState int

const (
	botNo botState = iota
	botYes
	botUnknown // DNS did not answer
)

type blockState struct {
	kick chan struct{}

	mu     sync.Mutex
	keys   map[string]bool // what nginx refuses (validate.AddrKey)
	err    string
	failed time.Time
	bots   map[string]botSeen
}

type botSeen struct {
	is    botState
	until time.Time
}

// changed has the list looked at now.
func (b *blockState) changed() {
	select {
	case b.kick <- struct{}{}:
	default:
	}
}

func (b *blockState) has(ip string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.keys) > 0 && b.keys[validate.KeyOf(ip)]
}

func (b *blockState) state() (n int, err string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.keys), b.err
}

func (b *blockState) bot(ip string, now time.Time) (is botState, known bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.bots[validate.KeyOf(ip)]
	return s.is, ok && now.Before(s.until)
}

// loadBlocked gives nginx's files the list as it was before a restart.
func (c *Core) loadBlocked(ctx context.Context) { c.setBlocked(c.blockedKeys(ctx)) }

func (c *Core) setBlocked(keys []string) {
	m := map[string]bool{}
	for _, k := range keys {
		m[k] = true
	}
	c.blocks.mu.Lock()
	same := maps.Equal(m, c.blocks.keys)
	c.blocks.keys = m
	c.blocks.mu.Unlock()
	nginx.SetBlocked(keys)
	if !same {
		c.push.changed()
	}
}

// blockedKeys are the addresses banned on every port that came through
// Cloudflare, those banned the longest first.
func (c *Core) blockedKeys(ctx context.Context) []string {
	rows, err := c.db.QueryContext(ctx,
		"SELECT ip FROM bans WHERE until > ? AND soft = 0 AND scope = ? AND web = 1 AND ip <> ? ORDER BY until DESC LIMIT ?",
		c.now().Unix(), int(firewall.ScopeAll), validate.LoopbackKey, nginx.MaxBlocked)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil {
			if _, err := validate.ParseKey(k); err == nil { // it is written into a file
				out = append(out, k)
			}
		}
	}
	return out
}

// markBlocked notes which banned addresses were seen behind Cloudflare.
func (c *Core) markBlocked(ctx context.Context) {
	rows, err := c.db.QueryContext(ctx, "SELECT ip FROM bans WHERE until > ? AND soft = 0 AND scope = ? AND web = 0",
		c.now().Unix(), int(firewall.ScopeAll))
	if err != nil {
		return
	}
	var bans []string
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil {
			bans = append(bans, k)
		}
	}
	rows.Close()
	if len(bans) == 0 {
		return
	}
	seen := c.traffic.ProxiedSites(time.Hour, validate.KeyOf)
	for _, k := range bans {
		if len(seen[k]) > 0 {
			_, _ = c.db.ExecContext(ctx, "UPDATE bans SET web = 1 WHERE ip = ?", k)
		}
	}
}

// applyBlocked has nginx refuse who is banned, and let in whose ban is over.
func (c *Core) applyBlocked(ctx context.Context) {
	c.markBlocked(ctx)
	c.setBlocked(c.blockedKeys(ctx))
	c.blocks.mu.Lock()
	wait := c.blocks.err != "" && c.now().Sub(c.blocks.failed) < blockRetry
	c.blocks.mu.Unlock()
	if wait || c.dev || !nginx.TrafficCurrent() { // not there, or not written yet
		return
	}
	siteMu.Lock()
	changed, err := c.web.ApplyBlocked(ctx)
	siteMu.Unlock()
	c.blocks.mu.Lock()
	n := len(c.blocks.keys)
	c.blocks.err = ""
	if err != nil {
		c.blocks.err, c.blocks.failed = firstLineOf(err), c.now()
	}
	c.blocks.mu.Unlock()
	if err != nil {
		c.log.Warn("nginx did not take the banned addresses", "err", err)
	} else if changed {
		c.log.Info("nginx refuses banned addresses behind Cloudflare", "addresses", n)
	}
}

// ---- who is never banned ----

func (c *Core) neverList(ctx context.Context) []rpc.NeverBan {
	list := []rpc.NeverBan{}
	_, _ = c.db.SettingJSON(ctx, keyNeverBan, &list)
	return list
}

func inNever(list []rpc.NeverBan, a netip.Addr) (rpc.NeverBan, bool) {
	a = a.Unmap().WithZone("")
	who := netip.PrefixFrom(a, a.BitLen())
	if a.Is6() { // banned by /64
		who = netip.PrefixFrom(a, 64).Masked()
	}
	for _, n := range list {
		if p, err := validate.Prefix(n.IP); err == nil && p.Overlaps(who) {
			return n, true
		}
	}
	return rpc.NeverBan{}, false
}

// neverBanned: whether the administrator said so of an address, and the
// note about it (" (…)").
func (c *Core) neverBanned(ctx context.Context, a netip.Addr) (note string, ok bool) {
	n, ok := inNever(c.neverList(ctx), a)
	if ok && n.Note != "" {
		note = " (" + n.Note + ")"
	}
	return note, ok
}

func cleanNever(in []rpc.NeverBan) ([]rpc.NeverBan, error) {
	if len(in) > maxNever {
		return nil, rpc.Invalid(fmt.Sprintf("Tối đa %d mục", maxNever))
	}
	out, seen := []rpc.NeverBan{}, map[string]bool{}
	for _, n := range in {
		p, err := validate.Prefix(strings.TrimSpace(n.IP))
		if err != nil {
			return nil, rpc.Invalid("Địa chỉ không hợp lệ: " + validate.Clip(n.IP, 64))
		}
		if p.Addr().Is4() && p.Bits() < 16 || p.Addr().Is6() && p.Bits() < 32 {
			return nil, rpc.Invalid("Dải " + p.String() + " quá rộng (IPv4 từ /16, IPv6 từ /32)")
		}
		ip := p.String()
		if p.IsSingleIP() {
			ip = p.Addr().String()
		}
		if seen[ip] {
			continue
		}
		seen[ip] = true
		out = append(out, rpc.NeverBan{IP: ip, Note: validate.Clip(strings.TrimSpace(keyText(n.Note, false)), 80)})
	}
	return out, nil
}

func (c *Core) trafficNever(ctx context.Context, call *rpc.Call, req *rpc.TrafficNeverReq) (*rpc.TrafficSuspectsResp, error) {
	list, err := cleanNever(req.Items)
	if err != nil {
		return nil, err
	}
	if err := c.db.SetSettingJSON(ctx, keyNeverBan, list); err != nil {
		return nil, err
	}
	lifted := 0
	for k := range c.bannedKeys(ctx) {
		a, err := netip.ParseAddr(strings.TrimSuffix(k, "/64"))
		if err != nil {
			continue
		}
		if _, ok := inNever(list, a); !ok {
			continue
		}
		if found, err := removeBan(ctx, c.db, c.fw, k, c.now().Unix()); err != nil {
			c.log.Warn("firewall unban failed", "key", k, "err", err)
		} else if found {
			lifted++
		}
	}
	for _, k := range c.suspectKeys(ctx) {
		if a, err := netip.ParseAddr(strings.TrimSuffix(k, "/64")); err == nil {
			if _, ok := inNever(list, a); ok {
				_, _ = c.db.ExecContext(ctx, "DELETE FROM traffic_suspects WHERE ipkey = ?", k)
			}
		}
	}
	c.blocks.changed()
	c.record(ctx, call, "firewall.never", fmt.Sprintf("%d mục", len(list)), fmt.Sprintf("gỡ chặn %d địa chỉ", lifted), true)
	return c.trafficSuspects(ctx, call, &rpc.TrafficSuspectsReq{})
}

func (c *Core) suspectKeys(ctx context.Context) []string {
	rows, err := c.db.QueryContext(ctx, "SELECT DISTINCT ipkey FROM traffic_suspects")
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil {
			out = append(out, k)
		}
	}
	return out
}

// ---- search engines ----

// dnsLookup is what searchBot asks DNS with (tests have their own).
var dnsLookup = struct {
	addr func(ctx context.Context, ip string) ([]string, error)
	host func(ctx context.Context, name string) ([]string, error)
}{net.DefaultResolver.LookupAddr, net.DefaultResolver.LookupHost}

// searchBot reports whether an address is a search engine's crawler, as the
// engines say to check it: its name in DNS is theirs, and that name leads
// back to it. What it says of itself anybody can say.
func (c *Core) searchBot(ctx context.Context, ip string) botState {
	now := c.now()
	if b, known := c.blocks.bot(ip, now); known {
		return b
	}
	b := lookupBot(ctx, ip)
	keep := botKnownFor
	if b == botUnknown {
		keep = botUnknownFor
	}
	c.blocks.mu.Lock()
	defer c.blocks.mu.Unlock()
	if c.blocks.bots == nil || len(c.blocks.bots) > 5000 {
		c.blocks.bots = map[string]botSeen{}
	}
	c.blocks.bots[validate.KeyOf(ip)] = botSeen{b, now.Add(keep)}
	return b
}

func lookupBot(ctx context.Context, ip string) botState {
	want, err := netip.ParseAddr(ip)
	if err != nil {
		return botNo
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	gone := func(err error) botState {
		var de *net.DNSError
		if errors.As(err, &de) && de.IsNotFound {
			return botNo
		}
		return botUnknown
	}
	names, err := dnsLookup.addr(ctx, ip)
	if err != nil {
		return gone(err)
	}
	for _, n := range names {
		n = strings.ToLower(strings.TrimSuffix(n, "."))
		for _, suffixes := range traffic.Bots {
			for _, s := range suffixes {
				if !strings.HasSuffix(n, s) {
					continue
				}
				back, err := dnsLookup.host(ctx, n)
				if err != nil {
					return gone(err)
				}
				for _, b := range back {
					if a, err := netip.ParseAddr(b); err == nil && a.Unmap() == want.Unmap() {
						return botYes
					}
				}
			}
		}
	}
	return botNo
}
