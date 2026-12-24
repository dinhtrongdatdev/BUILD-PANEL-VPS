// Package store owns the panel's SQLite database.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

type DB struct{ *sql.DB }

// Open opens (creating if needed) the database at path with owner-only
// permissions and applies pending migrations.
func Open(path string) (*DB, error) {
	// The DSN below is a file: URI, which has no notion of a relative path.
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	_ = os.Chmod(path, 0o600)

	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // Windows drive path -> file:///C:/...
	}
	u := url.URL{Scheme: "file", Path: p}
	// _txlock=immediate: a transaction takes the write lock when it begins,
	// so two writers queue on busy_timeout instead of failing halfway
	// through with a snapshot conflict.
	dsn := u.String() + "?_txlock=immediate&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)" +
		// After a burst of writes the WAL file is cut back to this size
		// rather than keeping its largest size for good.
		"&_pragma=journal_size_limit(16777216)"

	sdb, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// WAL lets readers run alongside the single writer; a few connections
	// are plenty for a panel and keep memory low.
	sdb.SetMaxOpenConns(4)
	// Keep every connection open between requests. Opening one is expensive
	// (it re-applies the pragmas and loses its prepared statements), and
	// with fewer idle slots than open ones the pool closes and reopens
	// connections on every burst.
	sdb.SetMaxIdleConns(4)
	db := &DB{sdb}
	if err := db.migrate(context.Background()); err != nil {
		sdb.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return db, nil
}

