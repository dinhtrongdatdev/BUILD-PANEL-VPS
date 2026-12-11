// Package schedule decides when a scheduled task runs next. A schedule is
// either one of the simple forms the panel offers (every N minutes, every
// day at a time, …) or a classic five-field cron expression; both compile to
// the same matcher.
package schedule

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Types of Spec.
const (
	Minutes = "minutes" // every Every minutes (a divisor of 60)
	Hourly  = "hourly"  // every Every hours (a divisor of 24) at Minute
	Daily   = "daily"   // every day at Hour:Minute
	Weekly  = "weekly"  // on Weekdays at Hour:Minute
	Monthly = "monthly" // on Day (0 = last day of the month) at Hour:Minute
	Cron    = "cron"    // Expr, five fields
)

// Spec is a schedule as the administrator chose it.
type Spec struct {
	Type   string `json:"type"`
	Every  int    `json:"every"`
	Minute int    `json:"minute"`
	Hour   int    `json:"hour"`
	// Weekdays: 0 = Sunday … 6 = Saturday.
	Weekdays []int  `json:"weekdays"`
	Day      int    `json:"day"`
	Expr     string `json:"expr"`
}

// Sched is a compiled schedule.
type Sched struct {
	min   [60]bool
	hour  [24]bool
	dom   [32]bool
	month [13]bool
	dow   [7]bool
	// domStar and dowStar follow cron: when both day fields are
	// restricted, a day matching either one is enough.
	domStar, dowStar bool
	// lastDay: the last day of each month matches (monthly, Day 0).
	lastDay bool
}

var (
	minuteSteps = []int{1, 2, 3, 4, 5, 6, 10, 12, 15, 20, 30}
	hourSteps   = []int{1, 2, 3, 4, 6, 8, 12}
)

func in(n int, list []int) bool {
	for _, v := range list {
		if v == n {
			return true
		}
	}
	return false
}

// Compile validates a Spec. Error messages are for the administrator.
func Compile(s Spec) (*Sched, error) {
	if s.Type == Cron {
		return Parse(s.Expr)
	}
	if s.Minute < 0 || s.Minute > 59 {
		return nil, errors.New("Phút phải từ 0 đến 59")
	}
	if s.Hour < 0 || s.Hour > 23 {
		return nil, errors.New("Giờ phải từ 0 đến 23")
	}
	c := &Sched{domStar: true, dowStar: true}
	fill(c.dom[1:], true)
	fill(c.month[1:], true)
	fill(c.dow[:], true)
	switch s.Type {
	case Minutes:
		if !in(s.Every, minuteSteps) {
			return nil, errors.New("Số phút giữa hai lần chạy phải là 1, 2, 3, 4, 5, 6, 10, 12, 15, 20 hoặc 30")
		}
		for m := 0; m < 60; m += s.Every {
			c.min[m] = true
		}
		fill(c.hour[:], true)
	case Hourly:
		if !in(s.Every, hourSteps) {
			return nil, errors.New("Số giờ giữa hai lần chạy phải là 1, 2, 3, 4, 6, 8 hoặc 12")
		}
		c.min[s.Minute] = true
		for h := 0; h < 24; h += s.Every {
			c.hour[h] = true
		}
	case Daily, Weekly, Monthly:
		c.min[s.Minute] = true
		c.hour[s.Hour] = true
		if s.Type == Weekly {
			if len(s.Weekdays) == 0 {
				return nil, errors.New("Hãy chọn ít nhất một ngày trong tuần")
			}
			c.dow = [7]bool{}
			c.dowStar = false
			for _, d := range s.Weekdays {
				if d < 0 || d > 6 {
					return nil, errors.New("Ngày trong tuần không hợp lệ")
				}
				c.dow[d] = true
			}
		}
		if s.Type == Monthly {
			if s.Day < 0 || s.Day > 28 {
				return nil, errors.New("Ngày trong tháng phải từ 1 đến 28, hoặc ngày cuối tháng")
			}
			c.dom = [32]bool{}
			c.domStar = false
			if s.Day == 0 {
				c.lastDay = true
			} else {
				c.dom[s.Day] = true
			}
		}
	default:
		return nil, errors.New("Kiểu lịch chạy không hợp lệ")
	}
	return c, nil
}

func fill(b []bool, v bool) {
	for i := range b {
		b[i] = v
	}
}

var macros = map[string]string{
	"@hourly":   "0 * * * *",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@weekly":   "0 0 * * 0",
	"@monthly":  "0 0 1 * *",
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
}

// Parse reads a five-field cron expression: minute hour day-of-month month
// day-of-week, each a list of *, numbers, ranges a-b and steps /n.
func Parse(expr string) (*Sched, error) {
	expr = strings.TrimSpace(expr)
	if len(expr) > 200 {
		return nil, errors.New("Biểu thức cron quá dài")
	}
	if m, ok := macros[strings.ToLower(expr)]; ok {
		expr = m
	}
	f := strings.Fields(expr)
	if len(f) != 5 {
		return nil, errors.New("Biểu thức cron cần đúng 5 trường: phút giờ ngày tháng thứ")
	}
	c := &Sched{}
	var err error
	if _, err = field(f[0], 0, 59, c.min[:], "phút"); err != nil {
		return nil, err
	}
	if _, err = field(f[1], 0, 23, c.hour[:], "giờ"); err != nil {
		return nil, err
	}
	if c.domStar, err = field(f[2], 1, 31, c.dom[:], "ngày"); err != nil {
		return nil, err
	}
	if _, err = field(f[3], 1, 12, c.month[:], "tháng"); err != nil {
		return nil, err
	}
	var dow [8]bool
	if c.dowStar, err = field(f[4], 0, 7, dow[:], "thứ"); err != nil {
		return nil, err
	}
	copy(c.dow[:], dow[:7])
	if dow[7] {
		c.dow[0] = true // 7 is Sunday too
	}
	if !c.domStar {
		// A day that exists in no month never runs: refuse it rather than
		// accept a task that is silently dead.
		ok := false
		for d := 1; d <= 31 && !ok; d++ {
			for m := 1; m <= 12 && !ok; m++ {
				ok = c.dom[d] && c.month[m] && d <= daysIn(time.Month(m), 2024)
			}
		}
		if !ok {
			return nil, errors.New("Biểu thức cron không bao giờ đến ngày chạy")
		}
	}
	return c, nil
}

