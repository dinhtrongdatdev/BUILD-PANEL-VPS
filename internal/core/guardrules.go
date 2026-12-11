package core

import (
	"context"
	"fmt"
	"strings"
	"time"

	"vpanel/internal/rpc"
)

// The thresholds of the automatic bans, set by the administrator on the
// security page. Each kind of attack (SSH password guessing, wrong panel
// sign-ins, probing for the panel's entrance) has 1-3 rules "Fails within
// Window → ban for Ban"; the first ban of an address lasts Ban, a repeat
// offence longer (see banFor). A fast rule catches a burst, a slow one the
// scanners that try a few times an hour.

const keyGuardSettings = "guard.settings"

const (
	maxGuardRules = 3
	// maxGuardWindow: the event tables keep 30 days at most, and a count
	// over a longer window would also be slow.
	maxGuardWindow = 7 * 24 * 60
	// maxBanTime caps every automatic ban, repeat offences included.
	maxBanTime = 30 * 24 * time.Hour
)

// banMultipliers: how much longer the 2nd, 3rd and later bans of an address
// last than its first. With a 15-minute rule: 15 min, 1 h, 6 h, 24 h.
var banMultipliers = []time.Duration{1, 4, 24, 96}

// defaultGuard: the fast rules are what the panel always did; the slow ones
// catch scanners that stay under them.
func defaultGuard() rpc.GuardSettings {
	return rpc.GuardSettings{
		SSH:   []rpc.GuardRule{{Fails: 10, Window: 10, Ban: 15}, {Fails: 5, Window: 24 * 60, Ban: 24 * 60}},
		Panel: []rpc.GuardRule{{Fails: 5, Window: 15, Ban: 15}, {Fails: 10, Window: 24 * 60, Ban: 24 * 60}},
		Probe: []rpc.GuardRule{{Fails: 30, Window: 10, Ban: 15}, {Fails: 100, Window: 24 * 60, Ban: 24 * 60}},
	}
}

// guardKind describes one list of rules for checks and messages.
type guardKind struct {
	name     string // in messages
	minFails int    // below this a typo or two would ban
	maxFails int
}

var (
	guardSSH   = guardKind{"Dò mật khẩu SSH", 3, 1000}
	guardPanel = guardKind{"Đăng nhập panel sai", 3, 1000}
	guardProbe = guardKind{"Dò đường dẫn panel", 5, 10000}
)

func checkGuardRules(k guardKind, rules []rpc.GuardRule) error {
	if len(rules) == 0 || len(rules) > maxGuardRules {
		return rpc.Invalid(fmt.Sprintf("%s: cần từ 1 đến %d quy tắc", k.name, maxGuardRules))
	}
	for i, r := range rules {
		at := fmt.Sprintf("%s, quy tắc %d: ", k.name, i+1)
		if r.Fails < k.minFails || r.Fails > k.maxFails {
			return rpc.Invalid(fmt.Sprintf("%ssố lần phải từ %d đến %d", at, k.minFails, k.maxFails))
		}
		if r.Window < 1 || r.Window > maxGuardWindow {
			return rpc.Invalid(at + "khoảng thời gian phải từ 1 phút đến 7 ngày")
		}
		if r.Ban < 1 || time.Duration(r.Ban)*time.Minute > maxBanTime {
			return rpc.Invalid(at + "thời gian chặn phải từ 1 phút đến 30 ngày")
		}
		for j := range i {
			if rules[j].Fails == r.Fails && rules[j].Window == r.Window {
				return rpc.Invalid(fmt.Sprintf("%strùng với quy tắc %d", at, j+1))
			}
		}
	}
	return nil
}

func checkGuard(s *rpc.GuardSettings) error {
	if err := checkGuardRules(guardSSH, s.SSH); err != nil {
		return err
	}
	if err := checkGuardRules(guardPanel, s.Panel); err != nil {
		return err
	}
	return checkGuardRules(guardProbe, s.Probe)
}

// guardSettings returns the rules in force. A list that is missing or no
// longer valid falls back to its default, so a bad row never disarms a guard.
func (c *Core) guardSettings(ctx context.Context) rpc.GuardSettings {
	def := defaultGuard()
	var s rpc.GuardSettings
	if found, err := c.db.SettingJSON(ctx, keyGuardSettings, &s); err != nil || !found {
		return def
	}
	if checkGuardRules(guardSSH, s.SSH) != nil {
		s.SSH = def.SSH
	}
	if checkGuardRules(guardPanel, s.Panel) != nil {
		s.Panel = def.Panel
	}
	if checkGuardRules(guardProbe, s.Probe) != nil {
		s.Probe = def.Probe
	}
	return s
}

// guardMatch returns the rule with the longest ban among those count(rule)
// reaches, with its count; ok is false when none does.
func guardMatch(rules []rpc.GuardRule, count func(rpc.GuardRule) (int64, error)) (rpc.GuardRule, int64, bool, error) {
	var best rpc.GuardRule
	var bestN int64
	ok := false
	for _, r := range rules {
		n, err := count(r)
		if err != nil {
			return best, 0, false, err
		}
		if n >= int64(r.Fails) && (!ok || r.Ban > best.Ban) {
			best, bestN, ok = r, n, true
		}
	}
	return best, bestN, ok, nil
}

// banFor is how long the count-th ban of an address lasts under a rule
// whose first ban is base.
func banFor(base time.Duration, count int) time.Duration {
	d := base * banMultipliers[min(max(count, 1)-1, len(banMultipliers)-1)]
	return min(d, maxBanTime)
}

// viMinutes writes a number of minutes as Vietnamese text: "10 phút",
// "2 giờ", "1 ngày", "1 giờ 30 phút".
func viMinutes(m int) string {
	return viDuration(time.Duration(m) * time.Minute)
}

func viDuration(d time.Duration) string {
	m := int(d / time.Minute)
	if m < 1 {
		return fmt.Sprintf("%d giây", int(d/time.Second))
	}
	days, hours, mins := m/1440, m%1440/60, m%60
	var parts []string
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%d ngày", days))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%d giờ", hours))
	}
	if mins > 0 && days == 0 {
		parts = append(parts, fmt.Sprintf("%d phút", mins))
	}
	return strings.Join(parts, " ")
}

func describeGuardRules(rules []rpc.GuardRule) string {
	parts := make([]string, len(rules))
	for i, r := range rules {
		parts[i] = fmt.Sprintf("%d lần/%s → chặn %s", r.Fails, viMinutes(r.Window), viMinutes(r.Ban))
	}
	return strings.Join(parts, "; ")
}

func (c *Core) guardSettingsGet(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.GuardSettingsResp, error) {
	return &rpc.GuardSettingsResp{Settings: c.guardSettings(ctx), Defaults: defaultGuard()}, nil
}

func (c *Core) guardSettingsSet(ctx context.Context, call *rpc.Call, req *rpc.GuardSettings) (*rpc.GuardSettingsResp, error) {
	if err := checkGuard(req); err != nil {
		return nil, err
	}
	s := rpc.GuardSettings{SSH: req.SSH, Panel: req.Panel, Probe: req.Probe}
	if err := c.db.SetSettingJSON(ctx, keyGuardSettings, &s); err != nil {
		return nil, err
	}
	c.record(ctx, call, "security.guard_settings", "",
		"SSH: "+describeGuardRules(s.SSH)+" | Panel: "+describeGuardRules(s.Panel)+" | Dò đường dẫn: "+describeGuardRules(s.Probe), true)
	return c.guardSettingsGet(ctx, call, &rpc.Empty{})
}
