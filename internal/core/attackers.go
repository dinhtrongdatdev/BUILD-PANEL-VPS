package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"vpanel/internal/firewall"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

// The list of addresses that attacked the server, and banning many of them
// at once.

func attackWindow(hours int) (int, error) {
	switch hours {
	case 0:
		return 24, nil
	case 1, 24, 168, 720:
		return hours, nil
	}
	return 0, rpc.Invalid("Khoảng thời gian phải là 1, 24, 168 hoặc 720 giờ")
}

// attackUnion is every recorded attack, one row per event, with the kind
// spread over columns: panel, ssh, probe, rate.
const attackUnion = `
  SELECT ip, 1 AS p, 0 AS s, 0 AS r, 0 AS l, ts FROM login_attempts WHERE ok = 0 AND ts > ?1
  UNION ALL SELECT ip, 0, count, 0, 0, ts FROM security_events WHERE kind = 'ssh_fail' AND ts > ?1
  UNION ALL SELECT ip, 0, 0, count, 0, ts FROM security_events WHERE kind = 'entrance_probe' AND ts > ?1
  UNION ALL SELECT ip, 0, 0, 0, count, ts FROM security_events WHERE kind = 'rate_limited' AND ts > ?1`

func (c *Core) attackers(ctx context.Context, _ *rpc.Call, req *rpc.AttackersReq) (*rpc.AttackersResp, error) {
	hours, err := attackWindow(req.Hours)
	if err != nil {
		return nil, err
	}
	q := strings.TrimSpace(req.Query)
	if len(q) > 45 || strings.ContainsAny(q, "%_\\") {
		return nil, rpc.Invalid("Từ khóa tìm không hợp lệ")
	}
	limit := req.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := max(req.Offset, 0)
	since := c.now().Add(-time.Duration(hours) * time.Hour).Unix()
	like := "%" + q + "%"

	out := &rpc.AttackersResp{Items: []rpc.AttackerRow{}}
	if err := c.db.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT ip) FROM (`+attackUnion+`) WHERE ip LIKE ?2`, since, like).Scan(&out.Total); err != nil {
		return nil, err
	}
	rows, err := c.db.QueryContext(ctx, `
SELECT ip, SUM(p), SUM(s), SUM(r), SUM(l), MIN(ts), MAX(ts) FROM (`+attackUnion+`)
WHERE ip LIKE ?2 GROUP BY ip
ORDER BY SUM(p) + SUM(s) + SUM(r) + SUM(l) DESC, MAX(ts) DESC LIMIT ?3 OFFSET ?4`, since, like, limit, offset)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r rpc.AttackerRow
		if err := rows.Scan(&r.IP, &r.Panel, &r.SSH, &r.Probes, &r.RateLimited, &r.FirstSeen, &r.LastSeen); err != nil {
			rows.Close()
			return nil, err
		}
		r.Total = r.Panel + r.SSH + r.Probes + r.RateLimited
		out.Items = append(out.Items, r)
	}
	rows.Close()
	for i := range out.Items {
		c.enrichAttacker(ctx, &out.Items[i], since)
	}
	return out, rows.Err()
}

// enrichAttacker adds the ban state, whether it is an administrator's
// address, and what it tried.
func (c *Core) enrichAttacker(ctx context.Context, r *rpc.AttackerRow, since int64) {
	r.Users, r.Paths = []string{}, []string{}
	key := validate.KeyOf(r.IP)
	var until int64
	var reason string
	var soft int
	if c.db.QueryRowContext(ctx, "SELECT until, reason, soft FROM bans WHERE ip = ? AND until > ?", key, c.now().Unix()).
		Scan(&until, &reason, &soft) == nil {
		r.Banned, r.BanUntil, r.BanReason, r.BanSoft = true, until, reason, soft == 1
	}
	r.Admin = c.knownAdminKey(ctx, key)

	add := func(list *[]string, v string) {
		v = strings.TrimSpace(v)
		if v == "" || len(*list) >= 8 {
			return
		}
		for _, x := range *list {
			if x == v {
				return
			}
		}
		*list = append(*list, v)
	}
	if rows, err := c.db.QueryContext(ctx,
		"SELECT DISTINCT username FROM login_attempts WHERE ip = ? AND ok = 0 AND ts > ? LIMIT 8", r.IP, since); err == nil {
		for rows.Next() {
			var u string
			if rows.Scan(&u) == nil {
				add(&r.Users, u)
			}
		}
		rows.Close()
	}
	if rows, err := c.db.QueryContext(ctx,
		`SELECT kind, detail FROM security_events WHERE ip = ? AND ts > ? AND kind IN ('ssh_fail', 'entrance_probe')
		 ORDER BY id DESC LIMIT 50`, r.IP, since); err == nil {
		for rows.Next() {
			var kind, detail string
			if rows.Scan(&kind, &detail) != nil {
				continue
			}
			if kind == "entrance_probe" {
				add(&r.Paths, detail)
				continue
			}
			if _, users, ok := strings.Cut(detail, "thử user: "); ok {
				for _, u := range strings.Split(users, ",") {
					add(&r.Users, u)
				}
			}
		}
		rows.Close()
	}
}

func (c *Core) attackerDetail(ctx context.Context, _ *rpc.Call, req *rpc.AttackerDetailReq) (*rpc.AttackerDetail, error) {
	addr, err := validate.IP(strings.TrimSpace(req.IP))
	if err != nil {
		return nil, rpc.Invalid("Địa chỉ IP không hợp lệ")
	}
	hours, err := attackWindow(req.Hours)
	if err != nil {
		return nil, err
	}
	ip := addr.String()
	since := c.now().Add(-time.Duration(hours) * time.Hour).Unix()
	out := &rpc.AttackerDetail{Row: rpc.AttackerRow{IP: ip}, Events: []rpc.AttackerEvent{}}
	_ = c.db.QueryRowContext(ctx, `
