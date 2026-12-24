package core

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"vpanel/internal/goapp"
	"vpanel/internal/health"
	"vpanel/internal/rpc"
	"vpanel/internal/sysinfo"
	"vpanel/internal/validate"
)

// The administrator's own thresholds ("website A answers slower than two
// seconds"), the hours to keep quiet, what is under maintenance and the
// reports. The thresholds become checks like any other, so incidents, the
// overview, ignoring and the alerts know them by themselves.

const (
	keyPlan      = "alerts.plan"
	maxRules     = 100
	maxMaint     = 50
	maxMaintDays = 30
	ruleTimed    = 3 // answers needed to tell an average
	ruleAnswers  = 5 // to tell a share
)

var (
	reRuleID = regexp.MustCompile(`^[0-9a-f]{8}$`)
	reClock  = regexp.MustCompile(`^(?:[01][0-9]|2[0-3]):[0-5][0-9]$`)
)

func (c *Core) loadPlan(ctx context.Context) rpc.AlertPlan {
	p := rpc.AlertPlan{Quiet: rpc.QuietHours{From: "23:00", To: "06:00"}, Weekday: 1, Hour: 8}
	_, _ = c.db.SettingJSON(ctx, keyPlan, &p)
	if p.Rules == nil {
		p.Rules = []rpc.AlertRule{}
	}
	now := c.now().Unix()
	p.Maintenance = slices.DeleteFunc(append([]rpc.Maintenance{}, p.Maintenance...), func(m rpc.Maintenance) bool { return m.Until <= now })
	return p
}

func (c *Core) planView(ctx context.Context, p rpc.AlertPlan) *rpc.AlertPlan {
	now := c.now()
	p.Now, p.Clock = now.Unix(), now.Format("15:04")
	zone, off := now.Zone()
	if zone == "" || zone[0] == '+' || zone[0] == '-' || len(zone) > 5 {
		zone = fmt.Sprintf("UTC%+d", off/3600)
		if m := off % 3600 / 60; m != 0 {
			zone += fmt.Sprintf(":%02d", max(m, -m))
		}
	}
	p.Zone = zone
	p.Channels = []string{}
	a := c.loadAlerts(ctx)
	if a.TelegramOn {
		p.Channels = append(p.Channels, "telegram")
	}
	if a.EmailOn {
		p.Channels = append(p.Channels, "email")
	}
	return &p
}

func (c *Core) planGet(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.AlertPlan, error) {
	return c.planView(ctx, c.loadPlan(ctx)), nil
}

// ruleLimits: the smallest and largest Value of a metric.
var ruleLimits = map[string]map[string][2]float64{
	"site":    {"ms": {50, 600_000}, "err": {0.1, 100}, "req": {1, 10_000_000}, "none": {0, 0}},
	"project": {"cpu": {1, 25_600}, "mem": {1, 100}},
	"vps":     {"cpu": {1, 100}, "mem": {1, 100}, "disk": {1, 100}},
}

func (c *Core) checkRule(r *rpc.AlertRule, sites, projects map[string]bool) error {
	kind, name, one := strings.Cut(r.Scope, ":")
	switch {
	case r.Scope == "sites" || r.Scope == "projects":
		kind = strings.TrimSuffix(kind, "s")
	case r.Scope == "vps":
	case kind == "site" && one && sites[name], kind == "project" && one && projects[name]:
	default:
		return rpc.Invalid("Website hoặc project của ngưỡng không còn: hãy chọn lại")
	}
	lim, ok := ruleLimits[kind][r.Metric]
	if !ok {
		return rpc.Invalid("Ngưỡng này không đo được cho mục đã chọn")
	}
	if r.Metric == "none" {
		r.Value = 0
	}
	if math.IsNaN(r.Value) || r.Value < lim[0] || r.Value > lim[1] {
		return rpc.Invalid(fmt.Sprintf("Ngưỡng phải từ %s đến %s", viNum(lim[0]), viNum(lim[1])))
	}
	r.Value = math.Round(r.Value*10) / 10
	if r.Metric == "disk" {
		r.Minutes = 1
	}
	if r.Minutes < 1 || r.Minutes > 60 {
		return rpc.Invalid("Thời gian theo dõi phải từ 1 đến 60 phút")
	}
	if r.Level != health.Crit {
		r.Level = health.Warn
	}
	if r.Channel != "telegram" && r.Channel != "email" {
		r.Channel = ""
	}
	if !reRuleID.MatchString(r.ID) {
		r.ID = randHex(4)
	}
	return nil
}

