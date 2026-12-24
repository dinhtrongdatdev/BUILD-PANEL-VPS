package core

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"vpanel/internal/ai"
	"vpanel/internal/goapp"
	"vpanel/internal/health"
	"vpanel/internal/nginx"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

// What the assistant may look at. Each answers from the same functions as
// the panel's pages, only reads, and gives back no more than fits a
// question; every text then goes through the redactor.

const (
	aiResult = 16000 // characters of one answer
	aiLine   = 400   // of a log line
	aiSlow   = 25 * time.Second
)

// aiArgs are the arguments of every tool; which one takes which is in its
// schema.
type aiArgs struct {
	Kind   string   `json:"kind"`
	Name   string   `json:"name"`
	Range  string   `json:"range"`
	Window int      `json:"window"`
	Hours  int      `json:"hours"`
	ID     int64    `json:"id"`
	Source string   `json:"source"`
	Query  string   `json:"query"`
	Errors bool     `json:"errors_only"`
	Level  string   `json:"level"`
	Area   string   `json:"area"`
	Title  string   `json:"title"`
	Detail string   `json:"detail"`
	Steps  []string `json:"steps"`
	Chart  string   `json:"chart"`
}

func aiEnum(what string, vals ...string) map[string]any {
	return map[string]any{"type": "string", "enum": vals, "description": what}
}
func aiStr(what string) map[string]any { return map[string]any{"type": "string", "description": what} }
func aiInt(what string) map[string]any { return map[string]any{"type": "integer", "description": what} }

func aiSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var (
	aiLevels = []string{health.Crit, health.Warn, "info"}
	aiAreas  = []string{"site", "project", "database", "security", "server"}
	aiCharts = []string{"none", "top_ips", "requests", "errors", "response_time", "cpu", "memory", "disk", "slow_queries"}
)

func aiTools(logs bool) []ai.Tool {
	hours := aiInt("How many hours back, 1 to 168. Default 24.")
	t := []ai.Tool{
		{Name: "overview", Description: "The state of the VPS now: failed health checks with the panel's advice, CPU, memory, disks, services that do not run, busiest programs.", Params: aiSchema(map[string]any{})},
		{Name: "apps", Description: "Every website and project with its state, uptime, requests per minute, share of 5xx, response time, CPU and memory. The ones in trouble first.", Params: aiSchema(map[string]any{})},
		{Name: "app", Description: "One website or project in detail: settings, state, last exit, certificate, its numbers over time, incidents and what was changed.", Params: aiSchema(map[string]any{
			"kind": aiEnum("What it is", "site", "project"), "name": aiStr("Its name, or a domain"), "range": aiEnum("Default 24h", "1h", "24h", "7d", "30d")}, "kind", "name")},
		{Name: "traffic", Description: "Who visits. Without a name: every website with its usual level. With a website's name: the addresses, paths and browsers that send the most.", Params: aiSchema(map[string]any{
			"name": aiStr("A website's name or domain; leave out for all"), "window": aiInt("Minutes: 1, 5, 15 or 60. Default 15.")})},
		{Name: "security", Description: "Addresses suspected of attacking websites, who tries passwords on the panel and SSH, the firewall and how many addresses are banned.", Params: aiSchema(map[string]any{})},
		{Name: "database", Description: "MariaDB: databases and sizes, settings, last backups, and the slowest queries with rows read and the index the panel advises.", Params: aiSchema(map[string]any{"hours": hours})},
		{Name: "redis", Description: "Redis: memory and its limit, what is deleted when full, hit rate, and which groups of keys take the most.", Params: aiSchema(map[string]any{})},
		{Name: "incidents", Description: "Problems the panel recorded, newest first. With an id: that one in detail, with what was changed before it and who used the VPS then.", Params: aiSchema(map[string]any{"id": aiInt("The number of one incident; leave out for the list")})},
		{Name: "changes", Description: "What was done in the panel, by whom and when: settings, restarts, bans, updates.", Params: aiSchema(map[string]any{"hours": hours})},
	}
	if logs {
		t = append(t, ai.Tool{Name: "logs", Description: "The newest log lines.", Params: aiSchema(map[string]any{
			"source": aiEnum("Which log. project and site_*: name is the project or website. service: name is nginx, mariadb, redis or php. system: the whole VPS.",
				"project", "site_access", "site_error", "site_php", "site_php_slow", "service", "system"),
			"name":  aiStr("The project, website or service; leave out for system"),
			"query": aiStr("Only lines containing this text"), "errors_only": map[string]any{"type": "boolean", "description": "Only warnings and errors"}}, "source")})
	}
	return append(t, ai.Tool{Name: "report_problem", Description: "Show the administrator one problem as a card. Only after looking at the data that proves it.", Params: aiSchema(map[string]any{
		"level":  aiEnum("crit: something is down or being harmed now. warn: has to be handled soon. info: worth improving.", aiLevels...),
		"area":   aiEnum("Where", aiAreas...),
		"name":   aiStr("The website or project; leave out for the other areas"),
		"title":  aiStr("The problem in a few words, at most 80 characters"),
		"detail": aiStr("What the data shows, with numbers, and the cause if the data proves it. At most 300 characters."),
		"steps":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "What the administrator should do in the panel, 1 to 4 short steps, the most useful first"},
		"chart":  aiEnum("The chart the panel should draw as proof. top_ips needs a website; requests, errors and response_time a website or project; cpu and memory also work for the VPS.", aiCharts...),
	}, "level", "area", "title", "detail", "steps", "chart")})
}