SELECT COALESCE(SUM(p), 0), COALESCE(SUM(s), 0), COALESCE(SUM(r), 0), COALESCE(SUM(l), 0), COALESCE(MIN(ts), 0), COALESCE(MAX(ts), 0)
FROM (`+attackUnion+`) WHERE ip = ?2`, since, ip).
		Scan(&out.Row.Panel, &out.Row.SSH, &out.Row.Probes, &out.Row.RateLimited, &out.Row.FirstSeen, &out.Row.LastSeen)
	out.Row.Total = out.Row.Panel + out.Row.SSH + out.Row.Probes + out.Row.RateLimited
	c.enrichAttacker(ctx, &out.Row, since)

	rows, err := c.db.QueryContext(ctx, `
SELECT ts, kind, detail, n FROM (
  SELECT ts, 'panel_fail' AS kind, username || ': ' || reason AS detail, 1 AS n, id * 2 AS o FROM login_attempts WHERE ip = ?1 AND ok = 0 AND ts > ?2
  UNION ALL
  SELECT ts, kind, detail, count, id * 2 + 1 FROM security_events WHERE ip = ?1 AND ts > ?2
) ORDER BY ts DESC, o DESC LIMIT 200`, ip, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e rpc.AttackerEvent
		if err := rows.Scan(&e.Time, &e.Kind, &e.Detail, &e.Count); err != nil {
			return nil, err
		}
		out.Events = append(out.Events, e)
	}
	return out, rows.Err()
}

// manualBan bans one address on every port for hours. It refuses the
// caller's own address and an administrator's.
func (c *Core) manualBan(ctx context.Context, call *rpc.Call, raw string, hours int, reason string) error {
	addr, err := validate.IP(strings.TrimSpace(raw))
	if err != nil {
		return rpc.Invalid("Địa chỉ IP không hợp lệ")
	}
	if hours < 1 || hours > 8760 {
		return rpc.Invalid("Thời gian chặn phải từ 1 đến 8760 giờ")
	}
	if addr.IsLoopback() || addr.IsUnspecified() {
		return rpc.Invalid("Không chặn được địa chỉ này")
	}
	key := validate.AddrKey(addr)
	if call != nil {
		if mine, err := netip.ParseAddr(call.ClientIP); err == nil && validate.AddrKey(mine.Unmap()) == key {
			return rpc.Invalid("Đây là IP hiện tại của bạn: chặn nó sẽ tự khóa bạn ngoài panel")
		}
	}
	if c.knownAdminKey(ctx, key) {
		return rpc.Invalid("IP này của quản trị viên (đã đăng nhập thành công trong 30 ngày qua), không chặn")
	}
	if n, ok := c.neverBanned(ctx, addr); ok {
		return rpc.Invalid("IP này nằm trong danh sách không bao giờ chặn" + n + ": hãy bỏ nó khỏi danh sách trước (Giám sát → Lưu lượng)")
	}
	reason = validate.Clip(strings.TrimSpace(reason), 120)
	if reason == "" {
		reason = "chặn thủ công"
	}
	d := time.Duration(hours) * time.Hour
	now := c.now()
	var count int
	if err := c.db.QueryRowContext(ctx, "SELECT count FROM bans WHERE ip = ?", key).Scan(&count); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := c.db.ExecContext(ctx,
		`INSERT INTO bans(ip, reason, until, count, created_at, soft, addr, scope) VALUES(?, ?, ?, ?, ?, 0, ?, 1)
		 ON CONFLICT(ip) DO UPDATE SET reason = excluded.reason, until = excluded.until, count = excluded.count,
		   soft = 0, addr = excluded.addr, scope = 1`,
		key, reason, now.Add(d).Unix(), count+1, now.Unix(), addr.String()); err != nil {
		return err
	}
	c.blocks.changed()
	if err := c.fw.Ban(ctx, addr, d, firewall.ScopeAll); err != nil {
		return dbFail(err)
	}
	c.recordEvent(ctx, addr.String(), "ban", fmt.Sprintf("%s; chặn %d giờ (thủ công)", reason, hours), 1)
	return nil
}

func (c *Core) firewallBan(ctx context.Context, call *rpc.Call, req *rpc.BanReq) (*rpc.Empty, error) {
	if err := c.manualBan(ctx, call, req.IP, req.Hours, req.Reason); err != nil {
		return nil, err
	}
	c.record(ctx, call, "firewall.ban", strings.TrimSpace(req.IP), fmt.Sprintf("%d giờ: %s", req.Hours, req.Reason), true)
	return &rpc.Empty{}, nil
}

func (c *Core) firewallBanMany(ctx context.Context, call *rpc.Call, req *rpc.BanManyReq) (*rpc.BanManyResp, error) {
	if len(req.IPs) == 0 || len(req.IPs) > 200 {
		return nil, rpc.Invalid("Chọn từ 1 đến 200 địa chỉ")
	}
	if req.Hours < 1 || req.Hours > 8760 {
		return nil, rpc.Invalid("Thời gian chặn phải từ 1 đến 8760 giờ")
	}
	out := &rpc.BanManyResp{Results: []rpc.BanResult{}}
	var done []string
	for _, ip := range req.IPs {
		r := rpc.BanResult{IP: validate.Clip(ip, 64)}
		if err := c.manualBan(ctx, call, ip, req.Hours, req.Reason); err != nil {
			r.Error = errText(err)
		} else {
			r.OK = true
			out.Done++
			done = append(done, r.IP)
		}
		out.Results = append(out.Results, r)
	}
	if out.Done > 0 {
		c.record(ctx, call, "firewall.ban", fmt.Sprintf("%d địa chỉ", out.Done),
			validate.Clip(fmt.Sprintf("%d giờ: %s; %s", req.Hours, req.Reason, strings.Join(done, ", ")), 500), true)
	}
	return out, nil
}

func (c *Core) firewallUnbanMany(ctx context.Context, call *rpc.Call, req *rpc.UnbanManyReq) (*rpc.BanManyResp, error) {
	if len(req.IPs) == 0 || len(req.IPs) > 200 {
		return nil, rpc.Invalid("Chọn từ 1 đến 200 địa chỉ")
	}
	out := &rpc.BanManyResp{Results: []rpc.BanResult{}}
	var done []string
	for _, ip := range req.IPs {
		r := rpc.BanResult{IP: validate.Clip(ip, 64)}
		key, err := validate.ParseKey(strings.TrimSpace(ip))
		if err != nil {
			r.Error = "Địa chỉ IP không hợp lệ"
		} else if found, err := removeBan(ctx, c.db, c.fw, key, c.now().Unix()); !found {
			r.Error = "Không bị chặn"
			if err != nil {
				r.Error = err.Error()
			}
		} else {
			r.OK = true
			out.Done++
			done = append(done, r.IP)
		}
		out.Results = append(out.Results, r)
	}
	if out.Done > 0 {
		c.record(ctx, call, "firewall.unban", fmt.Sprintf("%d địa chỉ", out.Done), validate.Clip(strings.Join(done, ", "), 500), true)
	}
	return out, nil
}

// errText is the user-facing message of an error.
func errText(err error) string {
	var e *rpc.Error
	if errors.As(err, &e) {
		return e.Message
	}
	return firstLineOf(err)
}
