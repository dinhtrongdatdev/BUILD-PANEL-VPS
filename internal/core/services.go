package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"vpanel/internal/config"
	"vpanel/internal/firewall"
	"vpanel/internal/rpc"
	"vpanel/internal/store"
	"vpanel/internal/sysinfo"
	"vpanel/internal/validate"
)

// ---- web tier bootstrap ----

func (c *Core) webConfig(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.WebConfig, error) {
	get := func(key string) (string, error) {
		v, ok, err := c.db.Setting(ctx, key)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", rpc.NewError(503, "not_ready", "Panel chưa được thiết lập")
		}
		return v, nil
	}
	port, err := get(store.KeyPanelPort)
	if err != nil {
		return nil, err
	}
	out := &rpc.WebConfig{SessionIdleSec: int(c.idleTimeout().Seconds())}
	if config.DevMode() {
		out.Listen = net.JoinHostPort("127.0.0.1", port)
	} else {
		out.Listen = ":" + port
	}
	if out.Entrance, err = get(store.KeyEntrance); err != nil {
		return nil, err
	}
	if out.GateKey, err = get(store.KeyGateKey); err != nil {
		return nil, err
	}
	if out.TLSCertPEM, err = get(store.KeyTLSCert); err != nil {
		return nil, err
	}
	if out.TLSKeyPEM, err = get(store.KeyTLSKey); err != nil {
		return nil, err
	}
	return out, nil
}

// ---- system ----

// watched lists the units shown on the dashboard. alt is a unit whose
// activity also counts (socket-activated services).
var watched = []struct{ name, unit, alt string }{
	{"Nginx", "nginx.service", ""},
	{"MariaDB", "mariadb.service", ""},
	{"Redis", "redis-server.service", "valkey-server.service"},
	{"SSH", "ssh.service", "ssh.socket"},
	{"Panel (web)", "vpanel-web.service", ""},
	{"Tường lửa", "vpanel-firewall.service", ""},
}

// parseUnitStates reads `systemctl show -p Id,LoadState,ActiveState ...`
// output: one blank-line-separated block per unit.
func parseUnitStates(out string) map[string]string {
	states := map[string]string{}
	for _, block := range strings.Split(out, "\n\n") {
		var id, load, active string
		for _, line := range strings.Split(block, "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
			if !ok {
				continue
			}
			switch k {
			case "Id":
				id = v
			case "LoadState":
				load = v
			case "ActiveState":
				active = v
			}
		}
		if id == "" {
			continue
		}
		switch {
		case load == "not-found" || load == "masked":
			states[id] = "absent"
		case active == "active" || active == "reloading" || active == "activating":
			states[id] = "active"
		case active == "failed":
			states[id] = "failed"
		default:
			states[id] = "inactive"
		}
	}
	return states
}

func (c *Core) services(ctx context.Context) []sysinfo.Service {
	c.svcMu.Lock()
	defer c.svcMu.Unlock()
	if c.svcCache != nil && time.Since(c.svcAt) < 5*time.Second {
		return c.svcCache
	}
	args := []string{"show", "-p", "Id,LoadState,ActiveState"}
	for _, w := range watched {
		args = append(args, w.unit)
		if w.alt != "" {
			args = append(args, w.alt)
		}
	}
	states := map[string]string{}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if res, err := c.run.Run(cctx, "systemctl", args...); err == nil {
		states = parseUnitStates(res.Stdout)
	}
	out := make([]sysinfo.Service, 0, len(watched))
	for _, w := range watched {
		st := states[w.unit]
		if st == "" {
			st = "absent"
		}
		if w.alt != "" && st != "active" && states[w.alt] == "active" {
			st = "active"
		}
		out = append(out, sysinfo.Service{Name: w.name, Unit: w.unit, State: st})
	}
	c.svcCache, c.svcAt = out, time.Now()
	return out
}

func (c *Core) overview(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.OverviewResp, error) {
	o := c.sampler.Overview(c.services(ctx))
	return &o, nil
}

