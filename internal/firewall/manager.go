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

// rollbackUnitPrefix names the transient systemd timers that undo an
// unconfirmed change. They run outside the panel processes, so they fire
// even if the change cut the panel itself off.
const rollbackUnitPrefix = "vpanel-fw-rollback"

// Manager applies rulesets with nft.
//
// Two files matter. nftables.nft is the confirmed policy: it is what loads
// at boot. nftables.nft.pending is a policy that is live in the kernel but
// not yet confirmed. Keeping the unconfirmed one out of the boot file means
// that a reboot (the usual move of someone who has locked themselves out and
// reached for the provider's console) always returns to the last confirmed
// policy, with or without the timer.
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
	_, err := os.Stat(m.paths.FirewallPending())
	return err == nil
}

func (m *Manager) timerFile() string { return m.paths.FirewallPending() + ".timer" }

func (m *Manager) timerName() string {
	b, err := os.ReadFile(m.timerFile())
	if err != nil {
		return ""
	}
	name := strings.TrimSpace(string(b))
	// The name goes onto a systemctl command line; accept only what we write.
	if !strings.HasPrefix(name, rollbackUnitPrefix+"-") || strings.ContainsAny(name, " \t\n/*?[") {
		return ""
	}
	return name
}

func (m *Manager) stopTimer(ctx context.Context, name string) {
	if name != "" && m.run.Has("systemctl") {
		_, _ = m.run.Run(ctx, "systemctl", "stop", name+".timer")
	}
}

func (m *Manager) timerActive(ctx context.Context) bool {
	name := m.timerName()
	if name == "" || !m.run.Has("systemctl") {
		return false
	}
	_, err := m.run.Run(ctx, "systemctl", "is-active", "--quiet", name+".timer")
	return err == nil
}

// restoreConfirmed puts the kernel back on the confirmed policy, or on no
// policy at all if none was ever confirmed.
func (m *Manager) restoreConfirmed(ctx context.Context) error {
	if _, err := os.Stat(m.paths.Firewall()); err == nil {
		_, err := m.run.Run(ctx, "nft", "-f", m.paths.Firewall())
		return err
	}
	_, err := m.run.RunInput(ctx, RenderRemoval(), "nft", "-f", "-")
	return err
}

// Apply validates and loads the ruleset for cfg.
//
// With confirm == 0 the change is final and becomes the boot policy.
//
// With confirm > 0 the ruleset is loaded but stays "pending": a timer puts
// the confirmed policy back after that long unless Confirm is called first.
// Nothing that already exists is given up until the new ruleset is actually
// in the kernel, so a failed Apply never cancels an earlier pending change's
// safety net.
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
	pending := m.paths.FirewallPending()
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
	oldTimer := m.timerName()

	if confirm <= 0 {
		if _, err := m.run.Run(ctx, "nft", "-f", next); err != nil {
			return fmt.Errorf("firewall: nạp ruleset thất bại: %w", err)
		}
		if err := os.Rename(next, cur); err != nil {
			return err
		}
		os.Remove(pending)
		os.Remove(m.timerFile())
		m.stopTimer(ctx, oldTimer)
		m.markLoaded(ctx)
		return nil
	}

	// Arm the new safety net first, under its own name, so the old one (if
	// any) keeps running until this change is really in place.
	unit := fmt.Sprintf("%s-%d", rollbackUnitPrefix, time.Now().UnixNano())
	if _, err := m.run.Run(ctx, "systemd-run", "--quiet", "--collect",
		"--unit="+unit,
		fmt.Sprintf("--on-active=%ds", int(confirm.Seconds())),
		// Timers are coalesced to the minute by default; a safety net that
		// may fire a minute late is not what the caller asked for.
		"--timer-property=AccuracySec=1s",
		m.SelfPath, "firewall", "rollback"); err != nil {
		return fmt.Errorf("firewall: không đặt được hẹn giờ rollback: %w", err)
	}
	if _, err := m.run.Run(ctx, "nft", "-f", next); err != nil {
		m.stopTimer(ctx, unit)
		return fmt.Errorf("firewall: nạp ruleset thất bại: %w", err)
	}
	if err := os.Rename(next, pending); err != nil {
		// Without the pending file the timer would have nothing to undo, so
		// undo it now rather than leave an unconfirmable ruleset live.
		_ = m.restoreConfirmed(ctx)
		m.stopTimer(ctx, unit)
		return err
	}
	_ = os.WriteFile(m.timerFile(), []byte(unit+"\n"), 0o600)
	if oldTimer != unit {
		m.stopTimer(ctx, oldTimer)
	}
	return nil
}

// Confirm makes the pending change the confirmed, boot-time policy.
func (m *Manager) Confirm(ctx context.Context) error {
	name := m.timerName()
	if m.Pending() {
		if err := os.Rename(m.paths.FirewallPending(), m.paths.Firewall()); err != nil {
			return err
		}
	}
	os.Remove(m.timerFile())
	m.stopTimer(ctx, name)
	m.markLoaded(ctx)
	return nil
}

// bootUnit is the systemd unit that loads the confirmed policy at boot.
const bootUnit = "vpanel-firewall.service"

