package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
	"vpanel/internal/traffic"
)

// fakeCF is the part of Cloudflare's API the panel uses.
type fakeCF struct {
	mu    sync.Mutex
	zones map[string]string            // id → name
	rules map[string]map[string]string // zone → id → "value|notes"
	level map[string]string
	fail  int // answer everything with this status
	calls int
	next  int
	ro    bool // the token may only read
}

func (f *fakeCF) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	say := func(status, code int, msg string, result any, total int) {
		w.WriteHeader(status)
		a := map[string]any{"success": status == 200, "errors": []any{}, "result": result, "result_info": map[string]int{"total_count": total}}
		if status != 200 {
			a["errors"] = []any{map[string]any{"code": code, "message": msg}}
		}
		_ = json.NewEncoder(w).Encode(a)
	}
	if f.fail == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "400")
	}
	if f.fail != 0 {
		say(f.fail, 1, "down", nil, 0)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+strings.Repeat("t", 40) {
		say(403, 9109, "Invalid access token", nil, 0)
		return
	}
	p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(p) == 1 {
		var out []any
		for id, n := range f.zones {
			out = append(out, map[string]any{"id": id, "name": n, "status": "active", "account": map[string]string{"id": "acc", "name": "Shop Ltd"}})
		}
		say(200, 0, "", out, len(out))
		return
	}
	zone := p[1]
	if p[2] == "settings" {
		if r.Method == http.MethodPatch {
			var in struct{ Value string }
			_ = json.NewDecoder(r.Body).Decode(&in)
			f.level[zone] = in.Value
		}
		say(200, 0, "", map[string]string{"id": "security_level", "value": f.level[zone]}, 0)
		return
	}
	if r.Method != http.MethodGet && f.ro {
		say(403, 10000, "Authentication error", nil, 0)
		return
	}
	if f.rules[zone] == nil {
		f.rules[zone] = map[string]string{}
	}
	switch r.Method {
	case http.MethodGet:
		out := []any{}
		for id, v := range f.rules[zone] {
			val, note, _ := strings.Cut(v, "|")
			if strings.Contains(note, r.URL.Query().Get("notes")) {
				out = append(out, map[string]any{"id": id, "notes": note, "configuration": map[string]string{"value": val}})
			}
		}
		say(200, 0, "", out, len(out))
	case http.MethodDelete:
		if _, ok := f.rules[zone][p[len(p)-1]]; !ok {
			say(404, 10001, "not found", nil, 0)
			return
		}
		delete(f.rules[zone], p[len(p)-1])
		say(200, 0, "", map[string]string{"id": p[len(p)-1]}, 0)
	case http.MethodPost:
		var in struct {
			Mode, Notes   string
			Configuration struct{ Target, Value string }
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		for _, v := range f.rules[zone] {
			if strings.HasPrefix(v, in.Configuration.Value+"|") {
				say(400, 10009, "firewallaccessrules.api.duplicate_of_existing", nil, 0)
				return
			}
		}
		f.next++
		id := fmt.Sprintf("rule%d", f.next)
		f.rules[zone][id] = in.Configuration.Value + "|" + in.Notes
		say(200, 0, "", map[string]string{"id": id}, 0)
	}
}

// at lists the addresses a domain refuses.
func (f *fakeCF) at(zone string) map[string]bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]bool{}
	for _, v := range f.rules[zone] {
		a, _, _ := strings.Cut(v, "|")
		out[a] = true
	}
	return out
}

func (f *fakeCF) set(fn func()) { f.mu.Lock(); fn(); f.mu.Unlock() }

func startCF(t *testing.T) *fakeCF {
	f := &fakeCF{zones: map[string]string{"z1": "shop.vn", "z2": "blog.vn", "z3": "a.shop.vn"},
		rules: map[string]map[string]string{}, level: map[string]string{"z1": "medium", "z2": "medium", "z3": "medium"}}
	s := httptest.NewServer(f)
	t.Cleanup(s.Close)
	t.Setenv("VPANEL_CF_API", s.URL)
	return f
}