func (c *Core) planSet(ctx context.Context, call *rpc.Call, req *rpc.AlertPlan) (*rpc.AlertPlan, error) {
	sites, err := c.allSites(ctx)
	if err != nil {
		return nil, err
	}
	projects, err := c.allProjects(ctx)
	if err != nil {
		return nil, err
	}
	isSite, isProject := map[string]bool{}, map[string]bool{}
	for _, r := range sites {
		isSite[r.s.Name] = true
	}
	for _, p := range projects {
		isProject[p.s.Name] = true
	}
	if len(req.Rules) > maxRules {
		return nil, rpc.Invalid("Tối đa " + strconv.Itoa(maxRules) + " ngưỡng")
	}
	if len(req.Maintenance) > maxMaint {
		return nil, rpc.Invalid("Tối đa " + strconv.Itoa(maxMaint) + " mục bảo trì")
	}
	now := c.now()
	p := rpc.AlertPlan{Rules: []rpc.AlertRule{}, Quiet: req.Quiet, Daily: req.Daily, Weekly: req.Weekly, Weekday: req.Weekday, Hour: req.Hour}
	ids := map[string]bool{}
	for _, r := range req.Rules {
		if err := c.checkRule(&r, isSite, isProject); err != nil {
			return nil, err
		}
		if ids[r.ID] {
			r.ID = randHex(4)
		}
		ids[r.ID] = true
		p.Rules = append(p.Rules, r)
	}
	if !reClock.MatchString(p.Quiet.From) || !reClock.MatchString(p.Quiet.To) {
		return nil, rpc.Invalid("Giờ yên lặng phải có dạng 23:00")
	}
	if p.Quiet.On && p.Quiet.From == p.Quiet.To {
		return nil, rpc.Invalid("Giờ bắt đầu và kết thúc yên lặng phải khác nhau")
	}
	if p.Weekday < 0 || p.Weekday > 6 || p.Hour < 0 || p.Hour > 23 {
		return nil, rpc.Invalid("Giờ gửi báo cáo không hợp lệ")
	}
	for _, m := range req.Maintenance {
		if m.Until <= now.Unix() {
			continue // over
		}
		if m.From <= 0 {
			m.From = now.Unix()
		}
		if m.Until <= m.From || m.Until-m.From > maxMaintDays*86400 || m.From > now.Unix()+365*86400 {
			return nil, rpc.Invalid("Bảo trì phải kết thúc sau khi bắt đầu, dài nhất " + strconv.Itoa(maxMaintDays) + " ngày")
		}
		if m.Targets == nil {
			m.Targets = []string{}
		}
		for _, t := range m.Targets {
			kind, name, _ := strings.Cut(t, ":")
			if !(kind == "site" && isSite[name] || kind == "project" && isProject[name]) {
				return nil, rpc.Invalid("Website hoặc project của mục bảo trì không còn: hãy chọn lại")
			}
		}
		if m.Note = strings.TrimSpace(m.Note); m.Note != "" && !validate.Printable(m.Note, 200) {
			return nil, rpc.Invalid("Ghi chú tối đa 200 ký tự, trên một dòng")
		}
		if !reRuleID.MatchString(m.ID) {
			m.ID = randHex(4)
		}
		p.Maintenance = append(p.Maintenance, m)
	}

	c.planMu.Lock()
	defer c.planMu.Unlock()
	old := c.loadPlan(ctx)
	if err := c.db.SetSettingJSON(ctx, keyPlan, p); err != nil {
		return nil, err
	}
	// A report that is new, or has another time, begins with the next one.
	moved := old.Hour != p.Hour
	if p.Daily && (!old.Daily || moved) {
		c.reportSent(ctx, "daily", now)
	}
	if p.Weekly && (!old.Weekly || moved || old.Weekday != p.Weekday) {
		c.reportSent(ctx, "weekly", now)
	}
	if what := planChange(old, p); what != "" {
		c.record(ctx, call, "alerts.plan", "", what, true)
	}
	c.mon.invalidate()
	return c.planView(ctx, c.loadPlan(ctx)), nil
}

