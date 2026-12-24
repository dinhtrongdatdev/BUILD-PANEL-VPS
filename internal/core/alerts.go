package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"vpanel/internal/health"
	"vpanel/internal/notify"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

// Alerts: the health page's problems, sent to the administrator over
// Telegram or by email. What was sent is kept with each incident, so that a
// restart of the panel neither repeats nor loses anything, and what could
// not be sent goes out once the network is back.

const (
	keyAlerts     = "alerts"
	keyAlertsBoot = "alerts.boot"
	alertsEvery   = 30 * time.Second
	// A warning has to last this long; what is critical goes out at once.
	alertAfter = 3 * time.Minute
	// A problem that comes back this soon after the last message has to
	// last alertAgainAfter first: one that comes and goes is not a message
	// every few minutes.
	alertQuiet      = 30 * time.Minute
	alertAgainAfter = 10 * time.Minute
	// A new sign during a problem already told: one message in this time.
	alertMore   = 10 * time.Minute
	alertRetry  = 2 * time.Minute
	alertLines  = 15
	alertClosed = "closed" // incidents.alerted once its end was told
)

// alertsConf is what is stored; the token and the password are sealed.
type alertsConf struct {
	rpc.AlertsConf
	Token string `json:"token_sealed"`
	Pass  string `json:"pass_sealed"`
}

// alertsState is how sending went last.
type alertsState struct {
	mu    sync.Mutex
	runMu sync.Mutex          // one look at a time
	told  map[int64]time.Time // when each open incident was last told, under runMu
	sent  int64
	err   string
	errAt time.Time
}

// sendTelegram and sendEmail are replaced in tests.
var (
	sendTelegram = notify.Telegram
	sendEmail    = notify.Email
)

func (c *Core) loadAlerts(ctx context.Context) alertsConf {
	a := alertsConf{AlertsConf: rpc.AlertsConf{Level: health.Warn, Resolved: true, SMTPPort: 587}}
	_, _ = c.db.SettingJSON(ctx, keyAlerts, &a)
	return a
}

func (c *Core) alertsView(a alertsConf) *rpc.AlertsConf {
	v := a.AlertsConf
	v.TelegramToken, v.SMTPPass = "", ""
	v.TelegramHasToken, v.SMTPHasPass = a.Token != "", a.Pass != ""
	c.alerts.mu.Lock()
	v.LastSent, v.LastError = c.alerts.sent, c.alerts.err
	c.alerts.mu.Unlock()
	return &v
}

func (c *Core) alertsGet(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.AlertsConf, error) {
	return c.alertsView(c.loadAlerts(ctx)), nil
}

var (
	reTelegramToken = regexp.MustCompile(`^[0-9]{5,20}:[A-Za-z0-9_-]{20,100}$`)
	reTelegramChat  = regexp.MustCompile(`^(?:-?[0-9]{1,20}|@[A-Za-z0-9_]{4,64})$`)
)