// field parses one cron field into set; star reports an unrestricted field.
func field(s string, lo, hi int, set []bool, name string) (star bool, err error) {
	bad := func() error { return fmt.Errorf("Trường %s không hợp lệ: %q", name, s) }
	star = s == "*" || strings.HasPrefix(s, "*/")
	for _, part := range strings.Split(s, ",") {
		step := 1
		if i := strings.IndexByte(part, '/'); i >= 0 {
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n < 1 || n > hi-lo+1 {
				return false, bad()
			}
			step, part = n, part[:i]
		}
		a, b := lo, hi
		switch {
		case part == "*":
		case strings.Contains(part, "-"):
			x, y, _ := strings.Cut(part, "-")
			var e1, e2 error
			a, e1 = strconv.Atoi(x)
			b, e2 = strconv.Atoi(y)
			if e1 != nil || e2 != nil || a > b {
				return false, bad()
			}
		default:
			n, err := strconv.Atoi(part)
			if err != nil {
				return false, bad()
			}
			a, b = n, n
			if step > 1 {
				b = hi // "5/15" means from 5 on
			}
		}
		if a < lo || b > hi {
			return false, fmt.Errorf("Trường %s phải nằm trong %d–%d", name, lo, hi)
		}
		for v := a; v <= b; v += step {
			set[v] = true
		}
	}
	return star, nil
}

func daysIn(m time.Month, year int) int {
	return time.Date(year, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func (c *Sched) dayOK(t time.Time) bool {
	d := t.Day()
	dom := c.dom[d] || (c.lastDay && d == daysIn(t.Month(), t.Year()))
	dow := c.dow[int(t.Weekday())]
	switch {
	case c.domStar && c.dowStar:
		return true
	case c.domStar:
		return dow
	case c.dowStar:
		return dom
	default:
		return dom || dow
	}
}

// Next returns the first minute strictly after t that the schedule matches,
// in t's location. The zero time means none within five years.
func (c *Sched) Next(t time.Time) time.Time {
	loc := t.Location()
	t = t.Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(5, 0, 0)
	for t.Before(limit) {
		switch {
		case !c.month[t.Month()]:
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, loc)
		case !c.dayOK(t):
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc)
		case !c.hour[t.Hour()]:
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, loc)
			// A daylight-saving jump can land past the hour boundary.
			t = t.Truncate(time.Hour)
		case !c.min[t.Minute()]:
			t = t.Add(time.Minute)
		default:
			return t
		}
	}
	return time.Time{}
}

// Upcoming returns the next n run times after t.
func (c *Sched) Upcoming(t time.Time, n int) []time.Time {
	out := make([]time.Time, 0, n)
	for len(out) < n {
		t = c.Next(t)
		if t.IsZero() {
			break
		}
		out = append(out, t)
	}
	return out
}

// Period estimates the usual gap between two runs, for "late" checks.
func (c *Sched) Period(t time.Time) time.Duration {
	u := c.Upcoming(t, 3)
	if len(u) < 3 {
		return 0
	}
	a, b := u[1].Sub(u[0]), u[2].Sub(u[1])
	if b > a {
		a = b
	}
	return a
}

var weekdayVN = [7]string{"Chủ nhật", "Thứ 2", "Thứ 3", "Thứ 4", "Thứ 5", "Thứ 6", "Thứ 7"}

// Describe says a Spec in Vietnamese. It assumes the Spec compiles.
func Describe(s Spec) string {
	at := fmt.Sprintf("%02d:%02d", s.Hour, s.Minute)
	switch s.Type {
	case Minutes:
		if s.Every == 1 {
			return "Mỗi phút"
		}
		return fmt.Sprintf("Mỗi %d phút", s.Every)
	case Hourly:
		if s.Every == 1 {
			return fmt.Sprintf("Mỗi giờ, vào phút %d", s.Minute)
		}
		return fmt.Sprintf("Mỗi %d giờ, vào phút %d", s.Every, s.Minute)
	case Daily:
		return "Lúc " + at + " mỗi ngày"
	case Weekly:
		days := make([]string, 0, len(s.Weekdays))
		for d := 1; d <= 7; d++ { // Monday first, Sunday last
			if in(d%7, s.Weekdays) {
				days = append(days, weekdayVN[d%7])
			}
		}
		return "Lúc " + at + " " + strings.Join(days, ", ")
	case Monthly:
		if s.Day == 0 {
			return "Lúc " + at + " ngày cuối mỗi tháng"
		}
		return fmt.Sprintf("Lúc %s ngày %d mỗi tháng", at, s.Day)
	case Cron:
		return "Cron: " + strings.Join(strings.Fields(s.Expr), " ")
	}
	return ""
}

// WeekdayVN names a day of the week in Vietnamese.
func WeekdayVN(d time.Weekday) string { return weekdayVN[d] }