// planChange says what is different, for the activity log.
func planChange(a, b rpc.AlertPlan) string {
	var out []string
	had := map[string]rpc.AlertRule{}
	for _, r := range a.Rules {
		had[r.ID] = r
	}
	for _, r := range b.Rules {
		o, ok := had[r.ID]
		delete(had, r.ID)
		switch {
		case !ok:
			out = append(out, "thêm ngưỡng "+ruleText(r))
		case o != r && o.On != r.On && !r.On:
			out = append(out, "tắt ngưỡng "+ruleText(r))
		case o != r:
			out = append(out, "sửa ngưỡng "+ruleText(r))
		}
	}
	for _, r := range had {
		out = append(out, "xóa ngưỡng "+ruleText(r))
	}
	if a.Quiet != b.Quiet {
		if b.Quiet.On {
			out = append(out, "giờ yên lặng "+b.Quiet.From+"–"+b.Quiet.To)
		} else if a.Quiet.On {
			out = append(out, "tắt giờ yên lặng")
		}
	}
	ids := map[string]bool{}
	for _, m := range a.Maintenance {
		ids[m.ID] = true
	}
	for _, m := range b.Maintenance {
		if !ids[m.ID] {
			on := "cả VPS"
			if len(m.Targets) > 0 {
				on = strings.Join(m.Targets, ", ")
			}
			out = append(out, "bảo trì "+on+" trong "+lasted(m.Until-m.From))
		}
		delete(ids, m.ID)
	}
	if len(ids) > 0 {
		out = append(out, "kết thúc bảo trì")
	}
	if a.Daily != b.Daily || a.Weekly != b.Weekly || a.Hour != b.Hour || a.Weekday != b.Weekday {
		on := []string{}
		if b.Daily {
			on = append(on, "mỗi ngày")
		}
		if b.Weekly {
			on = append(on, "mỗi tuần")
		}
		if len(on) == 0 {
			out = append(out, "tắt báo cáo")
		} else {
			out = append(out, fmt.Sprintf("báo cáo %s lúc %02d:00", strings.Join(on, " và "), b.Hour))
		}
	}
	return validate.Clip(strings.Join(out, "; "), 500)
}

func ruleText(r rpc.AlertRule) string {
	unit := map[string]string{"ms": " ms", "req": " request/phút"}[r.Metric]
	if unit == "" {
		unit = "%"
	}
	if r.Metric == "none" {
		return "không có truy cập (" + r.Scope + ")"
	}
	return r.Metric + " " + viNum(r.Value) + unit + " (" + r.Scope + ")"
}

// planForget drops what was set for a website or project that is deleted.
func (c *Core) planForget(ctx context.Context, kind int, name string) {
	c.planMu.Lock()
	defer c.planMu.Unlock()
	p := c.loadPlan(ctx)
	scope := "site:" + name
	if kind == watchProject {
		scope = "project:" + name
	}
	rules := slices.DeleteFunc(slices.Clone(p.Rules), func(r rpc.AlertRule) bool { return r.Scope == scope })
	changed := len(rules) != len(p.Rules)
	var maint []rpc.Maintenance
	for _, m := range p.Maintenance {
		left := slices.DeleteFunc(slices.Clone(m.Targets), func(t string) bool { return t == scope })
		if len(left) != len(m.Targets) {
			changed = true
			if len(left) == 0 {
				continue // not "everything" because its only target is gone
			}
			m.Targets = left
		}
		maint = append(maint, m)
	}
	if changed {
		p.Rules, p.Maintenance = rules, maint
		_ = c.db.SetSettingJSON(ctx, keyPlan, p)
	}
}

// ---- maintenance and quiet hours ----