// mergeAlerts checks what the page sent; a secret left empty stays as it is.
func (c *Core) mergeAlerts(req rpc.AlertsConf, old alertsConf) (alertsConf, error) {
	a := alertsConf{AlertsConf: req, Token: old.Token, Pass: old.Pass}
	trim := func(ss ...*string) {
		for _, s := range ss {
			*s = strings.TrimSpace(*s)
		}
	}
	trim(&a.TelegramToken, &a.TelegramChat, &a.TelegramChatName, &a.SMTPHost, &a.SMTPUser, &a.EmailFrom, &a.EmailTo)
	seal := func(label, plain string, into *string) error {
		s, err := c.sealSecret(label, plain)
		if err == nil {
			*into = s
		}
		return err
	}
	if a.TelegramToken != "" {
		if !reTelegramToken.MatchString(a.TelegramToken) {
			return a, rpc.Invalid("Token của bot không đúng dạng (ví dụ 123456789:AAE…)")
		}
		if err := seal("alerts:telegram", a.TelegramToken, &a.Token); err != nil {
			return a, err
		}
	}
	if a.TelegramOn {
		if a.Token == "" {
			return a, rpc.Invalid("Hãy nhập token của bot Telegram")
		}
		if !reTelegramChat.MatchString(a.TelegramChat) {
			return a, rpc.Invalid("Hãy chọn nơi nhận trên Telegram")
		}
	}
	a.TelegramChatName = validate.Clip(a.TelegramChatName, 200)
	a.SMTPHost = strings.ToLower(a.SMTPHost)
	if a.SMTPPass != "" {
		if !validate.Printable(a.SMTPPass, 512) {
			return a, rpc.Invalid("Mật khẩu email không hợp lệ")
		}
		if err := seal("alerts:smtp", a.SMTPPass, &a.Pass); err != nil {
			return a, err
		}
	} else if a.Pass != "" && (a.SMTPHost != old.SMTPHost || a.SMTPPort != old.SMTPPort || a.SMTPUser != old.SMTPUser) {
		// The stored password goes to the server it was typed for only.
		if a.EmailOn && a.SMTPUser != "" {
			return a, rpc.Invalid("Máy chủ hoặc tài khoản gửi thư đã đổi: hãy nhập lại mật khẩu")
		}
		a.Pass = ""
	}
	if a.SMTPUser == "" {
		a.Pass = ""
	}
	if a.EmailOn {
		if err := notify.CheckEmail(c.emailConf(a, "")); err != nil {
			return a, rpc.Invalid(err.Error())
		}
		if a.SMTPUser != "" && a.Pass == "" {
			return a, rpc.Invalid("Hãy nhập mật khẩu của tài khoản gửi thư")
		}
	}
	if a.Level != health.Crit {
		a.Level = health.Warn
	}
	a.TelegramToken, a.SMTPPass, a.LastSent, a.LastError = "", "", 0, ""
	return a, nil
}

func (c *Core) emailConf(a alertsConf, pass string) notify.EmailConf {
	to := strings.FieldsFunc(a.EmailTo, func(r rune) bool { return r == ',' || r == ';' || r == ' ' })
	from := a.EmailFrom
	if from == "" {
		from = a.SMTPUser
	}
	return notify.EmailConf{Host: a.SMTPHost, Port: a.SMTPPort, User: a.SMTPUser, Pass: pass, From: from, To: to}
}

func (c *Core) alertsSet(ctx context.Context, call *rpc.Call, req *rpc.AlertsConf) (*rpc.AlertsConf, error) {
	c.alerts.runMu.Lock()
	defer c.alerts.runMu.Unlock()
	old := c.loadAlerts(ctx)
	a, err := c.mergeAlerts(*req, old)
	if err != nil {
		return nil, err
	}
	if !old.TelegramOn && !old.EmailOn {
		// What ended while alerts were off is not news.
		if _, err := c.db.ExecContext(ctx, "UPDATE incidents SET alerted = ? WHERE ended > 0 AND alerted <> ''", alertClosed); err != nil {
			return nil, err
		}
	}
	if err := c.db.SetSettingJSON(ctx, keyAlerts, a); err != nil {
		return nil, err
	}
	c.keepBoot(ctx) // only restarts from now on are news
	c.alerts.mu.Lock()
	c.alerts.err, c.alerts.errAt = "", time.Time{}
	c.alerts.mu.Unlock()
	var on []string
	if a.TelegramOn {
		on = append(on, "Telegram "+a.TelegramChat)
	}
	if a.EmailOn {
		on = append(on, "email "+a.EmailTo)
	}
	what := "tắt"
	if len(on) > 0 {
		what = strings.Join(on, ", ")
	}
	c.record(ctx, call, "alerts.set", "", what, true)
	return c.alertsView(a), nil
}

// alertsTest sends a message with what is in the form, saved or not.
func (c *Core) alertsTest(ctx context.Context, call *rpc.Call, req *rpc.AlertsTestReq) (*rpc.Empty, error) {
	in := req.AlertsConf
	in.TelegramOn, in.EmailOn = req.Channel == "telegram", req.Channel == "email"
	if !in.TelegramOn && !in.EmailOn {
		return nil, rpc.Invalid("Chọn Telegram hoặc email")
	}
	a, err := c.mergeAlerts(in, c.loadAlerts(ctx))
	if err != nil {
		return nil, err
	}
	_, err = c.deliverAlert(ctx, a, "Thử cảnh báo từ "+c.serverName(),
		"✅ "+c.serverName()+": gửi thử thành công.\nKhi có sự cố, panel sẽ báo ở đây.")
	c.record(ctx, call, "alerts.test", "", req.Channel, err == nil)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	return &rpc.Empty{}, nil
}