func (db *DB) migrate(ctx context.Context) error {
	var v int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	for i := v; i < len(migrations); i++ {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Checkpoint folds the write-ahead log into the database and truncates
// it, so it does not stay large after a burst of writes.
func (db *DB) Checkpoint(ctx context.Context) error {
	_, err := db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	return err
}

// Tx runs fn inside a transaction, rolling back on error.
func (db *DB) Tx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// ---- settings (key/value) ----

func (db *DB) Setting(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

func (db *DB) SetSetting(ctx context.Context, key, value string) error {
	_, err := db.ExecContext(ctx,
		"INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value",
		key, value)
	return err
}

// SettingJSON decodes a JSON setting into dst; found is false when unset.
func (db *DB) SettingJSON(ctx context.Context, key string, dst any) (found bool, err error) {
	v, ok, err := db.Setting(ctx, key)
	if err != nil || !ok {
		return false, err
	}
	return true, json.Unmarshal([]byte(v), dst)
}

func (db *DB) SetSettingJSON(ctx context.Context, key string, src any) error {
	b, err := json.Marshal(src)
	if err != nil {
		return err
	}
	return db.SetSetting(ctx, key, string(b))
}

// Setting keys.
const (
	KeyPanelPort    = "panel.port"
	KeyEntrance     = "panel.entrance"
	KeyGateKey      = "panel.gate_key"
	KeyTLSCert      = "panel.tls_cert"
	KeyTLSKey       = "panel.tls_key"
	KeySessionIdle  = "panel.session_idle_sec"
	KeyWatchSince   = "watch.since"       // when the panel began to keep watch_points
	KeyStepUp       = "panel.step_up_2fa" // "1": sensitive actions re-ask the 2FA code
	KeyHardware     = "tuner.hardware"
	KeyPlan         = "tuner.plan"
	KeyProfile      = "tuner.profile"
	KeyFirewall     = "firewall.config"
	KeySetupVersion = "setup.version"
)

var migrations = []string{
	`
CREATE TABLE settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
) WITHOUT ROWID;

CREATE TABLE users (
  id                INTEGER PRIMARY KEY,
  username          TEXT NOT NULL UNIQUE,
  pass_hash         TEXT NOT NULL,
  totp_secret       TEXT NOT NULL DEFAULT '',
  totp_pending      TEXT NOT NULL DEFAULT '',
  totp_enabled      INTEGER NOT NULL DEFAULT 0,
  totp_last_counter INTEGER NOT NULL DEFAULT 0,
  recovery          TEXT NOT NULL DEFAULT '[]',
  created_at        INTEGER NOT NULL,
  updated_at        INTEGER NOT NULL
);

CREATE TABLE sessions (
  hash           TEXT PRIMARY KEY,
  pub_id         TEXT NOT NULL UNIQUE,
  user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  stage          TEXT NOT NULL,
  ip             TEXT NOT NULL,
  ua             TEXT NOT NULL,
  created_at     INTEGER NOT NULL,
  last_seen      INTEGER NOT NULL,
  expires_at     INTEGER NOT NULL,
  elevated_until INTEGER NOT NULL DEFAULT 0,
  fails          INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;

CREATE TABLE audit (
  id        INTEGER PRIMARY KEY AUTOINCREMENT,
  ts        INTEGER NOT NULL,
  actor     TEXT NOT NULL,
  ip        TEXT NOT NULL,
  action    TEXT NOT NULL,
  target    TEXT NOT NULL,
  detail    TEXT NOT NULL,
  ok        INTEGER NOT NULL,
  prev_hash TEXT NOT NULL,
  hash      TEXT NOT NULL
);
CREATE INDEX audit_ts ON audit(ts);

CREATE TABLE login_attempts (
  id       INTEGER PRIMARY KEY AUTOINCREMENT,
  ts       INTEGER NOT NULL,
  ip       TEXT NOT NULL,
  username TEXT NOT NULL,
  ok       INTEGER NOT NULL,
  reason   TEXT NOT NULL,
  ua       TEXT NOT NULL
);
CREATE INDEX login_attempts_ip_ts ON login_attempts(ip, ts);

CREATE TABLE bans (
  ip         TEXT PRIMARY KEY,
  reason     TEXT NOT NULL,
  until      INTEGER NOT NULL,
  count      INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL
) WITHOUT ROWID;

CREATE TABLE security_events (
  id     INTEGER PRIMARY KEY AUTOINCREMENT,
  ts     INTEGER NOT NULL,
  ip     TEXT NOT NULL,
  kind   TEXT NOT NULL,
  detail TEXT NOT NULL,
  count  INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX security_events_ip_ts ON security_events(ip, ts);
`,
	// 2: a "soft" ban refuses sign-in from an address without firewalling it.
	`ALTER TABLE bans ADD COLUMN soft INTEGER NOT NULL DEFAULT 0;`,
	// 3: limits and bans work on a key (IPv4 address or IPv6 /64) rather than
	// a single address; bans remember the exact address that was firewalled;
	// accounts get their own second-factor lockout.
	`
ALTER TABLE login_attempts ADD COLUMN ipkey TEXT NOT NULL DEFAULT '';
CREATE INDEX login_attempts_key_ts ON login_attempts(ipkey, ts);
ALTER TABLE security_events ADD COLUMN ipkey TEXT NOT NULL DEFAULT '';
CREATE INDEX security_events_key_ts ON security_events(ipkey, ts);
ALTER TABLE bans ADD COLUMN addr TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN mfa_fails INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN mfa_window_start INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN mfa_locked_until INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN mfa_locks INTEGER NOT NULL DEFAULT 0;
`,
	// 4: lifting a ban keeps the row (so a repeat offender still escalates)
	// and records when, so that what happened before does not count again.
	`ALTER TABLE bans ADD COLUMN cleared_at INTEGER NOT NULL DEFAULT 0;`,
	// 5: "what happened before the ban was lifted" is tracked by row id, not
	// by clock second, so the order of events is exact.
	`
ALTER TABLE bans ADD COLUMN cleared_login_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE bans ADD COLUMN cleared_event_id INTEGER NOT NULL DEFAULT 0;
`,
	// 6: Go projects. settings is the JSON of rpc.ProjectSettings.
	`
CREATE TABLE projects (
  name       TEXT PRIMARY KEY,
  settings   TEXT NOT NULL,
  created_at INTEGER NOT NULL
) WITHOUT ROWID;
`,
	// 7: health. A ban's scope (0 = panel port, 1 = every port: decided from
	// what the core saw itself, such as SSH password guessing). Incidents are
	// periods during which a check was warn or crit. Metrics hold one row a
	// minute for the history charts.
	`
ALTER TABLE bans ADD COLUMN scope INTEGER NOT NULL DEFAULT 0;
CREATE TABLE incidents (
  id      INTEGER PRIMARY KEY AUTOINCREMENT,
  key     TEXT NOT NULL,
  level   TEXT NOT NULL,
  place   TEXT NOT NULL,
  title   TEXT NOT NULL,
  value   TEXT NOT NULL,
  started INTEGER NOT NULL,
  ended   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX incidents_open ON incidents(ended, key);
CREATE TABLE metrics (
  t         INTEGER PRIMARY KEY,
  cpu       REAL NOT NULL,
  mem       REAL NOT NULL,
  swap      REAL NOT NULL,
  load      REAL NOT NULL,
  disk      REAL NOT NULL,
  rx        REAL NOT NULL,
  tx        REAL NOT NULL,
  dread     REAL NOT NULL,
  dwrite    REAL NOT NULL,
  db_conns  REAL NOT NULL,
  redis_mem REAL NOT NULL,
  fails     REAL NOT NULL
);
`,
	// 8: websites. settings is rpc.SiteSettings, cert is rpc.SiteCert.
	`
CREATE TABLE sites (
  name       TEXT PRIMARY KEY,
  settings   TEXT NOT NULL,
  cert       TEXT NOT NULL DEFAULT '{}',
  created_at INTEGER NOT NULL
) WITHOUT ROWID;
`,
	// 9: a website's own nginx configuration (rpc.SiteNginx) and its last
	// saved versions.
	`
ALTER TABLE sites ADD COLUMN nginx TEXT NOT NULL DEFAULT '{}';
CREATE TABLE site_nginx_history (
  id   INTEGER PRIMARY KEY AUTOINCREMENT,
  site TEXT NOT NULL,
  ts   INTEGER NOT NULL,
  conf TEXT NOT NULL
);
CREATE INDEX site_nginx_history_site ON site_nginx_history(site, id);
`,
	// 10: scheduled tasks. settings is the JSON of rpc.TaskSettings; each
	// run keeps the tail of its output.
	`
CREATE TABLE tasks (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  settings   TEXT NOT NULL,
  enabled    INTEGER NOT NULL DEFAULT 1,
  next_run   INTEGER NOT NULL DEFAULT 0,
  last_run   INTEGER NOT NULL DEFAULT 0,
  last_state TEXT NOT NULL DEFAULT '',
  last_error TEXT NOT NULL DEFAULT '',
  last_ok    INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);
CREATE TABLE task_runs (
  id       INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id  INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  started  INTEGER NOT NULL,
  finished INTEGER NOT NULL DEFAULT 0,
  state    TEXT NOT NULL,
  trigger  TEXT NOT NULL,
  error    TEXT NOT NULL DEFAULT '',
  log      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX task_runs_task ON task_runs(task_id, id);
CREATE INDEX task_runs_state ON task_runs(state);
`,
	// 11: backups made by backup tasks, and the storages they are copied to.
	// A backup outlives its task (task_name keeps what it was called);
	// targets is the JSON list of storages holding a copy. config is the
	// JSON of the storage's settings, secrets included (root-only file).
	`
CREATE TABLE backups (
  id        INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id   INTEGER NOT NULL,
  task_name TEXT NOT NULL,
  kind      TEXT NOT NULL,
  database  TEXT NOT NULL DEFAULT '',
  name      TEXT NOT NULL UNIQUE,
  size      INTEGER NOT NULL,
  sha256    TEXT NOT NULL,
  created   INTEGER NOT NULL,
  local     INTEGER NOT NULL,
  targets   TEXT NOT NULL DEFAULT '[]'
);
CREATE INDEX backups_task ON backups(task_id, database, created);
CREATE TABLE backup_targets (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  name       TEXT NOT NULL,
  kind       TEXT NOT NULL,
  config     TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
`,
	// file_labels: the tags (JSON list) and note the administrator gave a
	// path in the file manager.
	`
CREATE TABLE file_labels (
  path    TEXT PRIMARY KEY,
  tags    TEXT NOT NULL DEFAULT '[]',
  note    TEXT NOT NULL DEFAULT '',
  updated INTEGER NOT NULL
);
`,
	// mariadb_passwords: the password of each MariaDB account the panel
	// created or last set, sealed with the key in ConfDir (never plain
	// text), so the database page can show it again.
	`
CREATE TABLE mariadb_passwords (
  user    TEXT PRIMARY KEY,
  sealed  TEXT NOT NULL,
  updated INTEGER NOT NULL
) WITHOUT ROWID;
`,
	// api_tokens: remote API keys (only their SHA-256 is kept); sites and
	// allow_ips are JSON lists that limit them. site_domains: customers'
	// names attached to a website through the API, each with its own
	// certificate (cert is rpc.SiteCert).
	`
CREATE TABLE api_tokens (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  name       TEXT NOT NULL,
  hash       TEXT NOT NULL UNIQUE,
  prefix     TEXT NOT NULL,
  sites      TEXT NOT NULL DEFAULT '[]',
  allow_ips  TEXT NOT NULL DEFAULT '[]',
  created_at INTEGER NOT NULL,
  last_used  INTEGER NOT NULL DEFAULT 0,
  last_ip    TEXT NOT NULL DEFAULT ''
);
CREATE TABLE site_domains (
  domain     TEXT PRIMARY KEY,
  site       TEXT NOT NULL,
  cert       TEXT NOT NULL DEFAULT '{}',
  created_at INTEGER NOT NULL,
  added_by   TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;
CREATE INDEX site_domains_site ON site_domains(site);
`,
	// alerted: the level last told to the administrator ("" = none,
	// "closed" = its end too).
	`ALTER TABLE incidents ADD COLUMN alerted TEXT NOT NULL DEFAULT '';`,
	// signs: everything found during the incident (JSON list); fresh: one of
	// them came up after the last message.
	`
ALTER TABLE incidents ADD COLUMN signs TEXT NOT NULL DEFAULT '[]';
ALTER TABLE incidents ADD COLUMN fresh INTEGER NOT NULL DEFAULT 0;
`,
	// bans.web: nginx refuses the address too, as it reaches the websites
	// through Cloudflare, where the firewall does not see it. site_hours:
	// each website's traffic hour by hour (traffic.HourStat); attack: an
	// address was suspected in that hour. traffic_suspects: addresses that
	// sent far more than visitors usually do.
	`
ALTER TABLE bans ADD COLUMN web INTEGER NOT NULL DEFAULT 0;
CREATE TABLE site_hours (
  site    TEXT NOT NULL,
  hour    INTEGER NOT NULL,
  minutes INTEGER NOT NULL,
  req_med INTEGER NOT NULL,
  req_p95 INTEGER NOT NULL,
  ip_p95  INTEGER NOT NULL,
  attack  INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (site, hour)
) WITHOUT ROWID;
CREATE TABLE traffic_suspects (
  site       TEXT NOT NULL,
  ipkey      TEXT NOT NULL,
  ip         TEXT NOT NULL,
  proxied    INTEGER NOT NULL,
  first      INTEGER NOT NULL,
  last       INTEGER NOT NULL,
  peak       INTEGER NOT NULL,
  ip_limit   INTEGER NOT NULL,
  level      INTEGER NOT NULL,
  reason     TEXT NOT NULL,
  PRIMARY KEY (site, ipkey)
) WITHOUT ROWID;
CREATE INDEX traffic_suspects_last ON traffic_suspects(last);
`,
	// Rules made at Cloudflare for banned addresses; own = 0: there was one
	// already, or Cloudflare did not take the address.
	`
CREATE TABLE cf_rules (
  conn    TEXT NOT NULL,
  zone    TEXT NOT NULL,
  ipkey   TEXT NOT NULL,
  rule_id TEXT NOT NULL,
  own     INTEGER NOT NULL,
  created INTEGER NOT NULL,
  PRIMARY KEY (zone, ipkey)
) WITHOUT ROWID;
`,
	// watch_points: what each website (kind 0) and project (kind 1) received
	// and used, a row per step seconds (60 for two days, 900 for thirty);
	// n: how many minutes a row covers, ms: the sum of the response times of
	// the requests counted in timed. cpu and mem are averages; -1 = unknown.
	// watch_days: minutes watched and minutes down; day: the server's own.
	`
CREATE TABLE watch_points (
  step  INTEGER NOT NULL,
  t     INTEGER NOT NULL,
  kind  INTEGER NOT NULL,
  name  TEXT NOT NULL,
  n     INTEGER NOT NULL,
  req   INTEGER NOT NULL,
  s4    INTEGER NOT NULL,
  s5    INTEGER NOT NULL,
  bytes INTEGER NOT NULL,
  ms    REAL NOT NULL,
  timed INTEGER NOT NULL,
  cpu   REAL NOT NULL,
  mem   REAL NOT NULL,
  PRIMARY KEY (step, t, kind, name)
) WITHOUT ROWID;
CREATE TABLE watch_days (
  kind    INTEGER NOT NULL,
  name    TEXT NOT NULL,
  day     INTEGER NOT NULL,
  minutes INTEGER NOT NULL,
  down    INTEGER NOT NULL,
  PRIMARY KEY (kind, name, day)
) WITHOUT ROWID;
`,
	// incidents.link: the page of what had the problem; detail, hint: what
	// the check said of it; told: when its first message went out.
	`
ALTER TABLE incidents ADD COLUMN link TEXT NOT NULL DEFAULT '';
ALTER TABLE incidents ADD COLUMN detail TEXT NOT NULL DEFAULT '';
ALTER TABLE incidents ADD COLUMN hint TEXT NOT NULL DEFAULT '';
ALTER TABLE incidents ADD COLUMN told INTEGER NOT NULL DEFAULT 0;
CREATE INDEX incidents_started ON incidents(started);
`,
	// The AI assistant. ai_messages.body is the JSON of what was looked at
	// and found; ai_usage counts what each day took.
	`
CREATE TABLE ai_chats (
  id      INTEGER PRIMARY KEY AUTOINCREMENT,
  title   TEXT NOT NULL,
  updated INTEGER NOT NULL
);
CREATE TABLE ai_messages (
  id    INTEGER PRIMARY KEY AUTOINCREMENT,
  chat  INTEGER NOT NULL REFERENCES ai_chats(id) ON DELETE CASCADE,
  role  TEXT NOT NULL,
  t     INTEGER NOT NULL,
  state TEXT NOT NULL,
  body  TEXT NOT NULL
);
CREATE INDEX ai_messages_chat ON ai_messages(chat, id);
CREATE TABLE ai_usage (
  day       INTEGER PRIMARY KEY,
  questions INTEGER NOT NULL DEFAULT 0,
  tin       INTEGER NOT NULL DEFAULT 0,
  tout      INTEGER NOT NULL DEFAULT 0,
  cost      REAL NOT NULL DEFAULT 0,
  priced    INTEGER NOT NULL DEFAULT 0
);
`,
}