// maintained tells until when a target (site:<name>, project:<name>, or ""
// for the server itself) is under maintenance; 0 = it is not. A project's
// websites rest with it.
func (c *Core) maintained(ctx context.Context, now time.Time) func(target string) int64 {
	p := c.loadPlan(ctx)
	until := map[string]int64{}
	all := int64(0)
	project := false
	for _, m := range p.Maintenance {
		if m.From > now.Unix() {
			continue
		}
		if len(m.Targets) == 0 {
			all = max(all, m.Until)
		}
		for _, t := range m.Targets {
			until[t] = max(until[t], m.Until)
			project = project || strings.HasPrefix(t, "project:")
		}
	}
	if project {
		if sites, err := c.allSites(ctx); err == nil {
			for _, r := range sites {
				if u := until["project:"+r.s.Project]; r.s.Project != "" && u > 0 {
					until["site:"+r.s.Name] = max(until["site:"+r.s.Name], u)
				}
			}
		}
	}
	return func(t string) int64 { return max(all, until[t]) }
}

// quietNow: only what is critical is told now.
func quietNow(q rpc.QuietHours, now time.Time) bool {
	if !q.On || !reClock.MatchString(q.From) || !reClock.MatchString(q.To) {
		return false
	}
	at := now.Format("15:04")
	if q.From < q.To {
		return at >= q.From && at < q.To
	}
	return at >= q.From || at < q.To
}

// ---- the thresholds ----

type useAt struct {
	t        time.Time
	cpu, mem float64 // percent of one core (-1 = not known), MB
}

func useTime(u useAt) time.Time { return u.t }

// ruleKey names the check of a rule for one website, project or disk.
func ruleKey(id, target string) string { return "rule:" + id + ":" + target }

// ruleID is the rule a check belongs to, "" if none.
func ruleID(key string) string {
	if rest, ok := strings.CutPrefix(key, "rule:"); ok {
		id, _, _ := strings.Cut(rest, ":")
		return id
	}
	return ""
}

// ruleChecks tells which thresholds are crossed now. It runs under the
// monitor's runMu, once a minute.
func (c *Core) ruleChecks(ctx context.Context, now time.Time, snap health.Snapshot) []rpc.HealthCheck {
	m := c.mon
	m.mu.Lock()
	for name, res := range m.appRes {
		if m.appUp[name] {
			m.useHist[name] = keep(append(m.useHist[name], useAt{now, res.cpuPct, res.memMB}), useTime, now.Add(-time.Hour))
		} else {
			delete(m.useHist, name) // what it used before it stopped says nothing
		}
	}
	for name := range m.useHist {
		if _, ok := m.appRes[name]; !ok {
			delete(m.useHist, name)
		}
	}
	m.mu.Unlock()

	p := c.loadPlan(ctx)
	if !slices.ContainsFunc(p.Rules, func(r rpc.AlertRule) bool { return r.On }) {
		return nil
	}
	sites, err := c.allSites(ctx)
	if err != nil {
		return nil
	}
	projects, err := c.allProjects(ctx)
	if err != nil {
		return nil
	}
	// After a restart of the panel there is not enough to go by for some
	// minutes: what was open stays as it was.
	open := map[string]rpc.HealthCheck{}
	if rows, err := c.db.QueryContext(ctx, "SELECT key, title, value, detail, hint FROM incidents WHERE ended = 0 AND key LIKE 'rule:%'"); err == nil {
		for rows.Next() {
			var h rpc.HealthCheck
			if rows.Scan(&h.Key, &h.Title, &h.Value, &h.Detail, &h.Hint) == nil {
				open[h.Key] = h
			}
		}
		rows.Close()
	}
	var out []rpc.HealthCheck
	for _, r := range p.Rules {
		if !r.On {
			continue
		}
		add := func(target, group, where, link string, found *ruleHit, enough bool) {
			h := rpc.HealthCheck{Key: ruleKey(r.ID, target), Group: group, Where: where, Link: link, Level: r.Level}
			switch {
			case found != nil:
				h.Title, h.Value = found.title, found.value
				h.Detail = "Đây là ngưỡng bạn tự đặt ở trang Cảnh báo, phần Ngưỡng riêng."
				h.Hint = found.hint
			case !enough && open[h.Key].Title != "":
				o := open[h.Key]
				h.Title, h.Value, h.Detail, h.Hint = o.Title, o.Value, o.Detail, o.Hint
			default:
				return
			}
			out = append(out, h)
		}
		kind, name, _ := strings.Cut(r.Scope, ":")
		switch kind {
		case "sites", "site":
			for _, s := range sites {
				if kind == "site" && s.s.Name != name || c.sitePaused(ctx, s.s.Name) > 0 {
					continue
				}
				hit, enough := c.siteRule(r, s.s.Name, now)
				add("site:"+s.s.Name, "web", "Website "+domainOf(s.s), "/websites/"+s.s.Name, hit, enough)
			}
		case "projects", "project":
			for _, s := range projects {
				if kind == "project" && s.s.Name != name {
					continue
				}
				m.mu.Lock()
				_, runs := m.appUp[s.s.Name]
				m.mu.Unlock()
				hit, enough := projectRule(r, m.useHist[s.s.Name], s.s.MemoryMaxMB*len(goapp.Units(s.s)), now)
				add("project:"+s.s.Name, "services", "Project "+s.s.Name, "/projects/"+s.s.Name, hit, enough || !runs)
			}
		case "vps":
			if r.Metric == "disk" {
				for _, d := range snap.Disks {
					var hit *ruleHit
					if d.UsedPct > r.Value {
						hit = &ruleHit{"Ổ đĩa đầy hơn ngưỡng bạn đặt", fmt.Sprintf("đã dùng %s%% (ngưỡng %s%%)", viNum(d.UsedPct), viNum(r.Value)), "Dọn bớt ở trang Hệ thống, hoặc xóa bản sao lưu và nhật ký cũ."}
					}
					add("disk:"+d.Mount, "system", "Ổ đĩa "+d.Mount, "/system?tab=info", hit, true)
				}
				continue
			}
			avg := c.sampler.Average(time.Duration(r.Minutes) * time.Minute)
			v, what := avg.CPU, "CPU"
			if r.Metric == "mem" {
				v, what = avg.Mem, "RAM"
			}
			var hit *ruleHit
			enough := time.Duration(avg.N)*sysinfo.Step >= time.Duration(r.Minutes)*time.Minute*8/10
			if enough && v > r.Value {
				hit = &ruleHit{what + " của VPS cao hơn ngưỡng bạn đặt", fmt.Sprintf("trung bình %s%% trong %d phút (ngưỡng %s%%)", viNum(v), r.Minutes, viNum(r.Value)),
					"Xem Dùng nhiều nhất ở trang Tổng quan để biết website hay project nào đang dùng."}
			}
			add("vps:"+r.Metric, "system", "VPS", "/system?tab=info", hit, enough)
		}
	}
	return out
}