// alertsChats lists who has written to the bot, so that nobody has to look
// up the number of a chat.
func (c *Core) alertsChats(ctx context.Context, _ *rpc.Call, req *rpc.AlertsConf) (*rpc.AlertsChatsResp, error) {
	a, err := c.mergeAlerts(rpc.AlertsConf{TelegramToken: req.TelegramToken}, c.loadAlerts(ctx))
	if err != nil {
		return nil, err
	}
	if a.Token == "" {
		return nil, rpc.Invalid("Hãy nhập token của bot Telegram")
	}
	token, err := c.openSecret("alerts:telegram", a.Token)
	if err != nil {
		return nil, err
	}
	chats, bot, err := notify.TelegramChats(ctx, guardedClient(), token)
	if err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	out := &rpc.AlertsChatsResp{Bot: bot, Chats: []rpc.AlertsChat{}}
	for _, x := range chats {
		out.Chats = append(out.Chats, rpc.AlertsChat{ID: x.ID, Name: validate.Clip(x.Name, 200)})
	}
	return out, nil
}

func (c *Core) serverName() string {
	if c.hostname == "" {
		return "VPS"
	}
	return c.hostname
}

// deliverAlert sends to every channel that is on; it returns how many took
// the message and what the others said.
func (c *Core) deliverAlert(ctx context.Context, a alertsConf, subject, text string) (int, error) {
	ok, err := c.deliverEach(ctx, a, func(string) (string, string) { return subject, text })
	return len(ok), err
}

// deliverEach is deliverAlert with a message of its own for each channel
// ("telegram", "email"); an empty one is not sent.
func (c *Core) deliverEach(ctx context.Context, a alertsConf, message func(channel string) (subject, text string)) (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	var errs []error
	ok := map[string]bool{}
	did := func(name string, err error) {
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		} else {
			ok[strings.ToLower(name)] = true
		}
	}
	if _, text := message("telegram"); a.TelegramOn && text != "" {
		token, err := c.openSecret("alerts:telegram", a.Token)
		if err == nil {
			err = sendTelegram(ctx, guardedClient(), token, a.TelegramChat, text)
		}
		did("Telegram", err)
	}
	if subject, text := message("email"); a.EmailOn && text != "" {
		pass, err := "", error(nil)
		if a.Pass != "" {
			pass, err = c.openSecret("alerts:smtp", a.Pass)
		}
		if err == nil {
			err = sendEmail(ctx, guardedDialer(true), c.emailConf(a, pass), subject, text)
		}
		did("Email", err)
	}
	return ok, errors.Join(errs...)
}

// sendAlert delivers, and remembers how that went for the page. It fails
// only when no channel took the message.
func (c *Core) sendAlert(ctx context.Context, a alertsConf, subject, text string) error {
	_, err := c.sendEach(ctx, a, func(string) (string, string) { return subject, text })
	return err
}

func (c *Core) sendEach(ctx context.Context, a alertsConf, message func(channel string) (subject, text string)) (map[string]bool, error) {
	ok, err := c.deliverEach(ctx, a, message)
	c.alerts.mu.Lock()
	c.alerts.err, c.alerts.errAt = "", time.Time{}
	if err != nil {
		c.alerts.err, c.alerts.errAt = strings.ReplaceAll(err.Error(), "\n", "; "), c.now()
	}
	if len(ok) > 0 {
		c.alerts.sent = c.now().Unix()
	}
	c.alerts.mu.Unlock()
	if len(ok) > 0 {
		return ok, nil
	}
	return ok, err
}

// alertsError is what the health page says when nothing gets through.
func (c *Core) alertsError() string {
	c.alerts.mu.Lock()
	defer c.alerts.mu.Unlock()
	return c.alerts.err
}