func TestCloudflarePush(t *testing.T) {
	h := newHarness(t)
	ctx, c, f := context.Background(), h.core, startCF(t)
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "198.51.100.200"}}
	t.Cleanup(func() { nginx.SetBlocked(nil) })
	site := map[string]string{}
	for _, d := range []string{"www.shop.vn", "blog.vn", "x.a.shop.vn", "other.vn"} {
		s, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{d}, Kind: "static"})
		if err != nil {
			t.Fatal(err)
		}
		site[d] = s.Name
	}
	token := strings.Repeat("t", 40)
	for _, bad := range []string{"", "short", "cfk_" + token, strings.Repeat("x", 40), token + "\nX: y"} {
		if _, err := c.cloudflareConnect(ctx, call, &rpc.CloudflareConnectReq{Token: bad}); err == nil {
			t.Errorf("token %q accepted", bad)
		}
	}
	f.set(func() { f.ro = true })
	if _, err := c.cloudflareConnect(ctx, call, &rpc.CloudflareConnectReq{Token: token}); err == nil || !strings.Contains(err.Error(), "Firewall Services") {
		t.Errorf("a token that may only read: %v", err)
	}
	f.set(func() { f.ro = false })
	if len(c.cfConns(ctx)) != 0 {
		t.Fatal("a token that does not work was kept")
	}
	var r *rpc.CloudflareResp
	var err error
	for range 2 { // the second time takes the place of the first
		if r, err = c.cloudflareConnect(ctx, call, &rpc.CloudflareConnectReq{Token: token}); err != nil {
			t.Fatal(err)
		}
	}
	if len(r.Conns) != 1 || len(r.Conns[0].Zones) != 3 || r.Conns[0].Account != "Shop Ltd" {
		t.Fatalf("%+v", r)
	}
	if n := len(f.at("z1")) + len(f.at("z2")) + len(f.at("z3")); n != 0 {
		t.Errorf("the check left %d rules", n)
	}
	var raw string
	_ = c.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", keyCFConns).Scan(&raw)
	if raw == "" || strings.Contains(raw, token) {
		t.Error("the token is stored readable")
	}

	c.traffic.SetClock(c.now)
	see := func(d, ip string, proxied bool) {
		c.traffic.Add(site[d], traffic.Entry{Time: c.now(), IP: ip, Path: "/", Status: 200, Proxied: proxied})
	}
	see("www.shop.vn", "203.0.113.5", true)
	see("blog.vn", "203.0.113.5", true)
	see("x.a.shop.vn", "2001:db8:1:2::9", true)
	see("other.vn", "203.0.113.7", true)
	see("blog.vn", "203.0.113.8", false)
	see("blog.vn", "203.0.113.9", true)
	f.set(func() { f.rules["z2"] = map[string]string{"mine": "203.0.113.9|by hand"} })
	for _, ip := range []string{"203.0.113.5", "2001:db8:1:2::9", "203.0.113.7", "203.0.113.8", "203.0.113.9"} {
		if err := c.manualBan(ctx, call, ip, 1, ""); err != nil {
			t.Fatal(err)
		}
	}
	c.applyBlocked(ctx)
	c.pushCloudflare(ctx)
	want := func(when, zone string, ips ...string) {
		t.Helper()
		got := f.at(zone)
		if len(got) != len(ips) {
			t.Errorf("%s: %s refuses %v, want %v", when, zone, got, ips)
		}
		for _, ip := range ips {
			if !got[ip] {
				t.Errorf("%s: %s does not refuse %s: %v", when, zone, ip, got)
			}
		}
	}
	want("banned", "z1", "203.0.113.5")
	want("banned", "z2", "203.0.113.5", "203.0.113.9")
	want("banned", "z3", "2001:db8:1:2::/64")
	r, _ = c.cloudflareGet(ctx, call, &rpc.Empty{})
	if r.Blocked != 2 || r.Conns[0].Rules != 3 || len(r.Missing) != 1 || r.Missing[0] != "other.vn" || r.Conns[0].Error != "" {
		t.Errorf("%+v", r)
	}
	// The page says which addresses these are, and where.
	list := func(q string, limit, offset int) *rpc.CloudflareBlockedResp {
		t.Helper()
		l, err := c.cloudflareBlocked(ctx, call, &rpc.BansReq{Query: q, Limit: limit, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	l := list("", 0, 0)
	if l.All != r.Blocked || l.Total != 2 || len(l.Items) != 2 {
		t.Fatalf("%+v", l)
	}
	if b := list("113.5", 0, 0); b.Total != 1 || b.All != 2 || b.Items[0].IP != "203.0.113.5" || b.Items[0].Reason == "" ||
		strings.Join(b.Items[0].Domains, " ") != "blog.vn shop.vn" || b.Items[0].Until <= c.now().Unix() || b.Items[0].Since != c.now().Unix() {
		t.Errorf("%+v", b)
	}
	if b := list("", 1, 1); b.Total != 2 || len(b.Items) != 1 || b.Items[0].IP != l.Items[1].IP {
		t.Errorf("second page: %+v", b)
	}
	if _, err := c.cloudflareBlocked(ctx, call, &rpc.BansReq{Query: "%"}); err == nil {
		t.Error("a wildcard was accepted")
	}
	bans, err := c.firewallBans(ctx, call, &rpc.BansReq{})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bans.Items { // .9 is refused there by the administrator's own rule
		if want := b.IP == "203.0.113.5" || b.IP == "2001:db8:1:2::/64"; b.AtCloudflare != want {
			t.Errorf("%s at Cloudflare: %v", b.IP, b.AtCloudflare)
		}
	}
	before := f.calls
	c.pushCloudflare(ctx)
	if f.calls != before {
		t.Errorf("%d calls with nothing to do", f.calls-before)
	}

	// Cloudflare is down, then says to wait: nothing is lost.
	f.set(func() { f.fail = 429 })
	for _, ip := range []string{"203.0.113.5", "203.0.113.9"} {
		if _, err := c.firewallUnban(ctx, call, &rpc.UnbanReq{IP: ip}); err != nil {
			t.Fatal(err)
		}
	}
	c.applyBlocked(ctx)
	c.pushCloudflare(ctx)
	if r, _ = c.cloudflareGet(ctx, call, &rpc.Empty{}); r.Conns[0].Error == "" {
		t.Error("the failure is not shown")
	}
	if b := list("113.5", 0, 0); len(b.Items) != 1 || b.Items[0].Until != 0 {
		t.Errorf("unbanned, still at Cloudflare: %+v", b)
	}
	f.set(func() { f.fail = 0 })
	before = f.calls
	h.now = h.now.Add(6 * time.Minute)
	c.pushCloudflare(ctx)
	if f.calls != before {
		t.Error("asked again before the time Cloudflare gave")
	}
	h.now = h.now.Add(2 * time.Minute)
	c.pushCloudflare(ctx)
	want("unbanned", "z1")
	want("unbanned", "z2", "203.0.113.9") // the administrator's own rule stays
	want("unbanned", "z3", "2001:db8:1:2::/64")

	// A rule this panel lost track of goes; another VPS's does not.
	tag, _ := c.cfTag(ctx)
	f.set(func() {
		f.rules["z1"] = map[string]string{"lost": "192.0.2.1|VPanel " + tag, "other": "192.0.2.2|VPanel ffffffff"}
	})
	h.now = h.now.Add(25 * time.Hour) // the bans are over too
	c.applyBlocked(ctx)
	c.pushCloudflare(ctx)
	want("a day later", "z1", "192.0.2.2")
	want("a day later", "z3")

	// Taking the connection away takes its rules back.
	h.now = h.now.Add(time.Second)
	see("www.shop.vn", "203.0.113.20", true)
	if err := c.manualBan(ctx, call, "203.0.113.20", 1, ""); err != nil {
		t.Fatal(err)
	}
	c.applyBlocked(ctx)
	c.pushCloudflare(ctx)
	want("banned again", "z1", "192.0.2.2", "203.0.113.20")
	if _, err := c.cloudflareRemove(ctx, call, &rpc.CloudflareRemoveReq{ID: c.cfConns(ctx)[0].ID}); err != nil {
		t.Fatal(err)
	}
	c.pushCloudflare(ctx)
	want("removed", "z1", "192.0.2.2")
	if len(c.cfConns(ctx)) != 0 || len(c.atCloudflare(ctx)) != 0 {
		t.Error("something of the connection is left")
	}
}

// A flood of bans is spread over several rounds.
func TestCloudflarePushMany(t *testing.T) {
	h := newHarness(t)
	ctx, c, f := context.Background(), h.core, startCF(t)
	t.Cleanup(func() { nginx.SetBlocked(nil) })
	s, err := c.sitesCreate(ctx, &rpc.Call{}, &rpc.SiteSettings{Domains: []string{"shop.vn"}, Kind: "static"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.cloudflareConnect(ctx, &rpc.Call{}, &rpc.CloudflareConnectReq{Token: strings.Repeat("t", 40)}); err != nil {
		t.Fatal(err)
	}
	c.traffic.SetClock(c.now)
	for i := range 80 {
		ip := fmt.Sprintf("203.0.113.%d", i+1)
		c.traffic.Add(s.Name, traffic.Entry{Time: c.now(), IP: ip, Path: "/", Status: 200, Proxied: true})
		if _, err := c.db.ExecContext(ctx, "INSERT INTO bans(ip, reason, until, count, created_at, soft, addr, scope) VALUES(?, '', ?, 1, 0, 0, ?, 1)",
			ip, c.now().Unix()+3600, ip); err != nil {
			t.Fatal(err)
		}
	}
	c.applyBlocked(ctx)
	c.pushCloudflare(ctx)
	if n := len(f.at("z1")); n == 0 || n > cfPassOps {
		t.Errorf("%d rules in one round", n)
	}
	for range 6 {
		h.now = h.now.Add(15 * time.Second)
		c.pushCloudflare(ctx)
	}
	if n := len(f.at("z1")); n != 80 {
		t.Errorf("%d rules in the end", n)
	}
}
