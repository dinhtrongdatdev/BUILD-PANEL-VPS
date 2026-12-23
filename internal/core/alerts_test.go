package core

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vpanel/internal/notify"
	"vpanel/internal/rpc"
)

const testToken = "123456789:AAE-abcdefghijklmnopqrstuvwxyz"

func TestAlerts(t *testing.T) {
	h := newHarness(t)
	c, ctx := h.core, context.Background()
	oldT, oldE, oldB := sendTelegram, sendEmail, bootIDPath
	t.Cleanup(func() { sendTelegram, sendEmail, bootIDPath = oldT, oldE, oldB })
	bootIDPath = filepath.Join(t.TempDir(), "boot_id")
	os.WriteFile(bootIDPath, []byte("one\n"), 0o600)
	var sent, mails []string
	var fail error
	sendTelegram = func(_ context.Context, _ *http.Client, token, chat, text string) error {
		if token != testToken || chat != "42" {
			t.Errorf("sent to %q %q", token, chat)
		}
		if fail != nil {
			return fail
		}
		sent = append(sent, text)
		return nil
	}
	sendEmail = func(_ context.Context, _ *net.Dialer, e notify.EmailConf, subject, _ string) error {
		if e.Pass != "mail-pw" {
			t.Errorf("password %q", e.Pass)
		}
		mails = append(mails, subject)
		return nil
	}
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}
	disk := func(level string) []rpc.HealthCheck {
		return []rpc.HealthCheck{{Key: "disk:/", Where: "Ổ đĩa /", Title: "Sắp đầy", Level: level, Value: "91%"}}
	}
	run := func(want int, what string) string {
		t.Helper()
		sent = nil
		if err := c.runAlerts(ctx); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if len(sent) != want {
			t.Fatalf("%s: sent %q, want %d", what, sent, want)
		}
		if want == 0 {
			return ""
		}
		return sent[0]
	}
	at := func(d time.Duration) { h.now = h.now.Add(d) }

	if _, err := c.alertsSet(ctx, call, &rpc.AlertsConf{TelegramOn: true, TelegramChat: "42"}); err == nil {
		t.Fatal("no token accepted")
	}
	v, err := c.alertsSet(ctx, call, &rpc.AlertsConf{TelegramOn: true, TelegramToken: testToken, TelegramChat: "42", Level: "warn", Resolved: true})
	if err != nil || v.TelegramToken != "" || !v.TelegramHasToken {
		t.Fatalf("set: %+v %v", v, err)
	}
	if raw, _, _ := h.db.Setting(ctx, keyAlerts); strings.Contains(raw, "AAE-") {
		t.Fatalf("token stored in the clear: %s", raw)
	}

	// A warning waits; what is critical does not. Each is told once.
	c.trackIncidents(ctx, disk("warn"), h.now)
	run(0, "fresh warning")
	at(alertAfter)
	if s := run(1, "warning"); !strings.Contains(s, "🟡 Ổ đĩa /: Sắp đầy") || !strings.Contains(s, "91%") {
		t.Fatal(s)
	}
	run(0, "told already")
	c.trackIncidents(ctx, disk("crit"), h.now)
	if s := run(1, "worse"); !strings.Contains(s, "🔴") {
		t.Fatal(s)
	}

	// Nothing is lost while Telegram cannot be reached.
	at(time.Hour)
	c.trackIncidents(ctx, disk("ok"), h.now)
	c.trackIncidents(ctx, disk("ok"), h.now)
	fail = errors.New("no network")
	if c.runAlerts(ctx) == nil || c.alertsError() == "" {
		t.Fatal("failure not noticed")
	}
	fail = nil
	run(0, "right after a failure")
	at(alertRetry)
	if s := run(1, "over"); !strings.Contains(s, "✅ Ổ đĩa /") || !strings.Contains(s, "1 giờ") || c.alertsError() != "" {
		t.Fatal(s)
	}

	// It comes back at once: not told before it stays.
	c.trackIncidents(ctx, disk("crit"), h.now)
	run(0, "flapping")
	at(alertAgainAfter)
	run(1, "back for good")

	// Ignored problems are silent, until they get worse.
	c.trackIncidents(ctx, []rpc.HealthCheck{{Key: "web:x", Where: "X", Title: "T", Level: "warn"}}, h.now)
	c.mon.last = &rpc.HealthResp{Checks: []rpc.HealthCheck{{Key: "web:x", Where: "X", Title: "T", Level: "warn"}}}
	if _, err := c.healthIgnore(ctx, call, &rpc.HealthIgnoreReq{Keys: []string{"web:x"}, On: true, Hours: 24}); err != nil {
		t.Fatal(err)
	}
	at(alertAfter)
	run(0, "ignored")
	at(25 * time.Hour)
	run(1, "no longer ignored")

	// What was not known when it was ignored is told; so is its end.
	x := func(level string, signs ...string) {
		t.Helper()
		cs := []rpc.HealthCheck{{Key: "sec:x", Where: "Y", Title: "S", Value: strings.Join(signs, " "), Level: level, Signs: signs}}
		c.trackIncidents(ctx, cs, h.now)
		c.mon.last = &rpc.HealthResp{Checks: cs}
	}
	c.trackIncidents(ctx, nil, h.now)
	c.trackIncidents(ctx, nil, h.now)
	run(1, "the end of the one before")
	x("crit", "run:gs")
	run(1, "a sign")
	if _, err := c.healthIgnore(ctx, call, &rpc.HealthIgnoreReq{Keys: []string{"sec:x"}, On: true}); err != nil {
		t.Fatal(err)
	}
	at(time.Hour)
	x("crit", "run:gs")
	run(0, "the ignored sign")
	x("crit", "run:gs", "mining:")
	if s := run(1, "a new sign beside the ignored one"); !strings.Contains(s, "mining:") {
		t.Fatal(s)
	}
	x("crit", "run:gs", "mining:", "port:4444")
	run(0, "one more, minutes later")
	at(alertMore)
	run(1, "told in its turn")
	run(0, "told already")
	x("crit", "run:gs")
	at(alertMore)
	x("crit", "run:gs", "mining:")
	run(0, "a sign that comes and goes")
	x("ok")
	x("ok")
	if s := run(1, "the end of what was told"); !strings.Contains(s, "✅ Y") {
		t.Fatal(s)
	}

	// A restart of the server.
	os.WriteFile(bootIDPath, []byte("two\n"), 0o600)
	if s := run(1, "restart"); !strings.Contains(s, "khởi động lại") {
		t.Fatal(s)
	}
	run(0, "restart told")

	// Email: the password stays with the server it was given for.
	mail := rpc.AlertsConf{EmailOn: true, SMTPHost: "smtp.example.com", SMTPPort: 587, SMTPUser: "me@example.com", SMTPPass: "mail-pw", EmailTo: "you@example.com, two@example.com"}
	if v, err := c.alertsSet(ctx, call, &mail); err != nil || v.SMTPPass != "" || !v.SMTPHasPass {
		t.Fatalf("email: %+v %v", v, err)
	}
	mail.SMTPPass = ""
	if _, err := c.alertsTest(ctx, call, &rpc.AlertsTestReq{Channel: "email", AlertsConf: mail}); err != nil || len(mails) != 1 {
		t.Fatalf("test: %v %v", err, mails)
	}
	mail.SMTPHost = "smtp.evil.example"
	if _, err := c.alertsTest(ctx, call, &rpc.AlertsTestReq{Channel: "email", AlertsConf: mail}); err == nil || len(mails) != 1 {
		t.Fatal("password sent to another server")
	}
}

