package firewall

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"time"

	"vpanel/internal/config"
	"vpanel/internal/execx"
)

// rollbackUnit is the transient systemd timer that undoes an unconfirmed
// change. It runs outside the panel processes, so it fires even if the
// change cut the panel itself off.
const rollbackUnit = "vpanel-fw-rollback"

// Manager applies rulesets with nft and keeps the on-disk copy that is
// loaded at boot in step with the kernel.
type Manager struct {
	run   *execx.Runner
	paths config.Paths
	// SelfPath is the panel binary, invoked by the rollback timer.
	SelfPath string
}

func NewManager(run *execx.Runner, paths config.Paths) *Manager {
	return &Manager{run: run, paths: paths, SelfPath: "/usr/local/bin/vpanel"}
}

// Available reports whether nftables is installed.
func (m *Manager) Available() bool { return m.run.Has("nft") }

// Active reports whether the policy table is loaded in the kernel.
func (m *Manager) Active(ctx context.Context) bool {
	if !m.Available() {
		return false
	}
	_, err := m.run.Run(ctx, "nft", "list", "table", "inet", Table)
	return err == nil
}

// Pending reports whether a change is waiting for confirmation.
func (m *Manager) Pending() bool {
	_, err := os.Stat(m.paths.FirewallPrev())
	return err == nil
}

func writeFileAtomic(path, content string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Apply validates and loads the ruleset for cfg.
//
// With confirm > 0 the previous ruleset is kept and a timer is armed to put
// it back after that long unless Confirm is called first. With confirm == 0
// the change is final immediately.
func (m *Manager) Apply(ctx context.Context, cfg Config, confirm time.Duration) error {
	if !m.Available() {
		return errors.New("firewall: nftables chưa được cài")
	}
	script, err := Render(cfg)
	if err != nil {
		return err
	}
	cur := m.paths.Firewall()
	next := cur + ".new"
	prev := m.paths.FirewallPrev()
	if err := os.MkdirAll(m.paths.ConfDir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(next, []byte(script), 0o600); err != nil {
		return err
	}
	defer os.Remove(next)

	// Dry run: a syntax error must never reach the kernel.
	if _, err := m.run.Run(ctx, "nft", "-c", "-f", next); err != nil {
		return fmt.Errorf("firewall: ruleset không hợp lệ: %w", err)
	}

	// An unconfirmed earlier change is superseded; keep its rollback target.
	m.cancelTimer(ctx)
	if !m.Pending() {
		old, rerr := os.ReadFile(cur)
		if rerr != nil {
			old = []byte(RenderRemoval())
		}
		if err := writeFileAtomic(prev, string(old)); err != nil {
			return err
		}
	}

	if confirm > 0 {
		if _, err := m.run.Run(ctx, "systemd-run", "--quiet", "--collect",
			"--unit="+rollbackUnit,
			fmt.Sprintf("--on-active=%ds", int(confirm.Seconds())),
			m.SelfPath, "firewall", "rollback"); err != nil {
			os.Remove(prev)
			return fmt.Errorf("firewall: không đặt được hẹn giờ rollback: %w", err)
		}
	}

	if _, err := m.run.Run(ctx, "nft", "-f", next); err != nil {
		m.cancelTimer(ctx)
		os.Remove(prev)
		return fmt.Errorf("firewall: nạp ruleset thất bại: %w", err)
	}
	if err := os.Rename(next, cur); err != nil {
		return err
	}
	if confirm == 0 {
		os.Remove(prev)
	}
	return nil
}

func (m *Manager) cancelTimer(ctx context.Context) {
	if m.run.Has("systemctl") {
		_, _ = m.run.Run(ctx, "systemctl", "stop", rollbackUnit+".timer")
	}
}

// Confirm makes a pending change permanent.
func (m *Manager) Confirm(ctx context.Context) error {
	m.cancelTimer(ctx)
	if err := os.Remove(m.paths.FirewallPrev()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Rollback restores the ruleset saved before the pending change. It is what
// the timer runs, and is safe to call when nothing is pending.
func (m *Manager) Rollback(ctx context.Context) error {
	prev := m.paths.FirewallPrev()
	if _, err := os.Stat(prev); err != nil {
		return nil
	}
	if _, err := m.run.Run(ctx, "nft", "-f", prev); err != nil {
		return fmt.Errorf("firewall: rollback thất bại: %w", err)
	}
	return os.Rename(prev, m.paths.Firewall())
}

// Load applies the on-disk ruleset (used at boot and by the rescue CLI).
func (m *Manager) Load(ctx context.Context) error {
	if _, err := os.Stat(m.paths.Firewall()); err != nil {
		return nil
	}
	_, err := m.run.Run(ctx, "nft", "-f", m.paths.Firewall())
	return err
}

// Disable removes the policy table and makes that the boot-time state.
// It leaves the machine unfiltered; rescue use only.
func (m *Manager) Disable(ctx context.Context) error {
	m.cancelTimer(ctx)
	os.Remove(m.paths.FirewallPrev())
	if err := writeFileAtomic(m.paths.Firewall(), RenderRemoval()); err != nil {
		return err
	}
	return m.Load(ctx)
}

func banSet(a netip.Addr) string {
	if a.Is4() {
		return "ban4"
	}
	return "ban6"
}

// Ban drops all traffic from addr for d. The kernel expires the entry.
func (m *Manager) Ban(ctx context.Context, addr netip.Addr, d time.Duration) error {
	if !m.Available() {
		return nil
	}
	secs := int(d.Seconds())
	if secs < 1 {
		return nil
	}
	set := banSet(addr)
	// Re-adding an existing element does not refresh its timeout, so drop
	// any old entry first.
	_, _ = m.run.Run(ctx, "nft", "delete", "element", "inet", BanTable, set, "{", addr.String(), "}")
	_, err := m.run.Run(ctx, "nft", "add", "element", "inet", BanTable, set,
		"{", addr.String(), "timeout", fmt.Sprintf("%ds", secs), "}")
	return err
}

// Unban removes addr from the ban set. A missing entry is not an error.
func (m *Manager) Unban(ctx context.Context, addr netip.Addr) error {
	if !m.Available() {
		return nil
	}
	_, err := m.run.Run(ctx, "nft", "delete", "element", "inet", BanTable, banSet(addr), "{", addr.String(), "}")
	var ee *execx.ExitError
	if errors.As(err, &ee) && strings.Contains(ee.Stderr, "No such file or directory") {
		return nil
	}
	return err
}
