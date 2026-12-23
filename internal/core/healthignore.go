package core

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"vpanel/internal/health"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

// Ignored problems: known to the administrator, so they stay out of the
// counts, the dashboard and the alerts. One that gets worse than it was when
// it was ignored, or shows a sign it did not have then, is shown again: a
// plugin's PHP file in the upload folder must not hide a miner.

const keyIgnored = "health.ignored"

type ignoredCheck struct {
	Level string   `json:"level"`
	Until int64    `json:"until"` // 0 = until it is watched again
	Signs []string `json:"signs"`
}

type ignoredSet map[string]ignoredCheck

func (s ignoredSet) has(key, level string, signs []string) bool {
	x, ok := s[key]
	if !ok || health.Worse(level, x.Level) {
		return false
	}
	for _, sign := range signs {
		if !slices.Contains(x.Signs, sign) {
			return false
		}
	}
	return true
}

// ignoredChecks are the ones still in force.
func (c *Core) ignoredChecks(ctx context.Context, now time.Time) ignoredSet {
	s := ignoredSet{}
	_, _ = c.db.SettingJSON(ctx, keyIgnored, &s)
	for k, x := range s {
		if x.Until > 0 && x.Until <= now.Unix() {
			delete(s, k)
		}
	}
	return s
}

// markIgnored flags the ignored problems among the checks.
func (c *Core) markIgnored(ctx context.Context, checks []rpc.HealthCheck, now time.Time) {
	s := c.ignoredChecks(ctx, now)
	for i := range checks {
		ch := &checks[i]
		if health.Problem(ch.Level) && s.has(ch.Key, ch.Level, health.Signs(*ch)) {
			ch.Ignored, ch.IgnoredUntil = true, s[ch.Key].Until
		}
	}
}

func (c *Core) healthIgnore(ctx context.Context, call *rpc.Call, req *rpc.HealthIgnoreReq) (*rpc.Empty, error) {
	if len(req.Keys) == 0 || len(req.Keys) > 2000 {
		return nil, rpc.Invalid("Chọn ít nhất một mục")
	}
	if req.Hours < 0 || req.Hours > 24*365 {
		return nil, rpc.Invalid("Thời gian bỏ qua phải từ 1 giờ đến 365 ngày")
	}
	now := c.now()
	c.mon.mu.Lock()
	last := c.mon.last
	c.mon.mu.Unlock()
	if req.On && last == nil {
		last = c.checkHealth(ctx, false)
	}
	c.mon.ignoreMu.Lock()
	defer c.mon.ignoreMu.Unlock()
	s := c.ignoredChecks(ctx, now)
	var names []string
	for _, k := range req.Keys {
		if !req.On {
			delete(s, k)
			names = append(names, k)
			continue
		}
		for _, ch := range last.Checks {
			if ch.Key == k && health.Problem(ch.Level) {
				x := ignoredCheck{Level: ch.Level, Signs: health.Signs(ch)}
				if req.Hours > 0 {
					x.Until = now.Add(time.Duration(req.Hours) * time.Hour).Unix()
				}
				s[k] = x
				names = append(names, ch.Where+": "+ch.Title)
			}
		}
	}
	if len(names) == 0 {
		return nil, rpc.Invalid("Vấn đề này không còn nữa: hãy làm mới trang")
	}
	if err := c.db.SetSettingJSON(ctx, keyIgnored, s); err != nil {
		return nil, err
	}
	what := "theo dõi lại"
	if req.On {
		what = "đến khi theo dõi lại"
		if req.Hours > 0 {
			what = fmt.Sprintf("%d giờ", req.Hours)
		}
	}
	c.record(ctx, call, "health.ignore", validate.Clip(strings.Join(names, ", "), 300), what, true)
	c.mon.invalidate()
	return &rpc.Empty{}, nil
}