var errAIArgs = errors.New("wrong arguments")

// aiParse reads the arguments of a call against the tool's own schema: a
// name it does not know, a missing or a wrong value is refused.
func aiParse(t ai.Tool, raw string) (aiArgs, error) {
	var a aiArgs
	if strings.TrimSpace(raw) == "" {
		raw = "{}"
	}
	bad := func(s string) (aiArgs, error) { return a, errors.Join(errAIArgs, errors.New(s)) }
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return bad("the arguments are not a JSON object")
	}
	props := t.Params["properties"].(map[string]any)
	for k, v := range m {
		p, ok := props[k].(map[string]any)
		if !ok {
			return bad("unknown argument " + strconv.Quote(validate.Clip(k, 40)))
		}
		if bytes.Equal(v, []byte("null")) {
			delete(m, k)
			continue
		}
		if vals, ok := p["enum"].([]string); ok {
			var s string
			if json.Unmarshal(v, &s) != nil || s != "" && !slices.Contains(vals, s) {
				return bad(k + " must be one of " + strings.Join(vals, ", "))
			}
		}
	}
	req, _ := t.Params["required"].([]string)
	for _, k := range req {
		if v, ok := m[k]; !ok || bytes.Equal(v, []byte(`""`)) {
			return bad("missing argument " + k)
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return a, err
	}
	if err := json.Unmarshal(b, &a); err != nil {
		return bad("an argument has the wrong type")
	}
	if a.Hours == 0 {
		a.Hours = 24
	}
	a.Hours = min(max(a.Hours, 1), 168)
	if a.Window == 0 {
		a.Window = 15
	}
	if a.Range == "" {
		a.Range = "24h"
	}
	a.Name = strings.TrimSpace(a.Name)
	return a, nil
}

// aiLook answers one call of the model. What goes wrong is told to it, so
// that it can ask better.
func (c *Core) aiLook(ctx context.Context, logs bool, red *ai.Redactor, r *aiRun, call ai.Call) string {
	fail := func(s string) string {
		b, _ := json.Marshal(map[string]string{"error": s})
		return string(b)
	}
	tools := aiTools(logs)
	i := slices.IndexFunc(tools, func(t ai.Tool) bool { return t.Name == call.Name })
	if i < 0 {
		return fail("there is no such tool")
	}
	if r.looks++; r.looks > aiLookups {
		return fail("enough has been looked at: answer now")
	}
	a, err := aiParse(tools[i], call.Args)
	if err != nil {
		return fail(strings.ReplaceAll(err.Error(), "\n", ": "))
	}
	lctx, cancel := context.WithTimeout(ctx, aiSlow)
	defer cancel()
	var out any
	if call.Name == "report_problem" {
		out, err = c.aiReport(lctx, red, r, a)
	} else {
		var label string
		out, label, err = c.aiRead(lctx, call.Name, a)
		c.ai.mu.Lock()
		r.msg.Steps = append(r.msg.Steps, rpc.AIStep{Label: label, OK: err == nil})
		c.ai.mu.Unlock()
	}
	if err != nil {
		var e *rpc.Error
		if !errors.As(err, &e) {
			if ctx.Err() == nil {
				c.log.Warn("ai tool failed", "tool", call.Name, "err", err)
			}
			return fail("the panel could not read this")
		}
		return fail(red.Text(e.Message))
	}
	return aiJSON(red, out)
}

// aiJSON writes an answer with every secret taken out of it. Texts are
// looked at one by one: a rule that hides the rest of a line must not eat
// the JSON around it.
func aiJSON(red *ai.Redactor, v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `{"error":"the panel could not read this"}`
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var any1 any
	if err := d.Decode(&any1); err != nil {
		return `{"error":"the panel could not read this"}`
	}
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	_ = e.Encode(aiClean(red, any1))
	s := strings.TrimSpace(buf.String())
	if n := []rune(s); len(n) > aiResult {
		s = string(n[:aiResult]) + "… (cut: too long)"
	}
	return s
}

func aiClean(red *ai.Redactor, v any) any {
	switch v := v.(type) {
	case string:
		return red.Text(v)
	case []any:
		for i := range v {
			v[i] = aiClean(red, v[i])
		}
	case map[string]any:
		for k := range v {
			v[k] = aiClean(red, v[k])
		}
	}
	return v
}