type ruleHit struct{ title, value, hint string }

// siteRule looks at a website's last whole minutes. enough is false while
// they are not all known.
func (c *Core) siteRule(r rpc.AlertRule, name string, now time.Time) (hit *ruleHit, enough bool) {
	to := now.Unix()/60 - 1
	after := to - int64(r.Minutes)
	if c.traffic.Since().Unix() > (after+1)*60 {
		return nil, false
	}
	var req, s5, timed int
	var dur float64
	for _, x := range c.traffic.Minutes(name, after, to) {
		req, s5, timed, dur = req+x.Req, s5+x.S5, timed+x.Timed, dur+x.Dur
	}
	in := fmt.Sprintf(" trong %d phút", r.Minutes)
	switch r.Metric {
	case "ms":
		if timed < ruleTimed {
			return nil, true
		}
		if ms := 1000 * dur / float64(timed); ms > r.Value {
			return &ruleHit{"Phản hồi chậm hơn ngưỡng bạn đặt", "trung bình " + msText(ms) + in + " (ngưỡng " + msText(r.Value) + ")",
				"Mở sự cố để xem lúc đó website nào dùng nhiều CPU nhất và có gì vừa thay đổi."}, true
		}
	case "err":
		if req < ruleAnswers {
			return nil, true
		}
		if pct := 100 * float64(s5) / float64(req); pct > r.Value {
			return &ruleHit{"Trang lỗi 5xx nhiều hơn ngưỡng bạn đặt", fmt.Sprintf("%s%%%s (%s/%s request, ngưỡng %s%%)", viNum(pct), in, viNum(float64(s5)), viNum(float64(req)), viNum(r.Value)),
				"Xem Nhật ký của website: lỗi 500 là lỗi trong code, lỗi 502 và 504 là ứng dụng đã dừng hoặc quá tải."}, true
		}
	case "req":
		if per := float64(req) / float64(r.Minutes); per > r.Value {
			return &ruleHit{"Lượng truy cập cao hơn ngưỡng bạn đặt", viNum(math.Round(per)) + " request/phút" + in + " (ngưỡng " + viNum(r.Value) + ")",
				"Mở Lưu lượng để xem ai đang gửi nhiều nhất."}, true
		}
	case "none":
		if req == 0 {
			return &ruleHit{"Không có ai truy cập", "0 request" + in,
				"Mở thử website từ điện thoại dùng mạng khác. Nếu không vào được, kiểm tra DNS, Cloudflare và firewall."}, true
		}
	}
	return nil, true
}

