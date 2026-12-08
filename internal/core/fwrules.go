package core

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"vpanel/internal/firewall"
	"vpanel/internal/rpc"
	"vpanel/internal/store"
)

// Editing the firewall from the Security page. A change is applied at once
// with the same safety net as the CLI: a systemd timer outside the panel
// puts the previous ruleset back unless the change is confirmed in time.
// The new policy is stored only when it is confirmed.

const (
	keyFirewallPending = "firewall.pending"
	fwConfirmWindow    = 2 * time.Minute
)

type pendingFirewall struct {
	Config firewall.Config `json:"config"`
	Until  int64           `json:"until"`
}

func toRPCRules(in []firewall.Rule) []rpc.FirewallRule {
	out := make([]rpc.FirewallRule, 0, len(in))
	for _, r := range in {
		out = append(out, rpc.FirewallRule{Proto: r.Proto, Port: r.Port, PortEnd: r.PortEnd, Source: r.Source, Comment: r.Comment})
	}
	return out
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func nonNilInts(s []int) []int {
	if s == nil {
		return []int{}
	}
	return s
}

// livePolicy is the confirmed policy, or the pending one while it waits.
func (c *Core) livePolicy(ctx context.Context) (cfg firewall.Config, pending *pendingFirewall, err error) {
	var p pendingFirewall
	found, err := c.db.SettingJSON(ctx, keyFirewallPending, &p)
	if err != nil {
		return cfg, nil, err
	}
	if found && c.fw.Pending() {
		return p.Config, &p, nil
	}
	if found {
		// Rolled back by the timer (or confirmed from the CLI): forget it.
		_, _ = c.db.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", keyFirewallPending)
	}
	cfg, _, err = FirewallConfig(ctx, c.db)
	return cfg, nil, err
}

func (c *Core) rulesView(ctx context.Context, call *rpc.Call) (*rpc.FirewallRules, error) {
	cfg, p, err := c.livePolicy(ctx)
	if err != nil {
		return nil, err
	}
	out := &rpc.FirewallRules{
		Active:       c.fw.Active(ctx),
		SSHPorts:     nonNilInts(cfg.SSHPorts),
		PanelPort:    cfg.PanelPort,
		WebPorts:     nonNilInts(cfg.WebPorts),
		SSHRateLimit: cfg.SSHRateLimit,
		PanelAllow:   nonNil(cfg.PanelAllow),
		Deny:         nonNil(cfg.Deny),
		Extra:        toRPCRules(cfg.Extra),
	}
	if call != nil {
		out.YourIP = call.ClientIP
	}
	if p != nil {
		out.Pending, out.PendingUntil = true, p.Until
	}
	return out, nil
}

func (c *Core) firewallRules(ctx context.Context, call *rpc.Call, _ *rpc.Empty) (*rpc.FirewallRules, error) {
	return c.rulesView(ctx, call)
}

// lockoutCheck refuses a policy that would cut off the address the change
// comes from.
func lockoutCheck(cfg firewall.Config, clientIP string) error {
	addr, err := netip.ParseAddr(clientIP)
	if err != nil || addr.IsLoopback() {
		return nil // through an SSH tunnel or the CLI: not ours to judge
	}
	addr = addr.Unmap()
	if len(cfg.PanelAllow) > 0 {
		ok := false
		for _, s := range cfg.PanelAllow {
			if p, err := netip.ParsePrefix(s); err == nil && p.Contains(addr) {
				ok = true
			}
		}
		if !ok {
			return rpc.Invalid("Danh sách IP được vào panel không có IP hiện tại của bạn (" + addr.String() + "): áp dụng sẽ tự khóa bạn ngoài panel. Hãy thêm IP của bạn vào danh sách.")
		}
	}
	for _, s := range cfg.Deny {
		if p, err := netip.ParsePrefix(s); err == nil && p.Contains(addr) {
			return rpc.Invalid("Danh sách chặn có " + s + ", chứa IP hiện tại của bạn (" + addr.String() + "): áp dụng sẽ tự chặn bạn.")
		}
	}
	return nil
}

func (c *Core) firewallApply(ctx context.Context, call *rpc.Call, req *rpc.FirewallApplyReq) (*rpc.FirewallRules, error) {
	if !c.fw.Available() {
		return nil, rpc.Invalid("Máy này chưa có nftables")
	}
	base, _, err := FirewallConfig(ctx, c.db)
	if err != nil {
		return nil, err
	}
	if len(base.SSHPorts) == 0 || base.PanelPort == 0 {
		return nil, rpc.Invalid("Tường lửa chưa được thiết lập (chạy vpanel setup)")
	}
	cfg := base // SSH ports and the panel port are not changed here
	cfg.WebPorts = req.WebPorts
	cfg.SSHRateLimit = req.SSHRateLimit
	cfg.PanelAllow = req.PanelAllow
	cfg.Deny = req.Deny
	cfg.Extra = nil
	for _, r := range req.Extra {
		cfg.Extra = append(cfg.Extra, firewall.Rule{Proto: r.Proto, Port: r.Port, PortEnd: r.PortEnd, Source: strings.TrimSpace(r.Source), Comment: r.Comment})
	}
	if len(cfg.Extra) > 200 || len(cfg.Deny) > 1000 || len(cfg.PanelAllow) > 200 || len(cfg.WebPorts) > 20 {
		return nil, rpc.Invalid("Quá nhiều luật")
	}
	cfg, err = cfg.Normalize()
	if err != nil {
		return nil, rpc.Invalid(strings.TrimPrefix(err.Error(), "firewall: "))
	}
	if err := lockoutCheck(cfg, call.ClientIP); err != nil {
		return nil, err
	}
	if err := c.fw.Apply(ctx, cfg, fwConfirmWindow); err != nil {
		c.record(ctx, call, "firewall.apply", "", firstLineOf(err), false)
		return nil, dbFail(err)
	}
	p := pendingFirewall{Config: cfg, Until: c.now().Add(fwConfirmWindow).Unix()}
	if err := c.db.SetSettingJSON(ctx, keyFirewallPending, p); err != nil {
		return nil, err
	}
	c.record(ctx, call, "firewall.apply", "", policySummary(cfg)+"; chờ xác nhận", true)
	return c.rulesView(ctx, call)
}

func policySummary(cfg firewall.Config) string {
	return fmt.Sprintf("web %v, %d luật mở port, %d IP được vào panel, %d IP bị chặn", cfg.WebPorts, len(cfg.Extra), len(cfg.PanelAllow), len(cfg.Deny))
}

func (c *Core) firewallConfirm(ctx context.Context, call *rpc.Call, _ *rpc.Empty) (*rpc.FirewallRules, error) {
	var p pendingFirewall
	found, err := c.db.SettingJSON(ctx, keyFirewallPending, &p)
	if err != nil {
		return nil, err
	}
	if !found || !c.fw.Pending() {
		_, _ = c.db.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", keyFirewallPending)
		return nil, rpc.Invalid("Không có thay đổi nào đang chờ xác nhận (có thể đã tự quay lại vì quá hạn)")
	}
	if err := c.fw.Confirm(ctx); err != nil {
		return nil, dbFail(err)
	}
	if err := c.db.SetSettingJSON(ctx, store.KeyFirewall, p.Config); err != nil {
		return nil, err
	}
	_, _ = c.db.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", keyFirewallPending)
	c.record(ctx, call, "firewall.confirm", "", policySummary(p.Config), true)
	return c.rulesView(ctx, call)
}

func (c *Core) firewallRollback(ctx context.Context, call *rpc.Call, _ *rpc.Empty) (*rpc.FirewallRules, error) {
	if err := c.fw.Rollback(ctx); err != nil {
		return nil, dbFail(err)
	}
	_, _ = c.db.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", keyFirewallPending)
	c.record(ctx, call, "firewall.rollback", "", "hoàn tác từ trang Bảo mật", true)
	return c.rulesView(ctx, call)
}