// markLoaded tells systemd the confirmed policy is in place, so the boot
// unit shows as active now and not only after the next reboot. Starting it
// reloads the same file, which changes nothing in the kernel.
func (m *Manager) markLoaded(ctx context.Context) {
	if m.run.Has("systemctl") {
		_, _ = m.run.Run(ctx, "systemctl", "start", bootUnit)
	}
}

// Rollback discards the pending change and reloads the confirmed policy. It
// is what the timer runs, and is safe to call when nothing is pending.
func (m *Manager) Rollback(ctx context.Context) error {
	if !m.Pending() {
		return nil
	}
	if err := m.restoreConfirmed(ctx); err != nil {
		return fmt.Errorf("firewall: rollback thất bại: %w", err)
	}
	name := m.timerName()
	os.Remove(m.paths.FirewallPending())
	os.Remove(m.timerFile())
	// When the rollback is asked for by hand, the timer must not fire later:
	// it would undo whatever change is pending by then. (When the timer
	// itself runs this, stopping the already elapsed timer changes nothing.)
	m.stopTimer(ctx, name)
	return nil
}

// DropStalePending rolls back a pending change whose timer no longer exists.
// That happens after a reboot (the kernel is already on the confirmed
// policy and only the file is left over) or if the timer was lost some
// other way (the unconfirmed ruleset is still live and must not stay).
func (m *Manager) DropStalePending(ctx context.Context) error {
	if !m.Pending() || m.timerActive(ctx) {
		return nil
	}
	return m.Rollback(ctx)
}

// Load applies the confirmed ruleset (used by the rescue CLI; at boot the
// systemd unit calls nft on the same file directly).
func (m *Manager) Load(ctx context.Context) error {
	if _, err := os.Stat(m.paths.Firewall()); err != nil {
		return nil
	}
	_, err := m.run.Run(ctx, "nft", "-f", m.paths.Firewall())
	return err
}

func writeFileAtomic(path, content string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Disable removes the policy table and makes that the boot-time state.
// It leaves the machine unfiltered; rescue use only.
func (m *Manager) Disable(ctx context.Context) error {
	name := m.timerName()
	os.Remove(m.paths.FirewallPending())
	os.Remove(m.timerFile())
	m.stopTimer(ctx, name)
	if err := writeFileAtomic(m.paths.Firewall(), RenderRemoval()); err != nil {
		return err
	}
	return m.Load(ctx)
}

// Scope says how much a ban blocks.
type Scope int

const (
	// ScopePanel drops the address on the panel port only. It is the scope
	// for anything decided from what the web tier reports (failed logins,
	// probes): the web tier is the part most exposed to compromise, so a
	// ban it can cause must not reach further than the panel it already
	// controls. In particular it can never cut SSH.
	ScopePanel Scope = iota
	// ScopeAll drops the address on every port, including established
	// connections. Reserved for evidence the root tier observes itself.
	ScopeAll
)

func banSet(a netip.Addr, scope Scope) string {
	name := "pban"
	if scope == ScopeAll {
		name = "ban"
	}
	if a.Is4() {
		return name + "4"
	}
	return name + "6"
}

// Ban blocks addr for d within scope. The kernel expires the entry.
func (m *Manager) Ban(ctx context.Context, addr netip.Addr, d time.Duration, scope Scope) error {
	if !m.Available() {
		return nil
	}
	secs := int(d.Seconds())
	if secs < 1 {
		return nil
	}
	set := banSet(addr, scope)
	// Re-adding an existing element does not refresh its timeout, so drop
	// any old entry first.
	_, _ = m.run.Run(ctx, "nft", "delete", "element", "inet", BanTable, set, "{", addr.String(), "}")
	_, err := m.run.Run(ctx, "nft", "add", "element", "inet", BanTable, set,
		"{", addr.String(), "timeout", fmt.Sprintf("%ds", secs), "}")
	return err
}

// BanAll blocks many addresses for d on every port, in one change.
func (m *Manager) BanAll(ctx context.Context, addrs []netip.Addr, d time.Duration) error {
	if !m.Available() || len(addrs) == 0 || d < time.Second {
		return nil
	}
	_, err := m.run.RunInput(ctx, renderBans(addrs, int(d.Seconds())), "nft", "-f", "-")
	return err
}

// renderBans: an address that is there already keeps its old time when it is
// added, so each is added (or it could not be deleted), deleted and added.
func renderBans(addrs []netip.Addr, secs int) string {
	var b strings.Builder
	for _, a := range addrs {
		el := fmt.Sprintf("element inet %s %s { %s", BanTable, banSet(a, ScopeAll), a)
		fmt.Fprintf(&b, "add %s }\ndelete %s }\nadd %s timeout %ds }\n", el, el, el, secs)
	}
	return b.String()
}

// Unban removes addr from every ban set. A missing entry is not an error.
func (m *Manager) Unban(ctx context.Context, addr netip.Addr) error {
	if !m.Available() {
		return nil
	}
	var first error
	for _, scope := range []Scope{ScopePanel, ScopeAll} {
		_, err := m.run.Run(ctx, "nft", "delete", "element", "inet", BanTable, banSet(addr, scope), "{", addr.String(), "}")
		var ee *execx.ExitError
		if errors.As(err, &ee) && strings.Contains(ee.Stderr, "No such file or directory") {
			continue
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}