func projectRule(r rpc.AlertRule, hist []useAt, memMax int, now time.Time) (hit *ruleHit, enough bool) {
	from := now.Add(-time.Duration(r.Minutes) * time.Minute)
	if len(hist) == 0 || hist[0].t.After(from.Add(30*time.Second)) {
		return nil, false
	}
	var sum, n float64
	for _, u := range hist {
		v := u.cpu
		if r.Metric == "mem" {
			v = u.mem
		}
		if u.t.After(from.Add(-30*time.Second)) && v >= 0 {
			sum, n = sum+v, n+1
		}
	}
	if n == 0 {
		return nil, false
	}
	v := sum / n
	if r.Metric == "mem" {
		if memMax <= 0 {
			return nil, true // it has no limit
		}
		if pct := 100 * v / float64(memMax); pct > r.Value {
			return &ruleHit{"RAM cao hơn ngưỡng bạn đặt", fmt.Sprintf("trung bình %s%% của mức %s MB trong %d phút (ngưỡng %s%%)", viNum(pct), viNum(float64(memMax)), r.Minutes, viNum(r.Value)),
				"Chạm giới hạn thì hệ điều hành sẽ tắt project. Tăng giới hạn RAM trong trang của project, hoặc xem nhật ký để tìm chỗ rò rỉ bộ nhớ."}, true
		}
		return nil, true
	}
	if v > r.Value {
		return &ruleHit{"CPU cao hơn ngưỡng bạn đặt", fmt.Sprintf("trung bình %s%% của một nhân trong %d phút (ngưỡng %s%%)", viNum(v), r.Minutes, viNum(r.Value)),
			"Xem Lưu lượng của website gắn với project: tăng truy cập hay đang bị tấn công."}, true
	}
	return nil, true
}

func msText(ms float64) string {
	if ms >= 1000 {
		return viNum(ms/1000) + " giây"
	}
	return viNum(math.Round(ms)) + " ms"
}

// viNum writes a number the Vietnamese way, one decimal at most: 1.234,5.
func viNum(v float64) string {
	s := strconv.FormatFloat(math.Abs(v), 'f', 1, 64)
	whole, frac, _ := strings.Cut(s, ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "." + whole[i:]
	}
	if frac != "0" {
		whole += "," + frac
	}
	if v < 0 && whole != "0" {
		return "−" + whole
	}
	return whole
}

// ---- reports: reading and sending by hand ----

func (c *Core) reportGet(ctx context.Context, _ *rpc.Call, req *rpc.ReportReq) (*rpc.Report, error) {
	if req.Kind != "daily" && req.Kind != "weekly" {
		return nil, rpc.Invalid("Chọn báo cáo ngày hoặc tuần")
	}
	return c.report(ctx, req.Kind)
}

func (c *Core) reportSend(ctx context.Context, call *rpc.Call, req *rpc.ReportReq) (*rpc.Empty, error) {
	r, err := c.reportGet(ctx, call, req)
	if err != nil {
		return nil, err
	}
	a := c.loadAlerts(ctx)
	if !a.TelegramOn && !a.EmailOn {
		return nil, rpc.NewError(http.StatusBadRequest, "invalid", "Chưa có nơi nhận: hãy bật Telegram hoặc email ở phần Nơi nhận")
	}
	_, err = c.deliverAlert(ctx, a, r.Subject, r.Text)
	c.record(ctx, call, "alerts.report", "", req.Kind, err == nil)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	return &rpc.Empty{}, nil
}
