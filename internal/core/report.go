package core

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"vpanel/internal/health"
	"vpanel/internal/rpc"
)

// The daily and weekly reports: how the server and its websites did, against
// the time before.

const reportLate = 12 * time.Hour // a report missed for longer (the VPS was off) is left out

func reportKey(kind string) string { return "alerts.report." + kind }

func (c *Core) reportSent(ctx context.Context, kind string, at time.Time) {
	_ = c.db.SetSetting(ctx, reportKey(kind), strconv.FormatInt(at.Unix(), 10))
}

// reportDue is the last time a report should have gone out, by the server's
// clock.
func reportDue(p rpc.AlertPlan, kind string, now time.Time) time.Time {
	y, m, d := now.Date()
	due := time.Date(y, m, d, p.Hour, 0, 0, 0, now.Location())
	if kind == "weekly" {
		due = due.AddDate(0, 0, -((int(now.Weekday()) - p.Weekday + 7) % 7))
	}
	if due.After(now) {
		back := -1
		if kind == "weekly" {
			back = -7
		}
		due = due.AddDate(0, 0, back)
	}
	return due
}

// runReports sends the reports whose time has come.
func (c *Core) runReports(ctx context.Context) error {
	p := c.loadPlan(ctx)
	if !p.Daily && !p.Weekly {
		return nil
	}
	a := c.loadAlerts(ctx)
	if !a.TelegramOn && !a.EmailOn {
		return nil
	}
	now := c.now()
	c.alerts.mu.Lock()
	wait := now.Sub(c.alerts.errAt) < alertRetry
	c.alerts.mu.Unlock()
	if wait {
		return nil
	}
	for kind, on := range map[string]bool{"daily": p.Daily, "weekly": p.Weekly} {
		if !on {
			continue
		}
		due := reportDue(p, kind, now)
		s, _, err := c.db.Setting(ctx, reportKey(kind))
		if err != nil {
			return err
		}
		last, _ := strconv.ParseInt(s, 10, 64)
		if last >= due.Unix() {
			continue
		}
		if last > 0 && now.Sub(due) < reportLate {
			r, err := c.report(ctx, kind)
			if err != nil {
				return err
			}
			if err := c.sendAlert(ctx, a, r.Subject, r.Text); err != nil {
				return err
			}
		}
		c.reportSent(ctx, kind, now)
	}
	return nil
}

type siteSum struct {
	name            string
	req, s5, before float64
}

// change is "+12%"; "" when there is nothing to compare with.
func change(now, before float64) string {
	if before <= 0 {
		return ""
	}
	pct := math.Round(100 * (now - before) / before)
	switch {
	case pct > 999:
		return "gấp " + viNum(math.Round(now/before)) + " lần"
	case pct > 0:
		return "+" + viNum(pct) + "%"
	case pct == 0:
		return "như cũ"
	}
	return viNum(pct) + "%"
}