// redactor knows the secrets the panel keeps: the values of the projects'
// variables and the passwords of Redis and the databases.
func (c *Core) redactor(ctx context.Context) *ai.Redactor {
	var known []string
	if all, err := c.allProjects(ctx); err == nil {
		for _, p := range all {
			for _, e := range p.s.Env {
				known = append(known, e.Value)
			}
		}
	}
	if s, err := c.redisSettings(ctx); err == nil {
		known = append(known, s.Password)
	}
	return ai.NewRedactor(known)
}

// ---- reading ----

func (c *Core) aiAt(t int64) string {
	if t <= 0 {
		return ""
	}
	return time.Unix(t, 0).In(c.now().Location()).Format("2006-01-02 15:04")
}

// aiTarget finds a website or project by its name, or by a domain.
func (c *Core) aiTarget(ctx context.Context, kind, name string) (string, error) {
	low := strings.ToLower(name)
	if kind == "project" {
		if _, _, err := c.loadProject(ctx, low); err == nil {
			return low, nil
		}
		return "", rpc.NewError(404, "not_found", "Không có project tên "+validate.Clip(name, 60))
	}
	all, err := c.allSites(ctx)
	if err != nil {
		return "", err
	}
	for _, r := range all {
		if r.s.Name == low || slices.Contains(r.s.Domains, low) {
			return r.s.Name, nil
		}
	}
	return "", rpc.NewError(404, "not_found", "Không có website tên "+validate.Clip(name, 60))
}

func (c *Core) aiRead(ctx context.Context, tool string, a aiArgs) (out any, label string, err error) {
	switch tool {
	case "overview":
		out, err = c.aiOverview(ctx)
		return out, "Tình trạng chung của VPS", err
	case "apps":
		out, err = c.aiApps(ctx)
		return out, "Mọi website và project", err
	case "app":
		label = map[string]string{"site": "Website ", "project": "Project "}[a.Kind] + validate.Clip(a.Name, 60)
		out, err = c.aiApp(ctx, a)
		return out, label, err
	case "traffic":
		label = "Lưu lượng " + strconv.Itoa(a.Window) + " phút"
		if a.Name != "" {
			label += " của " + validate.Clip(a.Name, 60)
		}
		out, err = c.aiTraffic(ctx, a)
		return out, label, err
	case "security":
		out, err = c.aiSecurity(ctx)
		return out, "IP nghi tấn công và tường lửa", err
	case "database":
		out, err = c.aiDatabase(ctx, a)
		return out, "MariaDB và truy vấn chậm", err
	case "redis":
		out, err = c.aiRedis(ctx)
		return out, "Redis", err
	case "incidents":
		label = "Các sự cố đã ghi"
		if a.ID != 0 {
			label = "Sự cố số " + strconv.FormatInt(a.ID, 10)
		}
		out, err = c.aiIncidents(ctx, a)
		return out, label, err
	case "changes":
		out, err = c.aiChanges(ctx, a)
		return out, "Thao tác trên panel trong " + strconv.Itoa(a.Hours) + " giờ", err
	case "logs":
		label = map[string]string{"project": "Nhật ký project ", "site_access": "Nhật ký truy cập ", "site_error": "Nhật ký lỗi ", "site_php": "Lỗi PHP của ",
			"site_php_slow": "PHP chạy chậm của ", "service": "Nhật ký ", "system": "Nhật ký hệ thống"}[a.Source]
		if a.Source != "system" {
			label += validate.Clip(a.Name, 60)
		}
		out, err = c.aiLogs(ctx, a)
		return out, label, err
	}
	return nil, tool, errors.New("unknown tool")
}

func (c *Core) aiOverview(ctx context.Context) (any, error) {
	h, err := c.healthStatus(ctx, nil, nil)
	if err != nil {
		return nil, err
	}
	bad, ok := []map[string]any{}, 0
	for _, k := range h.Checks {
		if k.Level != health.Crit && k.Level != health.Warn {
			ok++
			continue
		}
		bad = append(bad, map[string]any{"level": k.Level, "where": k.Where, "problem": k.Title, "value": k.Value, "detail": k.Detail,
			"advice": k.Hint, "since": c.aiAt(k.Since), "incident": k.Incident, "ignored_by_admin": k.Ignored})
	}
	o := c.sampler.Overview(c.services(ctx))
	down := []string{}
	for _, s := range o.Services {
		if s.State != "active" {
			down = append(down, s.Name+": "+s.State)
		}
	}
	return map[string]any{"now": c.aiAt(c.now().Unix()), "problems": bad, "checks_ok": ok, "cores": o.Host.Cores, "uptime_hours": o.UptimeSec / 3600,
		"cpu": o.CPU, "memory": o.Mem, "disks": o.Disks, "services_not_running": down, "busiest_programs": o.Procs[:min(len(o.Procs), 8)]}, nil
}

