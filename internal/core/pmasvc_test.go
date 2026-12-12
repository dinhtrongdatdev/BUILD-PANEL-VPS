package core

import (
	"context"
	"strings"
	"testing"

	"vpanel/internal/firewall"
	"vpanel/internal/pma"
	"vpanel/internal/rpc"
	"vpanel/internal/store"
)

func TestPhpMyAdmin(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c := h.core
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}
	if err := c.db.SetSettingJSON(ctx, store.KeyFirewall, firewall.Config{SSHPorts: []int{22}, WebPorts: []int{80, 443},
		PanelPort: 23456, Extra: []firewall.Rule{{Proto: "tcp", Port: 9000, Comment: "app"}}}); err != nil {
		t.Fatal(err)
	}

	st, err := c.pmaStatus(ctx, call, &rpc.Empty{})
	if err != nil || st.Installed || st.Latest != pma.Version || len(st.PHPVersions) == 0 || st.DefaultPort != pma.DefaultPort ||
		!strings.Contains(st.Firewall, "8090") {
		t.Fatalf("before: %+v %v", st, err)
	}
	for _, v := range st.PHPVersions {
		if ok, _ := pma.PHPSupported(v); !ok {
			t.Fatalf("offered PHP %s", v)
		}
	}
	if _, err := c.pmaSettingsSet(ctx, call, &rpc.PMASettingsReq{PHP: "8.3", Port: 8090}); err == nil {
		t.Fatal("settings before install")
	}

	for name, bad := range map[string]rpc.PMAInstallReq{
		"old php":     {PHP: "5.6"},
		"no php":      {},
		"panel port":  {PHP: "8.3", Port: 23456},
		"ssh port":    {PHP: "8.3", Port: 22},
		"web port":    {PHP: "8.3", Port: 443},
		"taken port":  {PHP: "8.3", Port: 9000},
		"bad ip":      {PHP: "8.3", Allow: []string{"10.0.0.1 deny"}},
		"every ip":    {PHP: "8.3", Allow: []string{"::/0"}},
		"system port": {PHP: "8.3", Port: 81},
	} {
		if _, err := c.pmaInstall(ctx, call, &bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	j, err := c.pmaInstall(ctx, call, &rpc.PMAInstallReq{PHP: "8.3", Allow: []string{"203.0.113.9", "203.0.113.9"}})
	if err != nil {
		t.Fatal(err)
	}
	if r := h.waitJob(j.Job.ID); r.Job.State != "done" {
		t.Fatalf("install: %+v %v", r.Job, r.Lines)
	}
	st, _ = c.pmaStatus(ctx, call, &rpc.Empty{})
	if !st.Installed || st.PHP != "8.3" || st.Port != pma.DefaultPort || len(st.Allow) != 1 || len(st.Path) < 26 ||
		!strings.HasPrefix(st.Path, "/") || !strings.HasSuffix(st.Path, "/") {
		t.Fatalf("after: %+v", st)
	}
	stored, _ := c.pmaStored(ctx)
	if len(stored.Secret) != 32 || stored.Token == stored.Secret {
		t.Fatalf("secrets: %+v", stored)
	}
	// The release is already there: nothing to update.
	// In development the update runs again; it keeps the settings.
	if u, err := c.pmaInstall(ctx, call, &rpc.PMAInstallReq{PHP: "8.1", Port: 9999}); err == nil {
		h.waitJob(u.Job.ID)
	}
	if again, _ := c.pmaStored(ctx); again.Token != stored.Token || again.Port != stored.Port || again.PHP != stored.PHP {
		t.Fatalf("update changed the settings: %+v", again)
	}

	// Websites cannot take its name.
	if _, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Name: pma.SiteName, Domains: []string{"x.example.com"}, Kind: "static"}); err == nil {
		t.Fatal("a website took phpMyAdmin's name")
	}

	// Settings: same port stays allowed, a new path is drawn on request.
	old := st.Path
	st, err = c.pmaSettingsSet(ctx, call, &rpc.PMASettingsReq{PHP: "8.2", Port: pma.DefaultPort, NewPath: true})
	if err != nil || st.PHP != "8.2" || st.Path == old || len(st.Allow) != 0 {
		t.Fatalf("settings: %+v %v", st, err)
	}
	if _, err := c.pmaSettingsSet(ctx, call, &rpc.PMASettingsReq{PHP: "8.2", Port: 23456}); err == nil {
		t.Fatal("moved onto the panel's port")
	}
	if now, _ := c.pmaStored(ctx); now.Port != pma.DefaultPort || now.Secret != stored.Secret {
		t.Fatalf("a refused change was stored, or the secret changed: %+v", now)
	}
	st, err = c.pmaSettingsSet(ctx, call, &rpc.PMASettingsReq{PHP: "8.2", Port: 8443})
	if err != nil || st.Port != 8443 || !strings.Contains(st.Firewall, "8443") {
		t.Fatalf("port: %+v %v", st, err)
	}

	if _, err := c.pmaUninstall(ctx, call, &rpc.Empty{}); err != nil {
		t.Fatal(err)
	}
	if st, _ := c.pmaStatus(ctx, call, &rpc.Empty{}); st.Installed {
		t.Fatal("still installed")
	}
	if _, err := c.pmaUninstall(ctx, call, &rpc.Empty{}); err == nil {
		t.Fatal("removed twice")
	}
}

func TestPhpMyAdminFirewallRules(t *testing.T) {
	// The rules the panel adds are its own: other rules stay as they are.
	h := newHarness(t)
	ctx := context.Background()
	if err := h.core.pmaCheckPort(ctx, 9000, 0); err != nil {
		t.Fatalf("free port refused without a firewall: %v", err)
	}
	if err := h.db.SetSettingJSON(ctx, store.KeyFirewall, firewall.Config{SSHPorts: []int{22}, WebPorts: []int{80, 443}, PanelPort: 23456,
		Extra: []firewall.Rule{{Proto: "tcp", Port: 8090, Comment: pmaFWComment}, {Proto: "tcp", Port: 9000, PortEnd: 9010, Comment: "app"}}}); err != nil {
		t.Fatal(err)
	}
	if err := h.core.pmaCheckPort(ctx, 8090, 0); err != nil {
		t.Fatalf("its own rule blocks its port: %v", err)
	}
	if err := h.core.pmaCheckPort(ctx, 9005, 0); err == nil {
		t.Fatal("a port inside another rule's range was accepted")
	}
}

func TestPhpMyAdminMethodsAreGuarded(t *testing.T) {
	h := newHarness(t)
	m, _, _ := h.signIn()
	_, err := call[rpc.Empty, rpc.Empty](h, rpc.MPMAUninstall, m, &rpc.Empty{})
	wantCode(t, err, 403, "elevation_required")
	if _, err := call[rpc.Empty, rpc.PMAStatus](h, rpc.MPMA, m, &rpc.Empty{}); err != nil {
		t.Fatal(err)
	}
}