func (c *Core) report(ctx context.Context, kind string) (*rpc.Report, error) {
	now := c.now()
	span, title, before := 24*time.Hour, "báo cáo ngày "+now.Format("02/01"), "hôm trước"
	period := "24 giờ qua"
	if kind == "weekly" {
		span, title, before, period = 7*24*time.Hour, "báo cáo tuần đến "+now.Format("02/01"), "tuần trước", "7 ngày qua"
	}
	from, to := now.Add(-span).Unix(), now.Unix()
	var b strings.Builder
	head := c.serverName() + ": " + title
	fmt.Fprintf(&b, "📊 %s (%s)\n", head, period)

	sites, err := c.allSites(ctx)
	if err != nil {
		return nil, err
	}
	projects, err := c.allProjects(ctx)
	if err != nil {
		return nil, err
	}
	title4 := map[string]string{}
	for _, r := range sites {
		title4[r.s.Name] = domainOf(r.s)
	}

	// Incidents.
	type inc struct {
		key, level, line string
		started, ended   int64
	}
	var all []inc
	open, crit := 0, 0
	down := map[string]int64{}
	rows, err := c.db.QueryContext(ctx, "SELECT key, level, place, title, started, ended FROM incidents WHERE ended = 0 OR ended >= ? ORDER BY started", from)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var x inc
		var place, what string
		if err := rows.Scan(&x.key, &x.level, &place, &what, &x.started, &x.ended); err != nil {
			rows.Close()
			return nil, err
		}
		x.line = place + ": " + what
		end := x.ended
		if end == 0 {
			open++
			end = to
		}
		if x.level == health.Crit {
			crit++
		}
		if s, ok := strings.CutPrefix(x.key, "web:down:"); ok && title4[s] != "" {
			down[s] += end - max(x.started, from)
		}
		all = append(all, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	fmt.Fprintf(&b, "\n🌐 %d website, %d project\n", len(sites), len(projects))
	if len(down) == 0 {
		if len(sites) > 0 {
			b.WriteString("• Không website nào bị gián đoạn.\n")
		}
	} else {
		names := make([]string, 0, len(down))
		for s := range down {
			names = append(names, s)
		}
		slices.SortFunc(names, func(x, y string) int { return int(down[y] - down[x]) })
		for i, s := range names {
			if i == 5 {
				fmt.Fprintf(&b, "• … và %d website khác bị gián đoạn\n", len(names)-i)
				break
			}
			fmt.Fprintf(&b, "• %s: gián đoạn %s\n", title4[s], lasted(down[s]))
		}
	}

	if len(all) == 0 {
		b.WriteString("\n✅ Không có sự cố nào.\n")
	} else {
		fmt.Fprintf(&b, "\n⚠️ %d sự cố", len(all))
		if crit > 0 {
			fmt.Fprintf(&b, ", %d nghiêm trọng", crit)
		}
		if open > 0 {
			fmt.Fprintf(&b, ", %d chưa hết", open)
		}
		b.WriteString("\n")
		// what is still wrong first, then the worst, then the newest
		slices.SortStableFunc(all, func(x, y inc) int {
			if (x.ended == 0) != (y.ended == 0) {
				if x.ended == 0 {
					return -1
				}
				return 1
			}
			if x.level != y.level {
				if health.Worse(x.level, y.level) {
					return -1
				}
				return 1
			}
			return int(y.started - x.started)
		})
		for i, x := range all {
			if i == 8 {
				fmt.Fprintf(&b, "… và %d sự cố khác, xem Nhật ký sự cố.\n", len(all)-i)
				break
			}
			icon := "🟡"
			if x.level == health.Crit {
				icon = "🔴"
			}
			state := "kéo dài " + lasted(x.ended-x.started)
			if x.ended == 0 {
				state = "chưa hết, từ " + time.Unix(x.started, 0).In(now.Location()).Format("15:04 02/01")
			}
			fmt.Fprintf(&b, "%s %s (%s)\n", icon, x.line, state)
		}
	}

	// Visitors, against the time before.
	prev := from - int64(span.Seconds())
	since := c.sinceOf(ctx)
	compare := since > 0 && since <= prev+watchCoarse
	sums := map[string]*siteSum{}
	var req, s5, ms, timed, was float64
	rows, err = c.db.QueryContext(ctx, `SELECT name, t >= ?1 AS cur, SUM(req), SUM(s5), SUM(ms), SUM(timed) FROM watch_points
WHERE step = 900 AND kind = 0 AND t >= ?2 GROUP BY name, cur`, (from+watchCoarse-1)/watchCoarse*watchCoarse, (prev+watchCoarse-1)/watchCoarse*watchCoarse)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		var cur bool
		var r, e, m, n float64
		if err := rows.Scan(&name, &cur, &r, &e, &m, &n); err != nil {
			rows.Close()
			return nil, err
		}
		if title4[name] == "" {
			continue
		}
		s := sums[name]
		if s == nil {
			s = &siteSum{name: title4[name]}
			sums[name] = s
		}
		if cur {
			s.req, s.s5 = r, e
			req, s5, ms, timed = req+r, s5+e, ms+m, timed+n
		} else {
			s.before, was = r, was+r
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(sums) > 0 {
		fmt.Fprintf(&b, "\n📈 %s request", viNum(req))
		if ch := change(req, was); compare && ch != "" {
			fmt.Fprintf(&b, " (%s so với %s)", ch, before)
		}
		b.WriteString("\n")
		if timed > 0 {
			fmt.Fprintf(&b, "• Phản hồi trung bình %s, lỗi 5xx %s%%\n", msText(ms/timed), viNum(100*s5/max(req, 1)))
		}
		list := make([]*siteSum, 0, len(sums))
		for _, s := range sums {
			list = append(list, s)
		}
		say := func(label string, by func(*siteSum) float64, text func(*siteSum) string) {
			slices.SortFunc(list, func(x, y *siteSum) int {
				if d := by(y) - by(x); d != 0 {
					return int(math.Copysign(1, d))
				}
				return strings.Compare(x.name, y.name)
			})
			var out []string
			for _, s := range list {
				if len(out) < 3 && by(s) > 0 {
					out = append(out, s.name+" "+text(s))
				}
			}
			if len(out) > 0 {
				b.WriteString("• " + label + ": " + strings.Join(out, ", ") + "\n")
			}
		}
		say("Nhiều nhất", func(s *siteSum) float64 { return s.req }, func(s *siteSum) string { return viNum(s.req) })
		if compare {
			// A handful of visitors more or less is not a trend.
			moved := func(s *siteSum) string { return change(s.req, s.before) }
			say("Tăng mạnh", func(s *siteSum) float64 {
				if s.before < 100 || s.req < 1.5*s.before {
					return 0
				}
				return s.req / s.before
			}, moved)
			say("Giảm mạnh", func(s *siteSum) float64 {
				if s.before < 100 || s.req > 0.5*s.before {
					return 0
				}
				return 2 - s.req/s.before
			}, moved)
		}
		say("Lỗi nhiều nhất", func(s *siteSum) float64 {
			if s.req < 20 || s.s5 < 0.01*s.req {
				return 0
			}
			return s.s5
		}, func(s *siteSum) string { return viNum(100*s.s5/s.req) + "% lỗi 5xx" })
	}

	// The server itself.
	var n int
	var cpu, cpuMax, mem, memMax sql.NullFloat64
	if err := c.db.QueryRowContext(ctx, "SELECT COUNT(*), AVG(cpu), MAX(cpu), AVG(mem), MAX(mem) FROM metrics WHERE t >= ?", from).
		Scan(&n, &cpu, &cpuMax, &mem, &memMax); err != nil {
		return nil, err
	}
	if n > 0 {
		var first, last float64
		_ = c.db.QueryRowContext(ctx, "SELECT disk FROM metrics WHERE t >= ? ORDER BY t LIMIT 1", from).Scan(&first)
		_ = c.db.QueryRowContext(ctx, "SELECT disk FROM metrics ORDER BY t DESC LIMIT 1").Scan(&last)
		fmt.Fprintf(&b, "\n🖥 VPS\n• CPU trung bình %s%%, cao nhất %s%%\n• RAM trung bình %s%%, cao nhất %s%%\n• Ổ đĩa đã dùng %s%%",
			viNum(cpu.Float64), viNum(cpuMax.Float64), viNum(mem.Float64), viNum(memMax.Float64), viNum(last))
		if d := math.Round(10*(last-first)) / 10; d != 0 {
			sign := "+"
			if d < 0 {
				sign = ""
			}
			fmt.Fprintf(&b, " (%s%s điểm %% trong %s)", sign, viNum(d), strings.TrimSuffix(period, " qua"))
		}
		b.WriteString("\n")
		if u, err := c.usage(ctx, from, to); err == nil {
			var top []string
			for _, w := range u.Items {
				if len(top) < 3 && w.CPU >= 1 {
					top = append(top, w.Title+" "+viNum(w.CPU/float64(u.Cores))+"%")
				}
			}
			if len(top) > 0 {
				b.WriteString("• Dùng CPU nhiều nhất: " + strings.Join(top, ", ") + "\n")
			}
		}
	}
	var bans int
	_ = c.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM security_events WHERE kind = 'ban' AND ts >= ?", from).Scan(&bans)
	if bans > 0 {
		fmt.Fprintf(&b, "\n🛡 Đã chặn %s IP dò mật khẩu hoặc tấn công.\n", viNum(float64(bans)))
	}
	return &rpc.Report{Subject: head, Text: strings.TrimSpace(b.String())}, nil
}