func TestHealthIgnore(t *testing.T) {
	h := newHarness(t)
	c, ctx := h.core, context.Background()
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}
	check := func(level string) []rpc.HealthCheck {
		return []rpc.HealthCheck{{Key: "k", Where: "W", Title: "T", Level: level}, {Key: "fine", Level: "ok"}}
	}
	flagged := func(level string) bool {
		cs := check(level)
		c.markIgnored(ctx, cs, h.now)
		return cs[0].Ignored
	}
	c.mon.last = &rpc.HealthResp{Checks: check("warn")}
	if _, err := c.healthIgnore(ctx, call, &rpc.HealthIgnoreReq{Keys: []string{"fine", "unknown"}, On: true}); err == nil {
		t.Fatal("only problems can be ignored")
	}
	c.mon.last = &rpc.HealthResp{Checks: check("warn")}
	if _, err := c.healthIgnore(ctx, call, &rpc.HealthIgnoreReq{Keys: []string{"k"}, On: true}); err != nil {
		t.Fatal(err)
	}
	if !flagged("warn") || flagged("crit") || flagged("ok") {
		t.Fatal("a warning is ignored, not what is worse")
	}
	more := check("warn")
	more[0].Signs = []string{"T", "mining:"}
	if c.markIgnored(ctx, more, h.now); more[0].Ignored {
		t.Fatal("a new sign is hidden by the ignored one")
	}
	if _, err := c.healthIgnore(ctx, call, &rpc.HealthIgnoreReq{Keys: []string{"k"}}); err != nil || flagged("warn") {
		t.Fatalf("watched again: %v", err)
	}
}

func TestSitesPause(t *testing.T) {
	h := newHarness(t)
	c, ctx := h.core, context.Background()
	call := &rpc.Call{Meta: rpc.Meta{ClientIP: "203.0.113.1"}}
	s, err := c.sitesCreate(ctx, call, &rpc.SiteSettings{Domains: []string{"a.example.com"}, Kind: "static"})
	if err != nil {
		t.Fatal(err)
	}
	conf := func() string {
		r, err := c.loadSite(ctx, s.Name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := c.renderSite(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	before := conf()
	v, err := c.sitesPause(ctx, call, &rpc.SitePauseReq{Name: s.Name, On: true})
	if err != nil || v.PausedAt == 0 {
		t.Fatalf("pause: %+v %v", v, err)
	}
	f := conf()
	if !strings.Contains(f, "return 503") || !strings.Contains(f, "Website đang bảo trì trong ít phút, vui lòng thử lại sau") || !strings.Contains(f, "acme-challenge") || !strings.Contains(f, "a.example.com") || strings.Contains(f, "/www/wwwroot/") {
		t.Fatal(f)
	}
	if _, err := c.sitesNginxSet(ctx, call, &rpc.SiteNginxSetReq{Name: s.Name}); err == nil {
		t.Fatal("nginx file changed while nginx cannot check it")
	}
	if v, err = c.sitesPause(ctx, call, &rpc.SitePauseReq{Name: s.Name}); err != nil || v.PausedAt != 0 || conf() != before {
		t.Fatalf("resume: %+v %v", v, err)
	}
	if _, err := c.sitesPause(ctx, call, &rpc.SitePauseReq{Name: s.Name, On: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.sitesDelete(ctx, call, &rpc.SiteDeleteReq{Name: s.Name}); err != nil {
		t.Fatal(err)
	}
	if c.sitePaused(ctx, s.Name) != 0 {
		t.Fatal("a new website of this name would start paused")
	}
}