func (c *Core) history(_ context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.HistoryResp, error) {
	h := c.sampler.History()
	return &h, nil
}

func (c *Core) tuning(_ context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.TuningResp, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return &rpc.TuningResp{Hardware: c.hw, Plan: c.plan}, nil
}

// ---- audit & login history ----

func pageLimit(n int) int {
	if n <= 0 || n > 200 {
		return 50
	}
	return n
}

func (c *Core) auditList(ctx context.Context, _ *rpc.Call, req *rpc.ListReq) (*rpc.AuditListResp, error) {
	limit := pageLimit(req.Limit)
	if len(req.Query) > 100 {
		return nil, rpc.Invalid("Từ khóa tìm kiếm quá dài")
	}
	rows, err := c.audit.List(ctx, req.Before, limit, req.Query)
	if err != nil {
		return nil, err
	}
	out := &rpc.AuditListResp{Items: make([]rpc.AuditEntry, 0, len(rows))}
	for _, r := range rows {
		out.Items = append(out.Items, rpc.AuditEntry{
			ID: r.ID, Time: r.Time, Actor: r.Actor, IP: r.IP, Action: r.Action,
			Target: r.Target, Detail: r.Detail, OK: r.OK,
		})
	}
	if len(rows) == limit {
		out.NextBefore = rows[len(rows)-1].ID
	}
	return out, nil
}

func (c *Core) auditVerify(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.AuditVerifyResp, error) {
	ok, count, broken, err := c.audit.Verify(ctx)
	if err != nil {
		return nil, err
	}
	return &rpc.AuditVerifyResp{OK: ok, Count: count, BrokenAt: broken}, nil
}

func (c *Core) loginsList(ctx context.Context, _ *rpc.Call, req *rpc.ListReq) (*rpc.LoginsListResp, error) {
	limit := pageLimit(req.Limit)
	q := "SELECT id, ts, ip, username, ok, reason, ua FROM login_attempts"
	args := []any{}
	if req.Before > 0 {
		q += " WHERE id < ?"
		args = append(args, req.Before)
	}
	q += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := c.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &rpc.LoginsListResp{Items: []rpc.LoginAttempt{}}
	for rows.Next() {
		var a rpc.LoginAttempt
		var ok int
		if err := rows.Scan(&a.ID, &a.Time, &a.IP, &a.Username, &ok, &a.Reason, &a.UserAgent); err != nil {
			return nil, err
		}
		a.OK = ok == 1
		out.Items = append(out.Items, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out.Items) == limit {
		out.NextBefore = out.Items[len(out.Items)-1].ID
	}
	return out, nil
}

// ---- firewall ----

// FirewallConfig loads the stored inbound policy.
func FirewallConfig(ctx context.Context, db *store.DB) (firewall.Config, bool, error) {
	var cfg firewall.Config
	v, ok, err := db.Setting(ctx, store.KeyFirewall)
	if err != nil || !ok {
		return cfg, false, err
	}
	if err := json.Unmarshal([]byte(v), &cfg); err != nil {
		return cfg, false, err
	}
	return cfg, true, nil
}

func (c *Core) firewallStatus(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.FirewallStatus, error) {
	out := &rpc.FirewallStatus{
		Active:   c.fw.Active(ctx),
		SSHPorts: []int{},
		WebPorts: []int{},
		Bans:     []rpc.Ban{},
	}
	cfg, ok, err := FirewallConfig(ctx, c.db)
	if err != nil {
		return nil, err
	}
	if ok {
		out.PanelPort = cfg.PanelPort
		if cfg.SSHPorts != nil {
			out.SSHPorts = cfg.SSHPorts
		}
		if cfg.WebPorts != nil {
			out.WebPorts = cfg.WebPorts
		}
	} else if v, found, _ := c.db.Setting(ctx, store.KeyPanelPort); found {
		out.PanelPort, _ = strconv.Atoi(v)
	}
	rows, err := c.db.QueryContext(ctx,
		"SELECT ip, reason, until, count FROM bans WHERE until > ? ORDER BY until DESC LIMIT 500", c.now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b rpc.Ban
		if err := rows.Scan(&b.IP, &b.Reason, &b.Until, &b.Count); err != nil {
			return nil, err
		}
		out.Bans = append(out.Bans, b)
	}
	return out, rows.Err()
}

// firewallBans lists the bans in force, a page at a time.
func (c *Core) firewallBans(ctx context.Context, _ *rpc.Call, req *rpc.BansReq) (*rpc.BansResp, error) {
	q := strings.TrimSpace(req.Query)
	if len(q) > 45 || strings.ContainsAny(q, "%_\\") {
		return nil, rpc.Invalid("Từ khóa tìm không hợp lệ")
	}
	limit := req.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := max(req.Offset, 0)
	now := c.now().Unix()
	out := &rpc.BansResp{Items: []rpc.Ban{}}
	if err := c.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bans WHERE until > ?", now).Scan(&out.All); err != nil {
		return nil, err
	}
	const where = " FROM bans WHERE until > ?1 AND (ip LIKE ?2 OR addr LIKE ?2 OR reason LIKE ?2)"
	like := "%" + q + "%"
	if err := c.db.QueryRowContext(ctx, "SELECT COUNT(*)"+where, now, like).Scan(&out.Total); err != nil {
		return nil, err
	}
	rows, err := c.db.QueryContext(ctx, "SELECT ip, reason, until, count, EXISTS(SELECT 1 FROM cf_rules WHERE ipkey = bans.ip AND own = 1)"+where+" ORDER BY until DESC, ip LIMIT ?3 OFFSET ?4",
		now, like, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b rpc.Ban
		if err := rows.Scan(&b.IP, &b.Reason, &b.Until, &b.Count, &b.AtCloudflare); err != nil {
			return nil, err
		}
		out.Items = append(out.Items, b)
	}
	return out, rows.Err()
}