func (c *Core) aiApps(ctx context.Context) (any, error) {
	items, err := c.boardItems(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(items, func(a, b rpc.BoardItem) int {
		if x, y := a.Problem == "", b.Problem == ""; x != y {
			if x {
				return 1
			}
			return -1
		}
		return cmp.Compare(b.Req, a.Req)
	})
	const most = 60
	list := []map[string]any{}
	for _, it := range items[:min(len(items), most)] {
		m := map[string]any{"kind": it.Kind, "name": it.Name, "title": it.Title, "type": it.Type, "state": it.State, "uptime_30d_pct": it.Up,
			"requests_per_min": it.Req, "errors_5xx_pct": it.Err, "response_ms": it.MS, "cpu_pct_of_a_core": it.CPU, "memory_mb": it.MemMB}
		if it.Problem != "" {
			m["problem"] = it.Problem
		}
		if it.Project != "" {
			m["project"] = it.Project
		}
		if it.MemMax > 0 {
			m["memory_limit_mb"] = it.MemMax
		}
		if it.Maint > 0 {
			m["maintenance_until"] = c.aiAt(it.Maint)
		}
		list = append(list, m)
	}
	return map[string]any{"total": len(items), "apps": list}, nil
}

// aiThin makes a line of at most n points, each the mean of those it stands
// for.
func aiThin(v []*float64, n int) []*float64 {
	if len(v) <= n {
		return v
	}
	out := make([]*float64, n)
	for i := range out {
		sum, k := 0.0, 0
		for _, p := range v[i*len(v)/n : (i+1)*len(v)/n] {
			if p != nil {
				sum, k = sum+*p, k+1
			}
		}
		if k > 0 {
			out[i] = r1(sum / float64(k))
		}
	}
	return out
}

func (c *Core) aiSeries(s rpc.WatchSeries) map[string]any {
	const n = 24
	if len(s.T) == 0 {
		return nil
	}
	return map[string]any{"from": c.aiAt(s.T[0]), "to": c.aiAt(s.T[len(s.T)-1]), "points": min(len(s.T), n), "requests_per_min": aiThin(s.Req, n), "errors_5xx_pct": aiThin(s.Err5, n),
		"errors_4xx_pct": aiThin(s.Err4, n), "response_ms": aiThin(s.MS, n), "cpu_pct_of_a_core": aiThin(s.CPU, n), "memory_mb": aiThin(s.Mem, n)}
}

func (c *Core) aiEvents(list []rpc.BoardEvent) []map[string]any {
	out := []map[string]any{}
	for _, e := range list[:min(len(list), 20)] {
		out = append(out, map[string]any{"time": c.aiAt(e.T), "what": e.Action, "target": e.Target, "detail": e.Detail, "by": e.Actor})
	}
	return out
}

func (c *Core) aiIncidentRows(list []rpc.Incident, n int) []map[string]any {
	out := []map[string]any{}
	for _, i := range list[:min(len(list), n)] {
		out = append(out, map[string]any{"id": i.ID, "level": i.Level, "where": i.Where, "problem": i.Title, "value": i.Value, "began": c.aiAt(i.Started), "ended": c.aiAt(i.Ended)})
	}
	return out
}

func (c *Core) aiApp(ctx context.Context, a aiArgs) (any, error) {
	name, err := c.aiTarget(ctx, a.Kind, a.Name)
	if err != nil {
		return nil, err
	}
	w, err := c.watchItem(ctx, nil, &rpc.WatchItemReq{Kind: a.Kind, Name: name, Range: a.Range})
	if err != nil {
		return nil, err
	}
	out := map[string]any{"kind": a.Kind, "name": name, "state": w.Item.State, "problem": w.Item.Problem, "uptime": w.Uptime,
		"over_time": c.aiSeries(w.WatchSeries), "incidents": c.aiIncidentRows(w.Incidents, 10), "changes": c.aiEvents(w.Events)}
	if a.Kind == "project" {
		p, err := c.projectsGet(ctx, nil, &rpc.ProjectNameReq{Name: name})
		if err != nil {
			return nil, err
		}
		env := []string{}
		for _, e := range p.Env {
			env = append(env, e.Key)
		}
		s := p.Status
		out["settings"] = map[string]any{"runtime": cmp.Or(p.Runtime, "go"), "version": cmp.Or(p.Python, p.Node), "port": p.Port, "memory_limit_mb": p.MemoryMaxMB,
			"cpu_limit_pct": p.CPUQuotaPct, "copies": len(goapp.Copies(p.ProjectSettings)), "sandbox": p.Sandbox, "variables_set": env}
		out["running"] = map[string]any{"state": s.State, "since": c.aiAt(s.Since), "restarts": s.Restarts, "memory_mb": s.MemoryMB, "last_exit": s.LastExit,
			"listening_on_its_port": s.Listening, "port_used_by_another": s.PortBusy, "cannot_start_because": s.ExecProblem}
		return out, nil
	}
	s, err := c.sitesGet(ctx, nil, &rpc.SiteNameReq{Name: name})
	if err != nil {
		return nil, err
	}
	set := map[string]any{"type": s.Kind, "domains": s.Domains[:min(len(s.Domains), 10)], "project": s.Project, "upload_limit_mb": s.MaxBodyMB, "timeout_sec": s.TimeoutSec,
		"rate_limit_per_sec": s.RateLimit.Rate, "cloudflare_only": s.CloudflareOnly, "paused_since": c.aiAt(s.PausedAt),
		"certificate": map[string]any{"kind": s.Cert.Mode, "until": c.aiAt(s.Cert.NotAfter), "last_error": s.Cert.LastError}}
	if s.Kind == nginx.KindPHP {
		set["php"] = map[string]any{"version": s.PHP, "page_cache": s.FastCGICache, "state": s.PHPState}
	}
	out["settings"] = set
	return out, nil
}

func (c *Core) aiTraffic(ctx context.Context, a aiArgs) (any, error) {
	row := func(t rpc.TrafficSite) map[string]any {
		return map[string]any{"name": t.Name, "domain": t.Domain, "requests": t.Req, "s4xx": t.S4, "s5xx": t.S5, "refused_by_rate_limit": t.S429, "refused_banned": t.Blocked,
			"response_ms": t.AvgMs, "addresses": t.IPs, "top_address": t.TopIP, "top_address_requests": t.TopIPReq, "last_minute": t.Now,
			"usual_per_min": t.Usual, "usual_busiest_visitor_per_min": t.UsualIP, "through_cloudflare": t.Proxied, "auto_ban": t.Auto, "rate_limit_per_sec": t.Rate}
	}
	const note = "usual -1 = still learning"
	if a.Name == "" {
		r, err := c.trafficSummary(ctx, nil, &rpc.TrafficReq{Window: a.Window})
		if err != nil {
			return nil, err
		}
		list := []map[string]any{}
		for _, t := range r.Sites[:min(len(r.Sites), 30)] {
			list = append(list, row(t))
		}
		return map[string]any{"minutes": r.Window, "sites": list, "total_sites": len(r.Sites), "note": note}, nil
	}
	name, err := c.aiTarget(ctx, "site", a.Name)
	if err != nil {
		return nil, err
	}
	d, err := c.trafficSite(ctx, nil, &rpc.TrafficReq{Window: a.Window, Name: name})
	if err != nil {
		return nil, err
	}
	top := func(l []rpc.TrafficCount, n int) []map[string]any {
		out := []map[string]any{}
		for _, v := range l[:min(len(l), n)] {
			m := map[string]any{"value": validate.Clip(v.Value, 200), "requests": v.N}
			if v.Banned {
				m["banned"] = true
			}
			out = append(out, m)
		}
		return out
	}
	return map[string]any{"minutes": d.Window, "site": row(d.TrafficSite), "addresses": top(d.IPList, 15), "paths": top(d.Paths, 15), "browsers": top(d.UAs, 8), "note": note}, nil
}

func (c *Core) aiSecurity(ctx context.Context) (any, error) {
	s, err := c.trafficSuspects(ctx, nil, &rpc.TrafficSuspectsReq{Limit: 20})
	if err != nil {
		return nil, err
	}
	sus := []map[string]any{}
	for _, x := range s.Items {
		sus = append(sus, map[string]any{"ip": x.IP, "site": x.Domain, "more_sites": x.MoreSites, "peak_per_min": x.Peak, "usual_limit_per_min": x.IPLimit, "why": x.Reason,
			"first": c.aiAt(x.First), "last": c.aiAt(x.Last), "banned": x.Banned, "through_cloudflare": x.Proxied})
	}
	out := map[string]any{"suspects_total": s.Total, "suspects": sus}
	if r, err := c.attackers(ctx, nil, &rpc.AttackersReq{Hours: 24, Limit: 10}); err == nil {
		l := []map[string]any{}
		for _, x := range r.Items {
			l = append(l, map[string]any{"ip": x.IP, "wrong_panel_logins": x.Panel, "wrong_ssh_logins": x.SSH, "probes": x.Probes, "last": c.aiAt(x.LastSeen), "banned": x.Banned, "is_the_admin": x.Admin})
		}
		out["login_attackers_24h"], out["login_attackers_total"] = l, r.Total
	}
	f, err := c.firewallStatus(ctx, nil, nil)
	if err != nil {
		return nil, err
	}
	out["firewall_on"], out["ssh_ports"], out["banned_now"] = f.Active, f.SSHPorts, len(f.Bans)
	return out, nil
}

func (c *Core) aiDatabase(ctx context.Context, a aiArgs) (any, error) {
	st, err := c.mariaStatus(ctx, nil, nil)
	if err != nil {
		return nil, err
	}
	if !st.Installed {
		return map[string]any{"installed": false}, nil
	}
	last := map[string]int64{}
	for _, b := range c.maria.Backups() {
		last[b.Database] = max(last[b.Database], b.Time)
	}
	dbs := []map[string]any{}
	for _, d := range st.Databases[:min(len(st.Databases), 40)] {
		dbs = append(dbs, map[string]any{"name": d.Name, "mb": d.Bytes >> 20, "tables": d.Tables, "last_backup": c.aiAt(last[d.Name])})
	}
	out := map[string]any{"installed": true, "running": st.Running, "version": st.Version, "settings": st.Tuning, "databases": dbs}
	s, err := c.mariaSlow(ctx, nil, &rpc.MariaDBSlowReq{Hours: a.Hours})
	if err != nil {
		return out, nil // the rest still helps
	}
	var all float64
	for _, q := range s.Queries {
		all += q.TotalSec
	}
	qs := []map[string]any{}
	for _, q := range s.Queries[:min(len(s.Queries), 12)] {
		m := map[string]any{"database": q.Database, "query": validate.Clip(q.Text, 500), "times": q.Count, "avg_ms": math.Round(q.AvgMs), "max_ms": math.Round(q.MaxMs),
			"total_sec": math.Round(q.TotalSec), "rows_read": math.Round(q.Examined), "rows_returned": math.Round(q.Sent), "reads_whole_table": q.FullScan, "table": q.Table, "table_rows": q.TableRows, "last": c.aiAt(q.Last)}
		if all > 0 {
			m["share_of_slow_time_pct"] = math.Round(100 * q.TotalSec / all)
		}
		if len(q.Columns) > 0 {
			m["advised_index_on"] = q.Columns
		}
		if q.Note != "" {
			m["note"] = q.Note
		}
		qs = append(qs, m)
	}
	out["slow_queries"], out["slow_log_on"], out["slow_from_ms"], out["hours"] = qs, s.On, s.LimitMs, a.Hours
	return out, nil
}

func (c *Core) aiRedis(ctx context.Context) (any, error) {
	st, err := c.redisStatus(ctx, nil, nil)
	if err != nil {
		return nil, err
	}
	if !st.Installed {
		return map[string]any{"installed": false}, nil
	}
	out := map[string]any{"installed": true, "running": st.Running, "version": st.Version, "memory_mb": st.UsedMemoryMB, "memory_limit_mb": st.MaxMemoryMB,
		"when_full": st.Policy, "keys": st.Keys, "needs_password": st.PasswordEnabled}
	o, err := c.redisOverview(ctx, nil, nil)
	if err != nil {
		return out, nil
	}
	g := []map[string]any{}
	for _, x := range o.Groups[:min(len(o.Groups), 15)] {
		g = append(g, map[string]any{"prefix": x.Prefix, "keys": x.Keys, "mb": math.Round(float64(x.Bytes)/(1<<20)*10) / 10, "project": x.Project, "site": x.Site})
	}
	out["groups"], out["hits"], out["misses"], out["evicted"], out["clients"] = g, o.Hits, o.Misses, o.Evicted, o.Clients
	return out, nil
}

func (c *Core) aiIncidents(ctx context.Context, a aiArgs) (any, error) {
	if a.ID == 0 {
		r, err := c.healthIncidents(ctx, nil, &rpc.IncidentsReq{Limit: 40})
		if err != nil {
			return nil, err
		}
		return map[string]any{"incidents": c.aiIncidentRows(r.Incidents, 40)}, nil
	}
	d, err := c.incident(ctx, nil, &rpc.IncidentReq{ID: a.ID})
	if err != nil {
		return nil, err
	}
	use := []map[string]any{}
	for _, u := range d.Usage.Items[:min(len(d.Usage.Items), 8)] {
		use = append(use, map[string]any{"kind": u.Kind, "name": u.Title, "requests_per_min": u.Req, "errors_pct": u.Err, "cpu_pct_of_a_core": u.CPU, "memory_mb": u.MemMB})
	}
	return map[string]any{"incident": c.aiIncidentRows([]rpc.Incident{d.Incident}, 1)[0], "detail": d.Detail, "advice": d.Hint, "kind": d.Kind, "name": d.Name,
		"sites_touched": d.Sites[:min(len(d.Sites), 10)], "project": d.Project, "failed_requests": d.BadReq, "same_problem_in_30_days_before": d.Again,
		"changes_before_it": c.aiEvents(d.Changes), "events": c.aiEvents(d.Events), "over_time": c.aiSeries(d.Series), "who_used_the_vps": use}, nil
}

func (c *Core) aiChanges(ctx context.Context, a aiArgs) (any, error) {
	r, err := c.auditList(ctx, nil, &rpc.ListReq{Limit: 100})
	if err != nil {
		return nil, err
	}
	since := c.now().Add(-time.Duration(a.Hours) * time.Hour).Unix()
	l := []map[string]any{}
	for _, e := range r.Items {
		if e.Time >= since {
			l = append(l, map[string]any{"time": c.aiAt(e.Time), "by": e.Actor, "what": e.Action, "target": e.Target, "detail": validate.Clip(e.Detail, 200), "ok": e.OK})
		}
	}
	return map[string]any{"hours": a.Hours, "changes": l}, nil
}

func (c *Core) aiLogs(ctx context.Context, a aiArgs) (any, error) {
	const read, keep = 500, 70
	var list []rpc.LogEntry
	switch a.Source {
	case "project":
		name, err := c.aiTarget(ctx, "project", a.Name)
		if err != nil {
			return nil, err
		}
		r, err := c.projectsLogs(ctx, nil, &rpc.ProjectLogsReq{Name: name, Lines: read})
		if err != nil {
			return nil, err
		}
		list = r.Entries
	case "service":
		if !knownService(a.Name) {
			return nil, rpc.Invalid("name must be nginx, mariadb, redis or php")
		}
		r, err := c.serviceLogs(ctx, nil, &rpc.ServiceLogsReq{Name: a.Name, Lines: read})
		if err != nil {
			return nil, err
		}
		list = r.Entries
	case "system":
		req := &rpc.SystemLogsReq{Lines: read}
		if a.Errors {
			req.Priority = "4"
		}
		r, err := c.logsSystem(ctx, nil, req)
		if err != nil {
			return nil, err
		}
		for _, e := range r.Entries {
			list = append(list, rpc.LogEntry{Time: e.Time, Priority: e.Priority, Message: e.Ident + ": " + e.Message})
		}
	default:
		name, err := c.aiTarget(ctx, "site", a.Name)
		if err != nil {
			return nil, err
		}
		src := map[string]string{"site_access": "access", "site_error": "error", "site_php": "php", "site_php_slow": "slow"}[a.Source]
		r, err := c.sitesLogs(ctx, nil, &rpc.SiteLogsReq{Name: name, Source: src, Lines: read})
		if err != nil {
			return nil, err
		}
		list = r.Entries
	}
	q := strings.ToLower(a.Query)
	out, size := []string{}, 0
	for i := len(list) - 1; i >= 0 && len(out) < keep && size < aiResult*3/4; i-- {
		e := list[i]
		if a.Errors && e.Priority > 4 || q != "" && !strings.Contains(strings.ToLower(e.Message), q) {
			continue
		}
		l := validate.Clip(e.Message, aiLine)
		if e.Time > 0 {
			l = time.UnixMilli(e.Time).In(c.now().Location()).Format("01-02 15:04:05 ") + l
		}
		out, size = append(out, l), size+len(l)
	}
	slices.Reverse(out)
	return map[string]any{"lines_searched": len(list), "lines": out}, nil
}

// ---- telling ----

// aiReport takes a problem the model points at. Its words are cleaned and
// cut to size; where it is has to exist, and the chart is drawn from what
// the panel measured, not from what the model says.
func (c *Core) aiReport(ctx context.Context, red *ai.Redactor, r *aiRun, a aiArgs) (any, error) {
	word := func(s string, n int) string { return validate.Clip(strings.Join(strings.Fields(red.Text(s)), " "), n) }
	f := rpc.AIFinding{Level: a.Level, Area: a.Area, Title: word(a.Title, 120), Detail: word(a.Detail, 600), Steps: []string{}}
	for _, s := range a.Steps[:min(len(a.Steps), 5)] {
		if s = word(s, 300); s != "" {
			f.Steps = append(f.Steps, s)
		}
	}
	if f.Title == "" || f.Detail == "" || len(f.Steps) == 0 {
		return nil, rpc.Invalid("title, detail and steps must not be empty")
	}
	c.ai.mu.Lock()
	seen, many := len(r.msg.Steps), len(r.msg.Findings)
	c.ai.mu.Unlock()
	if seen == 0 {
		return nil, rpc.Invalid("look at the data first")
	}
	if many >= aiFindings {
		return nil, rpc.Invalid("enough problems: put the rest in the answer")
	}
	switch a.Area {
	case "site", "project":
		name, err := c.aiTarget(ctx, a.Area, a.Name)
		if err != nil {
			return nil, err
		}
		f.Label = name
		if a.Area == "site" {
			if s, err := c.loadSite(ctx, name); err == nil {
				f.Label = domainOf(s.s)
			}
		}
		f.Name, f.Link = name, "/"+map[string]string{"site": "websites", "project": "projects"}[a.Area]+"/"+name
		if a.Chart == "top_ips" && a.Area == "site" {
			f.Link = "/health/traffic?site=" + name
		}
	case "database":
		f.Link = "/database"
		if a.Chart == "slow_queries" {
			f.Link = "/apps/mariadb?tab=slow"
		}
	case "security":
		f.Link = "/health/suspects"
	default:
		f.Link = "/health"
	}
	// top_ips may prove an attack told under "security".
	site := a.Name
	if a.Area == "site" {
		site = f.Name
	}
	ch, err := c.aiChart(ctx, a.Area, f.Name, site, a.Chart)
	if err != nil {
		c.log.Warn("ai chart failed", "chart", a.Chart, "err", err)
	}
	f.Chart = ch
	c.ai.mu.Lock()
	defer c.ai.mu.Unlock()
	if slices.ContainsFunc(r.msg.Findings, func(o rpc.AIFinding) bool { return o.Area == f.Area && o.Name == f.Name && o.Title == f.Title }) {
		return nil, rpc.Invalid("already reported")
	}
	r.msg.Findings = append(r.msg.Findings, f)
	return map[string]any{"ok": true}, nil
}

// aiChart draws what was measured; nil when there is nothing to draw.
func (c *Core) aiChart(ctx context.Context, area, name, site, kind string) (*rpc.AIChart, error) {
	switch kind {
	case "", "none":
		return nil, nil
	case "top_ips":
		site, err := c.aiTarget(ctx, "site", site)
		if err != nil {
			return nil, nil
		}
		d, err := c.trafficSite(ctx, nil, &rpc.TrafficReq{Window: 15, Name: site})
		if err != nil || len(d.IPList) == 0 {
			return nil, err
		}
		ch := &rpc.AIChart{Title: "IP gửi nhiều nhất, 15 phút qua", Unit: " request"}
		for _, v := range d.IPList[:min(len(d.IPList), 5)] {
			ch.Rows = append(ch.Rows, rpc.AIRow{Label: v.Value, Value: float64(v.N)})
		}
		return ch, nil
	case "slow_queries":
		s, err := c.mariaSlow(ctx, nil, &rpc.MariaDBSlowReq{Hours: 24})
		if err != nil || len(s.Queries) == 0 {
			return nil, nil // MariaDB is not here, or does not answer
		}
		ch := &rpc.AIChart{Title: "Tổng thời gian của truy vấn chậm, 24 giờ", Unit: " giây"}
		for _, q := range s.Queries[:min(len(s.Queries), 5)] {
			ch.Rows = append(ch.Rows, rpc.AIRow{Label: strings.TrimPrefix(q.Database+"."+cmp.Or(q.Table, "?"), "."), Value: math.Round(q.TotalSec*10) / 10})
		}
		return ch, nil
	}
	if name == "" {
		b, err := c.board(ctx, nil, &rpc.BoardReq{Range: "24h"})
		if err != nil {
			return nil, err
		}
		switch kind {
		case "requests":
			return aiLineOf("Request mỗi phút của cả VPS, 24 giờ", "", b.T, b.Req), nil
		case "errors":
			return aiLineOf("Tỉ lệ lỗi 5xx của cả VPS, 24 giờ", "%", b.T, b.Err), nil
		case "response_time":
			return aiLineOf("Thời gian phản hồi, 24 giờ", " ms", b.T, b.MS), nil
		case "cpu":
			return aiLineOf("CPU của VPS, 24 giờ", "%", b.T, b.CPU), nil
		case "memory":
			return aiLineOf("RAM của VPS, 24 giờ", "%", b.T, b.Mem), nil
		case "disk":
			return aiLineOf("Đĩa đã dùng, 24 giờ", "%", b.T, b.Disk), nil
		}
		return nil, nil
	}
	w, err := c.watchItem(ctx, nil, &rpc.WatchItemReq{Kind: area, Name: name, Range: "24h"})
	if err != nil {
		return nil, err
	}
	switch kind {
	case "requests":
		return aiLineOf("Request mỗi phút, 24 giờ", "", w.T, w.Req), nil
	case "errors":
		return aiLineOf("Tỉ lệ lỗi 5xx, 24 giờ", "%", w.T, w.Err5), nil
	case "response_time":
		return aiLineOf("Thời gian phản hồi, 24 giờ", " ms", w.T, w.MS), nil
	case "cpu":
		return aiLineOf("CPU đã dùng, 24 giờ (100% là một nhân)", "%", w.T, w.CPU), nil
	case "memory":
		return aiLineOf("RAM đã dùng, 24 giờ", " MB", w.T, w.Mem), nil
	}
	return nil, nil
}

func aiLineOf(title, unit string, t []int64, v []*float64) *rpc.AIChart {
	n := 0
	for _, p := range v {
		if p != nil {
			n++
		}
	}
	if n < 2 || len(t) != len(v) {
		return nil
	}
	return &rpc.AIChart{Title: title, Unit: unit, T: t, V: v}
}