func (c *Core) watchAlerts(ctx context.Context) {
	t := time.NewTicker(alertsEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := c.runAlerts(ctx); err != nil && ctx.Err() == nil {
			c.log.Warn("alert not sent", "err", err)
		}
		if err := c.runReports(ctx); err != nil && ctx.Err() == nil {
			c.log.Warn("report not sent", "err", err)
		}
		if err := c.tellGuard(ctx); err != nil && ctx.Err() == nil {
			c.log.Warn("alert not sent", "err", err)
		}
	}
}

type alertRow struct {
	id                                     int64
	key, level, place, title, value, state string
	link                                   string
	started, ended                         int64
	fresh                                  bool
	signs                                  []string // all met during the incident
	seen                                   openIncident
}

// runAlerts sends one message with everything that has to be told now.
func (c *Core) runAlerts(ctx context.Context) error {
	c.alerts.runMu.Lock()
	defer c.alerts.runMu.Unlock()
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
	c.mon.mu.Lock()
	ready, open := c.mon.loaded, maps.Clone(c.mon.open)
	c.mon.mu.Unlock()
	if !ready {
		return nil // nothing was checked yet since the panel started
	}
	rows, err := c.db.QueryContext(ctx, `SELECT id, key, level, place, title, value, alerted, started, ended, fresh, signs, link FROM incidents
		WHERE ended = 0 OR (alerted <> '' AND alerted <> ?) ORDER BY id`, alertClosed)
	if err != nil {
		return err
	}
	var all []alertRow
	for rows.Next() {
		var r alertRow
		var signs string
		if err := rows.Scan(&r.id, &r.key, &r.level, &r.place, &r.title, &r.value, &r.state, &r.started, &r.ended, &r.fresh, &signs, &r.link); err != nil {
			rows.Close()
			return err
		}
		_ = json.Unmarshal([]byte(signs), &r.signs)
		r.seen = open[r.key]
		all = append(all, r)
	}
	rows.Close()
	ignored := c.ignoredChecks(ctx, now)

	plan := c.loadPlan(ctx)
	quiet, resting := quietNow(plan.Quiet, now), c.maintained(ctx, now)
	only := map[string]string{} // the one channel of a rule
	for _, x := range plan.Rules {
		if x.Channel == "telegram" && a.TelegramOn || x.Channel == "email" && a.EmailOn {
			only[x.ID] = x.Channel
		}
	}

	var crit, warn, done []alertLine
	mark := map[int64]string{}
	by := map[int64]string{} // the one channel that tells it
	for _, r := range all {
		own := ruleID(r.key)
		target := ""
		if kind, name := targetOf(r.link, r.key); kind != "" {
			target = kind + ":" + name
		}
		// What is under maintenance, and in quiet hours what is not
		// critical, waits; it is told afterwards if it is still so.
		if resting(target) > 0 || quiet && r.level != health.Crit {
			continue
		}
		by[r.id] = only[own]
		if r.ended > 0 {
			mark[r.id] = alertClosed
			if a.Resolved && !ignored.has(r.key, r.level, r.signs) {
				done = append(done, alertLine{only[own], fmt.Sprintf("✅ %s: %s (kéo dài %s)", r.place, r.title, lasted(r.ended-r.started))})
			}
			continue
		}
		more := r.fresh && r.state != "" && now.Sub(c.alerts.told[r.id]) >= alertMore
		if (r.seen.id == r.id && ignored.has(r.key, r.seen.nowLvl, r.seen.now)) || (!health.Worse(r.level, orOK(r.state)) && !more) || (a.Level == health.Crit && r.level != health.Crit && own == "") {
			continue
		}
		age := now.Sub(time.Unix(r.started, 0))
		if r.level != health.Crit && age < alertAfter && own == "" { // a rule has its own minutes
			continue
		}
		if r.state == "" && age < alertAgainAfter && c.alertedLately(ctx, r, now) {
			continue
		}
		mark[r.id] = r.level
		line := r.place + ": " + r.title
		if r.value != "" {
			line += "\n    " + validate.Clip(r.value, 300)
		}
		if r.level == health.Crit {
			crit = append(crit, alertLine{only[own], "🔴 " + line})
		} else {
			warn = append(warn, alertLine{only[own], "🟡 " + line})
		}
	}
	boot := c.rebooted(ctx)
	if len(mark) == 0 && !boot {
		return nil
	}
	sent := map[string]bool{}
	if len(crit)+len(warn)+len(done) > 0 || boot {
		if sent, err = c.sendEach(ctx, a, func(channel string) (string, string) {
			return c.alertText(channel, crit, warn, done, boot)
		}); err != nil {
			return err
		}
	}
	for id, channel := range by {
		if channel != "" && !sent[channel] && len(sent) > 0 {
			delete(mark, id) // its only channel did not take it: again next time
		}
	}
	if boot {
		c.keepBoot(ctx)
	}
	if c.alerts.told == nil {
		c.alerts.told = map[int64]time.Time{}
	}
	for id, state := range mark {
		if c.alerts.told[id] = now; state == alertClosed {
			delete(c.alerts.told, id)
		}
	}
	return c.db.Tx(ctx, func(tx *sql.Tx) error {
		for id, state := range mark {
			if _, err := tx.ExecContext(ctx, "UPDATE incidents SET alerted = ?, fresh = 0, told = CASE WHEN told = 0 AND ? <> ? THEN ? ELSE told END WHERE id = ?",
				state, state, alertClosed, now.Unix(), id); err != nil {
				return err
			}
		}
		return nil
	})
}