// removeBan deletes the ban on key and lifts it at the firewall.
func removeBan(ctx context.Context, db *store.DB, fw *firewall.Manager, key string, now int64) (found bool, err error) {
	var addr string
	if err := db.QueryRowContext(ctx, "SELECT addr FROM bans WHERE ip = ? AND until > ?", key, now).Scan(&addr); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	// Keep the row, expired: the offence count survives (a repeat is banned
	// for longer) and cleared_at tells the counters to start afresh, so the
	// address is not banned again by the very events that were just forgiven.
	if _, err := db.ExecContext(ctx,
		`UPDATE bans SET until = ?, cleared_at = ?,
		   cleared_login_id = COALESCE((SELECT MAX(id) FROM login_attempts), 0),
		   cleared_event_id = COALESCE((SELECT MAX(id) FROM security_events), 0)
		 WHERE ip = ?`, now-1, now, key); err != nil {
		return false, err
	}
	if a, perr := validate.IP(addr); perr == nil {
		if err := fw.Unban(ctx, a); err != nil {
			return true, err
		}
	}
	return true, nil
}

func (c *Core) firewallUnban(ctx context.Context, call *rpc.Call, req *rpc.UnbanReq) (*rpc.Empty, error) {
	key, err := validate.ParseKey(req.IP)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	found, err := removeBan(ctx, c.db, c.fw, key, c.now().Unix())
	if !found && err == nil {
		return nil, rpc.ErrNotFound
	}
	if err != nil && !found {
		return nil, err
	}
	if err != nil {
		c.log.Warn("firewall unban failed", "key", key, "err", err)
	}
	c.blocks.changed()
	c.record(ctx, call, "firewall.unban", key, "", true)
	return &rpc.Empty{}, nil
}

// Unban is the rescue-CLI entry: it lifts a ban without a session. ip may be
// an address or a key as shown in the panel (an IPv6 /64).
func Unban(ctx context.Context, db *store.DB, fw *firewall.Manager, ip string) error {
	key, err := validate.ParseKey(ip)
	if err != nil {
		return err
	}
	_, err = removeBan(ctx, db, fw, key, time.Now().Unix())
	return err
}