// alertLine is a line of a message; channel "" = every one.
type alertLine struct{ channel, text string }

// alertText puts together what one channel is told; "" = nothing.
func (c *Core) alertText(channel string, crit, warn, done []alertLine, boot bool) (subject, text string) {
	pick := func(in []alertLine) (out []string) {
		for _, l := range in {
			if l.channel == "" || l.channel == channel {
				out = append(out, l.text)
			}
		}
		return out
	}
	bad, ok := append(pick(crit), pick(warn)...), pick(done)
	switch n := len(bad); {
	case n == 1:
		subject = strings.TrimSpace(strings.SplitN(strings.TrimLeft(bad[0], "🔴🟡 "), "\n", 2)[0])
	case n > 1:
		subject = fmt.Sprintf("%d sự cố", n)
	case len(ok) > 0:
		subject = "đã hết sự cố"
	case boot:
		subject = "VPS vừa khởi động lại"
	default:
		return "", ""
	}
	lines := append(bad, ok...)
	if len(lines) > alertLines {
		lines = append(lines[:alertLines:alertLines], fmt.Sprintf("… và %d mục khác, xem trang Sự cố.", len(lines)-alertLines))
	}
	if boot {
		lines = append([]string{"🔄 VPS vừa khởi động lại."}, lines...)
	}
	head := c.serverName() + ": " + subject
	return head, "🖥 " + head + "\n\n" + strings.Join(lines, "\n")
}

func orOK(level string) string {
	if level == "" {
		return health.OK
	}
	return level
}

func (c *Core) alertedLately(ctx context.Context, r alertRow, now time.Time) bool {
	var one int
	return c.db.QueryRowContext(ctx, "SELECT 1 FROM incidents WHERE key = ? AND id < ? AND alerted <> '' AND ended > ? LIMIT 1",
		r.key, r.id, now.Add(-alertQuiet).Unix()).Scan(&one) == nil
}

func lasted(sec int64) string {
	switch m := sec / 60; {
	case m < 1:
		return "dưới 1 phút"
	case m < 60:
		return fmt.Sprintf("%d phút", m)
	case m < 48*60:
		return fmt.Sprintf("%d giờ %d phút", m/60, m%60)
	default:
		return fmt.Sprintf("%d ngày", m/60/24)
	}
}

// ---- restarts of the server ----

var bootIDPath = "/proc/sys/kernel/random/boot_id"

func bootID() string {
	b, err := os.ReadFile(bootIDPath)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (c *Core) keepBoot(ctx context.Context) {
	if id := bootID(); id != "" {
		_ = c.db.SetSettingJSON(ctx, keyAlertsBoot, id)
	}
}

// rebooted tells whether the server started again since that was last told
// (or since alerts were set up).
func (c *Core) rebooted(ctx context.Context) bool {
	id := bootID()
	var old string
	ok, err := c.db.SettingJSON(ctx, keyAlertsBoot, &old)
	return id != "" && ok && err == nil && old != id
}
