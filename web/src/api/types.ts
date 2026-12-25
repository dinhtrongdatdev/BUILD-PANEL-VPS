// TypeScript mirror of the Go API contract (internal/rpc, internal/sysinfo,
// internal/tuner). Field names are the `json:"..."` tags; all timestamps are
// unix seconds.

export type Stage = 'totp' | 'enroll' | 'full'

// ---- auth ----

export interface StageResp {
  stage: Stage
}

export interface EnrollStartResp {
  secret: string
  otpauth_url: string
  issuer: string
  account: string
}

export interface EnrollConfirmResp {
  stage: Stage
  recovery_codes: string[]
}

export interface MeResp {
  username: string
  stage: Stage
  elevated_until: number
  totp_enabled: boolean
  recovery_left: number
  hostname: string
  version: string
  /** Sensitive actions ask for the 2FA code again after sign-in. */
  step_up: boolean
}

export interface ElevateResp {
  elevated_until: number
}

export interface StepUpResp {
  step_up: boolean
}

export interface ChangePasswordReq {
  old: string
  new: string
  code: string
}

export interface RecoveryCodesResp {
  recovery_codes: string[]
}

export interface SessionInfo {
  id: string
  ip: string
  user_agent: string
  created_at: number
  last_seen: number
  current: boolean
}

export interface SessionsResp {
  sessions: SessionInfo[]
}

// ---- system ----

export interface Host {
  hostname: string
  os: string
  kernel: string
  arch: string
  cpu_model: string
  cores: number
  boot_time: number
}

export interface Cpu {
  usage_pct: number
  load1: number
  load5: number
  load15: number
}

export interface Mem {
  total_mb: number
  used_mb: number
  available_mb: number
  cached_mb: number
  used_pct: number
  swap_total_mb: number
  swap_used_mb: number
}

export interface Disk {
  mount: string
  device: string
  fs: string
  total_gb: number
  used_gb: number
  free_gb: number
  used_pct: number
  inodes_used_pct: number
}

/** Rates are bytes per second. */
export interface Net {
  rx_bps: number
  tx_bps: number
  rx_bytes: number
  tx_bytes: number
}

/** Rates are bytes per second. */
export interface DiskIO {
  read_bps: number
  write_bps: number
}

export interface Proc {
  pid: number
  name: string
  user: string
  cpu_pct: number
  rss_mb: number
}

export type ServiceState = 'active' | 'inactive' | 'failed' | 'absent'

export interface Service {
  name: string
  unit: string
  state: ServiceState | (string & {})
}

export interface Overview {
  time: number
  uptime_sec: number
  host: Host
  cpu: Cpu
  mem: Mem
  disks: Disk[]
  net: Net
  disk_io: DiskIO
  procs: Proc[]
  services: Service[]
}

/** Columnar: every series has the same length as `t`. */
export interface History {
  step_sec: number
  t: number[]
  cpu: number[]
  mem: number[]
  load: number[]
  rx: number[]
  tx: number[]
  disk_read: number[]
  disk_write: number[]
}

// ---- the board: what the overview page watches ----

export type BoardRange = '1h' | '24h' | '7d' | '30d'

export interface BoardFigures {
  req: number | null
  err: number | null
  ms: number | null
  cpu: number | null
  mem: number | null
  disk: number | null
}

/** Columnar, like History; null = nothing was kept then. */
export interface Board {
  step_sec: number
  t: number[]
  /** requests per minute over all websites */
  req: (number | null)[]
  /** percent of the answers that were 5xx */
  err: (number | null)[]
  /** average response time */
  ms: (number | null)[]
  cpu: (number | null)[]
  mem: (number | null)[]
  disk: (number | null)[]
  /** the websites in the last five minutes (cpu, mem and disk: see Overview) */
  now: BoardFigures
  /** the same time yesterday */
  before: BoardFigures
  items: BoardItem[]
  events: BoardEvent[]
  /** when websites and projects began to be kept; 0 = not yet */
  since: number
}

/** A website or a project now. -1 = nothing to tell. */
export interface BoardItem {
  kind: 'site' | 'project'
  name: string
  title: string
  /** the website's kind (static, php, proxy, project) or the project's runtime (go, python, node) */
  type: string
  /** the project behind a website */
  project: string
  /** of a project: its websites */
  domains: string[]
  /** unknown: not opened by the panel (yet), such as a wildcard domain */
  state: 'ok' | 'warn' | 'crit' | 'paused' | 'stopped' | 'unknown'
  problem: string
  /** percent up on each of the last 30 days, today last */
  days: number[]
  up: number
  req: number
  err: number
  ms: number
  /** percent of one core */
  cpu: number
  mem_mb: number
  mem_max_mb: number
  /** under maintenance until then; 0 = not */
  maint: number
}

export interface BoardEvent {
  t: number
  kind: 'audit' | 'problem' | 'solved'
  action: string
  target: string
  detail: string
  actor: string
  level: string
  /** of the incident a "problem" or "solved" is about */
  id: number
}

/** One value per step_sec from t[0] on; null = nothing was kept then. */
export interface WatchSeries {
  step_sec: number
  t: number[]
  /** requests per minute */
  req: (number | null)[]
  /** percent of the answers */
  err4: (number | null)[]
  err5: (number | null)[]
  ms: (number | null)[]
  /** percent of one core */
  cpu: (number | null)[]
  /** MB */
  mem: (number | null)[]
}

export type WatchKind = 'site' | 'project'

export interface WatchUp {
  days: number
  /** -1 = not watched yet */
  up: number
  down_min: number
}

export interface WatchItem extends WatchSeries {
  item: BoardItem
  /** the project whose CPU and memory a website's lines are; "" = its own */
  used_by: string
  has_use: boolean
  mem_max_mb: number
  uptime: WatchUp[]
  events: BoardEvent[]
  incidents: Incident[]
  since: number
}

/** Who used the server over a time, the most CPU first. */
export interface WatchUsage {
  from: number
  to: number
  cores: number
  /** the whole server, percent */
  cpu: number | null
  mem: number | null
  load: number | null
  items: WatchUser[]
  since: number
}

export interface WatchUser {
  kind: WatchKind | 'service'
  name: string
  title: string
  type: string
  project: string
  domains: string[]
  req: number
  err: number
  ms: number
  /** how long its visitors waited for answers, all together */
  work_sec: number
  /** percent of one core; -1 = not known */
  cpu: number
  cpu_max: number
  mem_mb: number
}

export interface IncidentDetail extends Incident {
  detail: string
  hint: string
  link: string
  /** when its first message went out; 0 = none */
  told: number
  /** "" = the server or a service */
  kind: WatchKind | ''
  name: string
  sites: string[]
  project: string
  bad_req: number
  mem_max_mb: number
  series: WatchSeries
  host_cpu: (number | null)[]
  host_mem: (number | null)[]
  changes: BoardEvent[]
  events: BoardEvent[]
  usage: WatchUsage
  /** the same problem in the 30 days before */
  again: number
  has_log: boolean
  ignored: boolean
  resolved: boolean
}

export interface IncidentLog {
  from: number
  to: number
  entries: SystemLogEntry[]
}

export type RuleMetric = 'ms' | 'err' | 'req' | 'none' | 'cpu' | 'mem' | 'disk'

export interface AlertRule {
  /** "" = a new one */
  id: string
  on: boolean
  metric: RuleMetric
  /** sites, projects, vps, site:<name>, project:<name> */
  scope: string
  value: number
  minutes: number
  level: 'warn' | 'crit'
  /** "" = every channel that is on */
  channel: '' | 'telegram' | 'email'
}

export interface Maintenance {
  id: string
  /** site:<name>, project:<name>; none = everything */
  targets: string[]
  from: number
  until: number
  note: string
}

export type AIProvider = 'openai' | 'openrouter' | 'gemini' | 'other'

export interface AIUsage {
  questions: number
  in: number
  out: number
  /** USD; only when priced */
  cost: number
  priced: boolean
}

export interface AIConf {
  on: boolean
  provider: AIProvider
  base: string
  /** sent only when typed; never comes back */
  key?: string
  has_key: boolean
  model: string
  logs: boolean
  limit: number
  limit_usd: number
  used: AIUsage
}

export interface AIChat {
  id: number
  title: string
  updated: number
  running: boolean
}

export interface AIChart {
  title: string
  unit: string
  rows?: { label: string; value: number }[]
  t?: number[]
  v?: (number | null)[]
}

export interface AIFinding {
  level: HealthLevel
  area: 'site' | 'project' | 'database' | 'security' | 'server'
  name: string
  /** a website's domain, a project's name */
  label: string
  title: string
  detail: string
  steps: string[]
  link: string
  chart: AIChart | null
}

export interface AIMessage {
  id: number
  role: 'user' | 'assistant'
  text: string
  time: number
  state: 'running' | 'done' | 'stopped' | 'error'
  error: string
  steps: { label: string; ok: boolean }[]
  findings: AIFinding[]
  model: string
  sec: number
  used: AIUsage
}

export interface AIChatFull extends AIChat {
  messages: AIMessage[]
  /** today, all conversations */
  used: AIUsage
}

export interface AlertPlan {
  rules: AlertRule[]
  quiet: { on: boolean; from: string; to: string }
  maintenance: Maintenance[]
  daily: boolean
  weekly: boolean
  /** 0 = Sunday */
  weekday: number
  hour: number
  /** the server's clock */
  now: number
  zone: string
  /** hh:mm there */
  clock: string
  /** those that are on */
  channels: ('telegram' | 'email')[]
}

export type ReportKind = 'daily' | 'weekly'

// ---- health: problems, attacks, history, incidents ----
// The core re-evaluates every check once a minute.

/** info is neutral (worth knowing, nothing to fix); warn and crit are problems. */
export type HealthLevel = 'ok' | 'info' | 'warn' | 'crit'

export type HealthGroup = 'system' | 'services' | 'mariadb' | 'redis' | 'web' | 'security'

export interface HealthCheck {
  key: string
  group: HealthGroup | (string & {})
  /** the place, for display: "Ổ đĩa /", "MariaDB", "Project shop" */
  where: string
  title: string
  level: HealthLevel | (string & {})
  value: string
  detail: string
  /** what to do about it */
  hint: string
  /** panel route where it can be dealt with ("/apps/mariadb", "/security"); "" = none */
  link: string
  /** a repair the panel can run itself ("Chạy ngay"); null when there is none */
  fix: HealthFix | null
  /** when the current problem started; 0 when ok */
  since: number
  /** the incident it opened; 0 = none */
  incident: number
  /** the administrator chose to ignore it (until; 0 = until it is watched again) */
  ignored: boolean
  ignored_until: number
}

/** Where problems are sent. The secrets only go out (empty = keep the stored one). */
export interface AlertsConf {
  telegram_on: boolean
  telegram_token: string
  telegram_has_token: boolean
  telegram_chat: string
  telegram_chat_name: string
  email_on: boolean
  smtp_host: string
  smtp_port: number
  smtp_user: string
  smtp_pass: string
  smtp_has_pass: boolean
  /** '' = smtp_user */
  email_from: string
  /** separated by commas */
  email_to: string
  level: 'warn' | 'crit'
  resolved: boolean
  last_sent: number
  last_error: string
}

export interface AlertsChat {
  id: string
  name: string
}

/** A repair from the core's fixed list: `id` is sent back, `command` is shown. */
export interface HealthFix {
  id: string
  command: string
  /** asked before running, when set */
  confirm?: string
}

/** One address that failed to sign in or probed the panel (last 24 hours). */
export interface Attacker {
  ip: string
  /** failed panel sign-ins */
  panel: number
  /** failed SSH connections */
  ssh: number
  /** requests for paths that do not exist */
  probes: number
  banned: boolean
  last_seen: number
}

/** Counts cover the last 24 hours, except `bans` (active now). */
export interface Attacks {
  panel_fails: number
  ssh_fails: number
  probes: number
  bans: number
  new_bans: number
  /** worst first */
  top: Attacker[]
  /** sshd still accepts passwords */
  ssh_password_auth: boolean
}

export interface HealthResp {
  checked_at: number
  /** worst level of all checks */
  level: HealthLevel | (string & {})
  /** worst first */
  checks: HealthCheck[]
  attacks: Attacks
}

/** A period during which a check was warn or crit. */
export interface Incident {
  id: number
  key: string
  /** the worst level reached */
  level: HealthLevel | (string & {})
  where: string
  title: string
  value: string
  started: number
  /** 0 = still ongoing */
  ended: number
}

export interface IncidentsResp {
  incidents: Incident[]
}

export type HealthRange = '6h' | '24h' | '7d' | '30d'

/**
 * Columnar: every series has the same length as `t`, one point per
 * `step_sec`. Rates are bytes per second; `fails` counts failed sign-ins
 * (panel and SSH) per point; `db_conns` and `redis_mem` (percent of Redis's
 * memory limit) are -1 while the service is not installed.
 */
export interface HealthHistory {
  step_sec: number
  t: number[]
  cpu: number[]
  mem: number[]
  swap: number[]
  load: number[]
  /** root filesystem, percent used */
  disk: number[]
  rx: number[]
  tx: number[]
  disk_read: number[]
  disk_write: number[]
  db_conns: number[]
  redis_mem: number[]
  fails: number[]
}

// ---- tuning ----

export interface Hardware {
  cores: number
  mem_total_mb: number
  swap_total_mb: number
  disk_total_gb: number
  disk_free_gb: number
  rotational: boolean
}

export type TuningProfile = 'balanced' | 'db' | 'app'

export interface TuningPlan {
  profile: TuningProfile | (string & {})
  mariadb: {
    buffer_pool_mb: number
    log_file_mb: number
    max_connections: number
    tmp_table_mb: number
    table_open_cache: number
    thread_cache_size: number
    io_capacity: number
    io_capacity_max: number
    performance_schema: boolean
  }
  nginx: {
    worker_processes: number
    worker_connections: number
    rlimit_nofile: number
    ssl_session_cache_mb: number
  }
  php_fpm: {
    max_children: number
    idle_timeout_sec: number
  }
  go_app: {
    memory_high_mb: number
    memory_max_mb: number
    gomemlimit_mb: number
    cpu_quota_pct: number
    limit_nofile: number
  }
  panel: {
    argon2_memory_kib: number
    argon2_time: number
    argon2_threads: number
    core_mem_limit_mb: number
    web_mem_limit_mb: number
  }
  kernel: {
    somaxconn: number
    file_max: number
    swappiness: number
    swapfile_mb: number
    bbr: boolean
  }
  journald: {
    system_max_use_mb: number
  }
}

/** The swap of the VPS and, when it has none, what can be created. */
export interface SwapStatus {
  total_mb: number
  mem_mb: number
  /** free disk space */
  free_mb: number
  /** 0 when there is swap already or `reason` says why there can be none */
  suggest_mb: number
  sizes: number[]
  reason: string
  job: Job | null
}

export interface TuningResp {
  hardware: Hardware
  plan: TuningPlan
}

// ---- audit & login history ----

export interface ListParams {
  before?: number
  limit?: number
  q?: string
}

export interface Page<T> {
  items: T[]
  /** 0 = no more rows */
  next_before: number
}

export interface AuditEntry {
  id: number
  time: number
  actor: string
  ip: string
  action: string
  target: string
  detail: string
  ok: boolean
}

export interface AuditVerifyResp {
  ok: boolean
  count: number
  broken_at: number
}

export interface LoginAttempt {
  id: number
  time: number
  ip: string
  username: string
  ok: boolean
  reason: string
  user_agent: string
}

// ---- firewall ----

export interface Ban {
  ip: string
  reason: string
  until: number
  count: number
  /** refused at Cloudflare as well (firewallBans only) */
  at_cloudflare?: boolean
}

export interface BansParams {
  /** part of the address or of the reason */
  q?: string
  limit?: number
  offset?: number
}

/** `total` matches the search (for paging); `all` is every ban in force. */
export interface BansResp {
  total: number
  all: number
  items: Ban[]
}

export interface FirewallStatus {
  active: boolean
  panel_port: number
  ssh_ports: number[]
  web_ports: number[]
  bans: Ban[]
}

export type FirewallProto = 'tcp' | 'udp'

/** An extra inbound allow rule: `proto` port[-port_end] from `source`. */
export interface FirewallRule {
  proto: FirewallProto | (string & {})
  port: number
  /** last port of a range; 0 = a single port */
  port_end: number
  /** address or CIDR; "" = anyone */
  source: string
  /** shown in the panel only (at most 80 characters) */
  comment: string
}

/** The editable part of the firewall policy (body of POST /api/firewall/rules). */
export interface FirewallRulesSet {
  web_ports: number[]
  /** at most 12 new SSH connections a minute per address */
  ssh_rate_limit: boolean
  /** addresses/CIDRs allowed to reach the panel port; [] = everyone */
  panel_allow: string[]
  /** addresses/CIDRs dropped on every port, permanently */
  deny: string[]
  extra: FirewallRule[]
}

/**
 * The whole policy. `ssh_ports` and `panel_port` are shown, not edited here.
 * With `pending` the last change is live but rolls back by itself at
 * `pending_until` unless it is confirmed.
 */
export interface FirewallRules extends FirewallRulesSet {
  active: boolean
  ssh_ports: number[]
  panel_port: number
  /** the caller's address as the server sees it */
  your_ip: string
  pending: boolean
  pending_until: number
}

/** Bans one address on every port for `hours` (1-8760). */
export interface FirewallBanReq {
  ip: string
  hours: number
  reason: string
}

/** Bans up to 200 addresses on every port for `hours` (1-8760); needs 2FA. */
export interface FirewallBanManyReq {
  ips: string[]
  hours: number
  reason: string
}

/** What happened to one address of a ban-many / unban-many; `error` explains a refusal. */
export interface FirewallBulkResult {
  ip: string
  ok: boolean
  error: string
}

export interface FirewallBulkResp {
  /** how many addresses were banned (unbanned) */
  done: number
  results: FirewallBulkResult[]
}

// ---- attacking addresses (Security page) ----

/** The window of GET /api/security/attackers, in hours. */
export type AttackerHours = 1 | 24 | 168 | 720

export interface AttackersParams {
  hours: AttackerHours
  /** part of an address */
  q?: string
  /** 1-200 */
  limit: number
  offset: number
}

/** One address that failed to sign in or probed the server in the window. */
export interface AttackerRow {
  ip: string
  /** failed panel sign-ins */
  panel: number
  /** failed SSH connections */
  ssh: number
  /** requests for the panel without the secret path */
  probes: number
  /** requests refused for coming too fast */
  rate_limited: number
  total: number
  first_seen: number
  last_seen: number
  /** a ban is in force until `ban_until` */
  banned: boolean
  ban_until: number
  ban_reason: string
  /** sign-in refused but not firewalled (an administrator's address) */
  ban_soft: boolean
  /** the administrator signed in from here in the last 30 days: the server refuses to ban it */
  admin: boolean
  /** user names tried (at most 8) */
  users: string[]
  /** paths probed (at most 8) */
  paths: string[]
}

/**
 * An automatic-ban rule: `fails` failures within `window` minutes ban the
 * address for `ban` minutes; each repeat offence is banned for longer (4×,
 * 24×, then 96× `ban`, at most 30 days).
 */
export interface GuardRule {
  fails: number
  window: number
  ban: number
}

/** 1-3 rules for each kind of attack; when several match, the longest ban wins. */
export interface GuardSettings {
  ssh: GuardRule[]
  panel: GuardRule[]
  probe: GuardRule[]
}

export interface GuardSettingsResp {
  settings: GuardSettings
  defaults: GuardSettings
}

/** Most attacks first, then the most recent. `total` counts every matching address. */
export interface AttackersResp {
  total: number
  items: AttackerRow[]
}

export type AttackerEventKind =
  | 'panel_fail'
  | 'ssh_fail'
  | 'entrance_probe'
  | 'rate_limited'
  | 'ban'
  | 'ssh_login'
  | 'ssh_spared'
  | 'ban_spared'

export interface AttackerEvent {
  time: number
  kind: AttackerEventKind | (string & {})
  detail: string
  count: number
}

/** The address's summary and its last 200 events, newest first. */
export interface AttackerDetail {
  row: AttackerRow
  events: AttackerEvent[]
}

// ---- system journal and the panel's request log (Logs page) ----

/** all: the whole journal; auth: SSH, sudo, su, logins; unit: one service (`unit`). */
export type SystemLogSource = 'all' | 'kernel' | 'auth' | 'unit'

export interface SystemLogParams {
  source: SystemLogSource
  /** a name from /api/logs/units, with source "unit" */
  unit?: string
  /** "" = every level; "0".."7" = that level and more severe */
  priority?: string
  /** plain text, case-insensitive, at most 100 characters */
  q?: string
  /** 1-2000 */
  lines: number
  after?: string
}

/** `time` is unix MILLIseconds. Priority follows syslog (0 emerg … 3 err, 4 warning … 7 debug). */
export interface SystemLogEntry {
  time: number
  priority: number
  /** the systemd unit, when known */
  unit: string
  /** the program that wrote the line */
  ident: string
  pid: number
  message: string
}

export interface SystemLogResp {
  entries: SystemLogEntry[]
  /** pass back as `after` to get only newer lines */
  cursor: string
}

export type LogUnitGroup = 'Panel' | 'Ứng dụng' | 'Project' | 'Hệ thống'

/** A unit offered in the service filter of the system log. */
export interface LogUnit {
  name: string
  label: string
  group: LogUnitGroup | (string & {})
}

export interface LogUnitsResp {
  units: LogUnit[]
}

/** One request to the panel; only changes (POST, PUT, DELETE…) and failed requests are logged. `time` in ms. */
export interface RequestLogEntry {
  time: number
  method: string
  path: string
  status: number
  ip: string
  /** how long the panel took, in milliseconds */
  ms: number
}

export interface RequestLogResp {
  entries: RequestLogEntry[]
  cursor: string
}

// ---- the server's root account ----

/** P: a usable password; L: locked; NP: no password; "": unknown. */
export type RootStatus = 'P' | 'L' | 'NP' | ''

export interface RootInfo {
  status: RootStatus | (string & {})
  /** day of the last change (unix s); 0 = unknown */
  changed: number
  /** sshd's PermitRootLogin: yes, prohibit-password, without-password, forced-commands-only, no; "" = unknown */
  ssh_root_login: string
  /** sshd accepts passwords at all */
  ssh_password_auth: boolean
}

/** Either a `password` (12-128 characters) or `generate`. */
export interface RootPasswordReq {
  password?: string
  generate?: boolean
}

/** `password` is filled only when generated, and shown once. */
export interface RootPasswordResp {
  password: string
  info: RootInfo
}

// ---- Go projects ----

export interface EnvVar {
  key: string
  value: string
}

export type SandboxLevel = 'strict' | 'standard' | 'compat'

/**
 * Body of create and update (on update the name comes from the URL).
 *
 * The files of a project are put in place with the file manager; the
 * project points at them.
 */
export interface ProjectSettings {
  name: string
  /** absolute path of the program to run, under the root ("/www/wwwroot/myapp/server") */
  exec: string
  /** working directory, owned by the project's user; "" = the directory `exec` is in */
  dir: string
  port: number
  args: string[]
  env: EnvVar[]
  sandbox: SandboxLevel | (string & {})
  /** 0 = no limit */
  memory_max_mb: number
  /** 100 = one core, 0 = no limit */
  cpu_quota_pct: number
  allow_jit: boolean
  /**
   * "" = a Go program (`exec`); "python" = runs from `dir` with its own environment (dir/.venv).
   * The fields below are for Python projects only.
   */
  runtime?: ProjectRuntime | (string & {})
  /** minor version, "3.13" */
  python?: string
  /** gunicorn (WSGI: Flask, Django), uvicorn (ASGI: FastAPI), or command: python runs `args` */
  start?: PythonStart | NodeStart | (string & {})
  /** "module:object" or "module:factory()", for gunicorn/uvicorn */
  app?: string
  /** 0 = from the CPU and memory */
  workers?: number
  /** folders inside `dir` the running app may write (the rest is read-only); default ["data"] */
  writable?: string[]
  /** Python: install ready-made wheels only; Node.js: do not run packages' install scripts */
  no_build?: boolean
  /** runtime "node": major version, "24"; `start` is then "script" (`app` = the script) or "command" (node runs `args`) */
  node?: string
  /** `start` "shell": the command line that starts the app; `node` may then be "" */
  command?: string
  /** what builds the project: only shown, the administrator runs it in the Terminal */
  build_cmd?: string
  /** more copies of the app, on these ports; changed with projectCopies only */
  copy_ports?: number[]
  /** a visitor always gets the same copy */
  sticky?: boolean
}

export type ProjectRuntime = '' | 'python' | 'node'
export type PythonStart = 'gunicorn' | 'uvicorn' | 'command'
export type NodeStart = 'shell' | 'script' | 'command'

/** no_binary: the file `exec` names does not exist, or is not a Linux program for this machine. */
export type ProjectState = 'running' | 'starting' | 'stopped' | 'failed' | 'no_binary'

export interface ProjectStatus {
  state: ProjectState | (string & {})
  pid: number
  since: number
  restarts: number
  memory_mb: number
  cpu_sec: number
  last_exit: string
  listening: boolean
  /** why the state is no_binary */
  exec_problem: string
  /** ports the project's processes listen on (project page only) */
  listen_ports?: number[]
  /** another process holding the project's port (project page only) */
  port_busy?: string
  /** each copy when there are several, the project itself first */
  copies?: ProjectCopy[]
}

export interface ProjectCopy {
  port: number
  state: ProjectState | (string & {})
  listening: boolean
  memory_mb: number
}

/** `env` is only filled by GET /api/projects/{name}. */
export interface Project extends ProjectSettings {
  user: string
  created_at: number
  status: ProjectStatus
  /** Python projects: the version in its environment ("" before the first install) */
  venv_python?: string
  /** Python and Node.js projects: the latest package install */
  job?: Job | null
  /** Python projects: what the project's folder holds */
  code?: PythonCode
  /** Node.js projects: the installed release of its version ("" = not installed) */
  node_version?: string
  /** Node.js projects: what the project's folder holds */
  node_code?: NodeCode
}

/** What a Node.js project's folder holds, for the steps on its page. */
export interface NodeCode {
  /** entries besides node_modules and empty folders (up to 1000) */
  files: number
  /** a readable package.json is there */
  manifest: boolean
  scripts: string[]
  /** number of packages in `dependencies` */
  deps: number
  /** the lock file packages are installed from; "" = none */
  lock: string
  /** node_modules is there */
  modules: boolean
  /** the Node.js versions it asks for */
  engines: string
  /** the file the app starts from; "" when it runs a script or cannot be told */
  entry: string
  entry_found: boolean
}

/** What a Python project's folder holds, for the steps on its page. */
export interface PythonCode {
  /** entries besides .venv and empty folders (up to 1000) */
  files: number
  /** the file packages are installed from; "" = none */
  deps: '' | 'uv.lock' | 'requirements.txt' | 'pyproject.toml'
  /** the file the app starts from ("app.py"); "" when it cannot be told */
  entry: string
  entry_found: boolean
}

export interface ProjectDefaults {
  memory_max_mb: number
  cpu_cores: number
  next_port: number
  /** the only directory projects (and the file manager) live in */
  root: string
  /** installed Python versions (minor, newest first) */
  pythons?: string[]
  /** installed Node.js versions (major, newest first) */
  nodes?: string[]
}

/** An installed Python: `upgrade` is a newer release of it ("" = up to date); `projects` use it. */
export interface PythonVersion {
  version: string
  minor: string
  upgrade: string
  projects: string[]
}

/**
 * Python for Python projects. `uv`: the installed uv ("" = none yet, installing a Python
 * installs it first). `available`: the newest release of each version (or just minor
 * versions before uv is there).
 */
export interface PythonInfo {
  uv: string
  uv_wanted: string
  dir: string
  installed: PythonVersion[]
  available: string[]
  job: Job | null
}

/** What a website received over a window (minutes), from its nginx access log. */
export interface TrafficSite {
  name: string
  domain: string
  kind: string
  project: string
  req: number
  s2: number
  s3: number
  s4: number
  s5: number
  bytes: number
  /** average response time; -1 = not in its log */
  avg_ms: number
  /** distinct addresses (at least) */
  ips: number
  top_ip: string
  top_ip_req: number
  /** the busiest address came through Cloudflare */
  top_proxied: boolean
  /** requests that came through Cloudflare */
  proxied: number
  /** requests per minute, oldest first; the last is the current minute */
  series: number[]
  err5: number[]
  project_mem_mb: number
  /** % of one core; -1 = unknown */
  project_cpu: number
  /** refused by the rate limit (or answered 429 by the app) */
  s429: number
  /** the website's rate limit, requests per second (0 = none) */
  rate: number
  /** requests in the last minute */
  now: number
  /** per minute: what is usual at this hour, for the website and its busiest visitor (-1 = not learned yet) */
  usual: number
  usual_ip: number
  /** per minute: from where on it is out of the ordinary (0 = not known yet) */
  limit: number
  limit_ip: number
  /** hours learned from */
  learned: number
  /** requests of `req` refused because the address is banned */
  blocked: number
  /** when attacked: bans the addresses by itself, has Cloudflare check every visitor */
  auto: boolean
  attack: boolean
  /** a Cloudflare token manages its domain */
  cloudflare: boolean
  /** Under Attack mode is on until then (0 = off), and why it could not be switched */
  attack_until: number
  attack_error: string
}

/** An address that sent far more than visitors usually do; level 2: with other signs of an attack. */
export interface TrafficSuspect {
  site: string
  domain: string
  ip: string
  proxied: boolean
  first: number
  last: number
  /** the most requests in one minute, and what is out of the ordinary */
  peak: number
  ip_limit: number
  level: number
  reason: string
  banned: boolean
  /** Cloudflare refuses it, before it reaches the VPS */
  at_cloudflare: boolean
  /** when its ban ends */
  until: number
  /** domains it went to, the worst first (five); more_sites: websites besides the first */
  sites: string[]
  more_sites: number
}

/** state: now (clear signs, last ten minutes, not banned), open (not banned), banned, '' = all */
export interface SuspectsFilter {
  state: '' | 'now' | 'open' | 'banned'
  site: string
  via: '' | 'cf' | 'direct'
  q: string
}

export interface TrafficBanAllResp {
  done: number
  failed: number
  /** why some were not banned (20 of them) */
  refused: FirewallBulkResult[]
}

/** A connected Cloudflare account; `rules`: addresses it blocks for this panel. */
export interface CloudflareConn {
  id: string
  account: string
  added: number
  zones: { name: string; active: boolean; sites: number }[]
  rules: number
  /** the token may switch Under Attack mode */
  levels: boolean
  error: string
  removing: boolean
}

export interface CloudflareResp {
  conns: CloudflareConn[]
  /** addresses refused at Cloudflare */
  blocked: number
  /** domains whose visitors come through Cloudflare and that no connection manages */
  missing: string[]
}

/** An address refused at Cloudflare. `until` 0: the ban is over, Cloudflare is about to be told. */
export interface CloudflareBlocked {
  ip: string
  reason: string
  domains: string[]
  since: number
  until: number
}

export interface CloudflareBlockedResp {
  total: number
  all: number
  items: CloudflareBlocked[]
}

export interface NeverBan {
  /** an address or network */
  ip: string
  note: string
}

export interface TrafficSuspectsResp {
  items: TrafficSuspect[]
  total: number
  /** addresses by state, under the rest of the filter */
  counts: { now: number; open: number; banned: number; all: number }
  sites: { name: string; domain: string; n: number }[]
  never: NeverBan[]
  /** banned addresses nginx refuses, as they come through Cloudflare */
  blocked: number
  /** why nginx did not take the list ("" = it did) */
  block_error: string
}

export interface TrafficResp {
  window: number
  /** Unix seconds counting started (the panel's start) */
  since: number
  /** nginx is installed */
  logging: boolean
  /** bytes of log not read because they came too fast */
  skipped: number
  sites: TrafficSite[]
}

export interface TrafficCount {
  value: string
  n: number
  proxied: boolean
  banned: boolean
}

export interface TrafficDetail extends TrafficSite {
  window: number
  ip_list: TrafficCount[]
  paths: TrafficCount[]
  uas: TrafficCount[]
  ips_other: number
  paths_other: number
  uas_other: number
}

/** An installed Node.js: `upgrade` is a newer release of it ("" = up to date); `projects` use it. */
export interface NodeVersion {
  version: string
  major: string
  upgrade: string
  projects: string[]
}

/** Node.js for Node.js projects. `available`: the newest release of each LTS version. */
export interface NodeInfo {
  dir: string
  /** the version the server's shell (Terminal, SSH) runs as node, npm, npx; "" = none */
  default: string
  /** /usr/local/bin has a node the panel did not put there (left alone) */
  foreign: boolean
  installed: NodeVersion[]
  available: string[]
  job: Job | null
}

/** An installed PHP: `eol` = no more security fixes from PHP; `sites` use it. */
export interface PhpVersion {
  minor: string
  version: string
  upgrade: string
  eol: boolean
  sites: string[]
}

/** PHP for PHP websites (Ứng dụng → PHP). `repo`: packages.sury.org is configured. */
export interface PhpInfo {
  source: string
  repo: boolean
  installed: PhpVersion[]
  available: string[]
  job: Job | null
  brotli: boolean
}

export interface PhpExtension {
  module: string
  label: string
  package: string
  installed: boolean
  enabled: boolean
  builtin: boolean
}

export interface ProjectListResp {
  projects: Project[]
  defaults: ProjectDefaults
}

export type ProjectAction = 'start' | 'stop' | 'restart'

/** `time` is unix MILLIseconds, unlike every other timestamp. Priority follows syslog (3 = error, 4 = warning). */
export interface LogEntry {
  time: number
  priority: number
  pid: number
  /** written by systemd about the service (started, exited, restart scheduled), not by the application */
  system: boolean
  message: string
}

/** A page of journal (or log file) lines; the same shape for projects and services. */
export interface LogsResp {
  entries: LogEntry[]
  /** pass back as `after` to get only newer lines */
  cursor: string
}

export type ProjectLogsResp = LogsResp

// ---- file manager ----
// Works inside /www/wwwroot only; every path is absolute.

export type FileType = 'file' | 'dir' | 'link'

export interface FileEntry {
  name: string
  path: string
  type: FileType | (string & {})
  size: number
  /** octal permission, "0755" */
  mode: string
  /** ls-style, "rwxr-xr-x" */
  perm: string
  owner: string
  group: string
  mtime: number
  link_target?: string
  /** a regular file with an execute bit */
  executable: boolean
  /** what the administrator wrote on it (Tag và ghi chú) */
  tags?: string[]
  note?: string
  /** a folder: the projects and websites whose folder it is or holds */
  uses?: FileUse[]
}

/** A project or website living in (or below) a folder; path is its own folder. */
export interface FileUse {
  kind: 'go' | 'python' | 'node' | 'website' | (string & {})
  name: string
  path: string
}

export interface FileListResp {
  path: string
  /** "" at the top */
  parent: string
  /** directories first, then by name */
  entries: FileEntry[]
  /** the directory holds more entries than one reply carries */
  truncated: boolean
}

/** A text file for the editor (at most 2 MB, valid UTF-8). */
export interface FileReadResp {
  path: string
  content: string
  size: number
  mtime_ms: number
}

export interface FileWriteReq {
  path: string
  content: string
  /** the file must not exist yet */
  create: boolean
  /** non-zero: fail with code "conflict" if the file changed since it was read */
  expect_mtime_ms: number
}

export interface FileExtractResp {
  /** in the archive */
  files: number
  /** of them, how many were written */
  written: number
  /** existing files that were kept (no overwrite) */
  skipped: string[]
  /** what that did to the entries right in the target folder (at most 5000) */
  made: FileMade[]
}

/** new; replaced: a file that was there; changed: a folder that was there, with something new or replaced in it */
export interface FileMade {
  path: string
  kind: 'new' | 'replaced' | 'changed'
}

export interface FileSearchResp {
  entries: FileEntry[]
  truncated: boolean
}

export interface FileSizeResp {
  bytes: number
  files: number
  dirs: number
  /** counting stopped early (very large tree) */
  partial: boolean
}

/** Items older than 30 days are removed automatically. */
export interface TrashItem {
  id: string
  name: string
  orig_dir: string
  type: FileType | (string & {})
  size: number
  deleted: number
}

// ---- services (MariaDB, Redis) ----
// Installing a service, a backup, a restore or an import runs as a background
// job; the page follows its log.

export type JobState = 'running' | 'done' | 'failed'

export interface Job {
  id: string
  /** install, backup, restore, import */
  kind: string
  /** Vietnamese, for display */
  title: string
  state: JobState | (string & {})
  started: number
  finished: number
  error: string
}

export interface JobResp {
  job: Job
  /** log lines after the `after` that was asked for */
  lines: string[]
  /** pass back as `after` next time */
  next: number
}

export interface JobStartResp {
  job: Job
}

export type ServiceName = 'mariadb' | 'redis' | 'nginx'

/** `state`: active, inactive, failed or absent (not installed). */
export interface ServiceInfo {
  name: ServiceName | (string & {})
  title: string
  installed: boolean
  version: string
  state: string
  listen: string
  memory_mb: number
  /** the running (or last) install or upgrade job */
  job?: Job | null
  /** MariaDB: release series installable here, newest first; the first is the default. Empty for Redis. */
  versions: string[]
  /** installed release series ("12.3") */
  series: string
  /** newer series the installed one can be upgraded to */
  upgrades: string[]
  /** where the packages come from */
  source: string
  /** starts at boot */
  enabled: boolean
  /** what the `source` of the logs endpoint accepts: journal, slow (MariaDB), file (Redis), error (nginx) */
  log_sources: string[]
  /** where the service keeps its data */
  data_dir: string
}

/** enable / disable: start at boot or not */
export type ServiceAction = 'start' | 'stop' | 'restart' | 'enable' | 'disable'

/** Lines read from a file have `time` 0 when they carry no timestamp the panel understands. */
export type ServiceLogsResp = LogsResp

export type ConfigParamType = 'int' | 'bool' | 'enum'

/**
 * One tunable setting. `auto` is what the panel computes for this VPS,
 * `value` the administrator's override ("" = use `auto`). int: `min`/`max`
 * and `unit`; bool: "on"/"off"; enum: one of `options`.
 */
export interface ConfigParam {
  key: string
  label: string
  help: string
  type: ConfigParamType | (string & {})
  unit: string
  min: number
  max: number
  options: string[]
  auto: string
  value: string
}

/**
 * A service's configuration page. `custom` is extra raw configuration read
 * before the panel's own file (so the form and the panel's security settings
 * win); `effective` is the panel's generated file, read-only.
 */
export interface ServiceConfig {
  params: ConfigParam[]
  custom: string
  custom_path: string
  custom_help: string
  effective: string
  effective_path: string
}

/** `values`: key -> override, "" (or missing) = automatic. Applying restarts the service. */
export interface ServiceConfigSetReq {
  values: Record<string, string>
  custom: string
}

export interface MariaDBDatabase {
  name: string
  bytes: number
  tables: number
  users: string[]
}

/** An account, always @localhost. */
export interface MariaDBUser {
  name: string
  databases: string[]
  /** The panel keeps this user's password (encrypted) and can show it again. */
  password_saved: boolean
}

export interface MariaDBTuning {
  buffer_pool_mb: number
  log_file_mb: number
  max_connections: number
  tmp_table_mb: number
}

/** One kind of query; values in `text` are "?". `columns`: an index of `table` that would help ([] = none). */
export interface MariaDBSlowQuery {
  id: string
  database: string
  text: string
  count: number
  total_sec: number
  avg_ms: number
  max_ms: number
  /** rows on average */
  examined: number
  sent: number
  full_scan: boolean
  last: number
  table: string
  table_rows: number
  columns: string[]
  note: string
}

export interface MariaDBSlow {
  on: boolean
  limit_ms: number
  total: number
  queries: MariaDBSlowQuery[]
  /** the latest index made */
  job: Job | null
}

export interface MariaDBStatus {
  installed: boolean
  running: boolean
  version: string
  socket: string
  port: number
  tuning: MariaDBTuning
  databases: MariaDBDatabase[]
  users: MariaDBUser[]
}

/** An empty `user` creates no account; an empty `password` is generated. */
export interface MariaDBCreateReq {
  database: string
  user: string
  password: string
}

/** The password is returned once and stored nowhere. */
export interface MariaDBCreateResp {
  database: string
  user: string
  password: string
}

export interface MariaDBPasswordResp {
  user: string
  password: string
}

/** One compressed dump; `id` is its file name. */
export interface MariaDBBackup {
  id: string
  database: string
  bytes: number
  time: number
  auto: boolean
}

/** Newest first. Automatic backups run daily at about 03:00; the last `keep_days` days are kept. */
export interface MariaDBBackupsResp {
  backups: MariaDBBackup[]
  keep_days: number
}

export type RedisPolicy = 'noeviction' | 'allkeys-lru' | 'volatile-lru' | 'allkeys-lfu' | 'volatile-lfu' | 'volatile-ttl'

/** With `password_enabled` false Redis accepts any local client. */
export interface RedisStatus {
  installed: boolean
  running: boolean
  version: string
  /** redis or valkey */
  flavor: string
  listen: string
  password_enabled: boolean
  password: string
  /** 0 = no limit */
  maxmemory_mb: number
  policy: RedisPolicy | (string & {})
  used_memory_mb: number
  keys: number
}

export interface RedisSettingsReq {
  password_enabled: boolean
  /** generate a new password */
  new_password: boolean
  maxmemory_mb: number
  policy: string
}

/**
 * A Go project's own Redis (ACL) user, named after the project: it reads and
 * writes only keys (and pub/sub channels) starting with `prefix`, and cannot
 * run FLUSHALL, KEYS, CONFIG or other administration commands.
 */
export interface RedisUser {
  /** = the project's name */
  name: string
  /** "shop:" */
  prefix: string
  password: string
  /** "redis://shop:<password>@127.0.0.1:6379/0" */
  url: string
  created: number
  /** a Go project of that name exists */
  project: boolean
}

export interface RedisUsersResp {
  users: RedisUser[]
}

/** Whose keys: a project's, a website's, or with neither, all. */
export interface RedisScope {
  project?: string
  site?: string
}

/** `id` is the key's name in base64: names need not be text */
export interface RedisKeyRef {
  db: number
  id: string
}

export interface RedisKey extends RedisKeyRef {
  name: string
  type: string
  /** seconds; -1 = never expires */
  ttl: number
  bytes: number
}

/** `keys` are the first of `total`; not `complete`: time ran out before all were looked at */
export interface RedisKeysResp {
  prefix: string
  total: number
  complete: boolean
  keys: RedisKey[]
}

/** `field`: a hash's field, a sorted set's score, a stream entry's ID; `cut`: only the beginning */
export interface RedisItem {
  field: string
  value: string
  cut: boolean
}

export interface RedisValue extends RedisKey {
  /** elements, or bytes of a string */
  length: number
  items: RedisItem[]
}

/** The keys that begin alike, up to the first ":" ("" = without one). */
export interface RedisGroup {
  prefix: string
  keys: number
  bytes: number
  project: string
  site: string
}

export interface RedisOverview {
  groups: RedisGroup[]
  keys: number
  /** false: sizes are estimated */
  exact: boolean
  hits: number
  misses: number
  /** dropped for lack of memory */
  evicted: number
  expired: number
  clients: number
  uptime: number
}

/**
 * Creates the user `name` (a project's name) or updates it. An empty prefix
 * means "<name>:", so an update sends the current one to keep it. `rotate`
 * gives it a new password; `set_env` also writes REDIS_URL, REDIS_USERNAME,
 * REDIS_PASSWORD and REDIS_KEY_PREFIX into the project's environment and
 * restarts the project.
 */
export interface RedisUserSetReq {
  name: string
  prefix?: string
  rotate?: boolean
  set_env?: boolean
}

// ---- updating the panel itself ----
// An update runs as a background job (download, SHA-256 check, install), then
// hands over to a restart step: both panel services restart, the job and its
// log are gone, and `last` reports how it ended.

/** Automatic updates (off by default): a newer release is installed by itself once a day at `hour`. */
export interface UpdateSettings {
  auto: boolean
  /** 0-23, server time */
  hour: number
}

/** The outcome of the last update that reached the restart step. */
export interface UpdateResult {
  /** the version it replaced, as a build reports it ("0.4.0") */
  from: string
  /** the release tag ("v0.5.0") */
  to: string
  /** who started it: a username, or "tự động" */
  actor: string
  started: number
  /** 0 = still running */
  finished: number
  ok: boolean
  error: string
  /** it failed and the previous version is back */
  rolled_back: boolean
}

/**
 * `current` is this build ("0.4.0"); `latest` the newest release's tag
 * ("v0.5.0", "" when unknown). The server reuses its answer about the latest
 * release for up to 6 hours unless asked to refresh. With `supported` false
 * the panel cannot replace itself here (`reason` says why).
 */
export interface UpdateStatus {
  current: string
  latest: string
  /** `latest` is newer than `current` */
  available: boolean
  /** 0 = never checked */
  checked_at: number
  /** why the last check failed; "" = it worked */
  check_error: string
  /** the release page (changelog), "" if none */
  page: string
  /** where releases come from ("github.com/owner/repo") */
  source: string
  supported: boolean
  reason: string
  settings: UpdateSettings
  /** the latest update job since the panel started */
  job: Job | null
  last: UpdateResult | null
  /** an update was handed to the restart step and has not reported back yet */
  in_progress: boolean
}

// ---- operating system updates and reboot ----
// An upgrade runs outside the panel process (it carries on if the panel is
// restarted by a library update); its apt output is read like a log tail.

/** One package an upgrade would install or change. */
export interface PackageUpdate {
  name: string
  /** the installed version; "" = newly installed (a new kernel) */
  current: string
  candidate: string
  /** the archive the new version comes from ("noble-security", "Ubuntu:24.04/noble-updates") */
  origin: string
  /** the new version comes from the security archive */
  security: boolean
}

export type UpgradeMode = 'security' | 'all' | ''

/** The last (or running) upgrade; `upgraded` counts the packages it installed or changed. */
export interface UpgradeState {
  running: boolean
  mode: UpgradeMode | (string & {})
  started: number
  /** 0 = still running (or never ran) */
  finished: number
  ok: boolean
  error: string
  upgraded: number
}

/**
 * `lists_at`: when the package lists were last downloaded (0 = unknown); the
 * list of updates is only as fresh as that. `kernel_latest` is the newest
 * installed kernel: it differs from `kernel_running` until a reboot.
 * `removals`: what a full upgrade would remove. `reboot_at`: a reboot is
 * scheduled for then (0 = none).
 */
export interface SystemUpdates {
  os: string
  kernel_running: string
  kernel_latest: string
  uptime_sec: number
  lists_at: number
  checked_at: number
  packages: PackageUpdate[]
  total: number
  security: number
  removals: string[]
  reboot_required: boolean
  /** what asks for the reboot */
  reboot_packages: string[]
  /** Ubuntu installs security updates by itself every day (unattended-upgrades) */
  auto_security: boolean
  /** the latest "download package lists" job */
  check: Job | null
  upgrade: UpgradeState
  reboot_at: number
}

/** The apt output of the last (or running) upgrade; same cursor rules as the other log tails. */
export type UpgradeLogResp = LogsResp

// ---- websites (nginx) and their certificates ----
// Every change is written, checked with nginx -t and reloaded; a failure puts
// the previous files back and comes back as a 400 with a Vietnamese message.

/** static: files from `root`; php: `root` run by the site's own php-fpm; proxy: to `upstream`; project: to a Go project's port. */
export type SiteKind = 'static' | 'php' | 'proxy' | 'project'

/** Body of create and update (on update the name comes from the URL). */
export interface SiteSettings {
  /** lower case, digits, dashes; "" on create = made from the first domain */
  name: string
  /** 1-30, the first is the main one; no wildcards, IDN in xn-- form */
  domains: string[]
  kind: SiteKind | (string & {})
  /** static: inside /www/wwwroot; "" = /www/wwwroot/<first domain> */
  root: string
  /** proxy: http(s)://host[:port][/path] */
  upstream: string
  /** project: a Go project's name */
  project: string
  /** only applies once the site has a certificate */
  force_https: boolean
  hsts: boolean
  /** 0 = 64 MB */
  max_body_mb: number
  /** 0 = 60 s (proxied requests) */
  timeout_sec: number
  /** proxy buffering off (server-sent events, long polling) */
  streaming: boolean
  /** proxied sites: hidden paths (/.env, /.git/…) reach the application instead of getting 403 */
  allow_hidden: boolean
  /** php: the PHP version (minor, "8.3"); max_body_mb is also PHP's upload limit, timeout_sec its run time */
  php: string
  /** php: memory_limit per request, MB; 0 = sized for the VPS */
  php_memory_mb: number
  /** php: worker processes; 0 = sized for the VPS */
  php_children: number
  /** php: exec, shell_exec, proc_open… back on */
  php_allow_exec: boolean
  /** php: cache pages for anonymous visitors (nginx FastCGI cache) */
  fastcgi_cache: boolean
  /** 0 = 10 minutes */
  cache_minutes: number
  /** php: extra folders (relative to root) where .php never runs */
  noexec_dirs: string[]
}

/** A PHP website's own php-fpm, as it runs. */
export interface SitePhp {
  /** the PHP release ("8.3.14") */
  version: string
  installed: boolean
  user: string
  unit: string
  state: string
  memory_mb: number
  memory_max_mb: number
  memory_limit_mb: number
  children: number
  pm: string
  cache_mb: number
}

/** The installed PHP versions (newest first) and what a new PHP website gets on this VPS. */
export interface SitePhpDefaults {
  versions: string[]
  memory_limit_mb: number
  children: number
  pm: string
  noexec_dirs: string[]
}

/** "" = no certificate (HTTP only); custom = uploaded. */
export type CertMode = '' | 'letsencrypt' | 'custom'

export interface SiteCert {
  mode: CertMode | (string & {})
  /** the issuing CA's name (Let's Encrypt RSA keys: "YR1" or "YR2") */
  issuer: string
  issuer_org: string
  /** the names the certificate covers (may hold wildcards when uploaded) */
  domains: string[]
  not_before: number
  not_after: number
  key_type: string
  /** when the panel plans to renew (letsencrypt) */
  renew_at: number
  /** the last failed attempt to obtain or renew; "" = none */
  last_error: string
  last_try: number
  email: string
  /** issued by a test CA, not by Let's Encrypt's production one */
  test: boolean
}

export interface Site extends SiteSettings {
  /** where requests go: the folder, or the upstream URL (project: http://127.0.0.1:port) */
  target: string
  created_at: number
  cert: SiteCert
  /** the latest certificate job (kind "ssl"), running or not */
  job: Job | null
  /** PHP websites only */
  php_state?: SitePhp | null
  /** set apart from the settings (POST /api/sites/rate-limit) */
  rate_limit: SiteRateLimit
  /** refuses visitors who do not come through Cloudflare (POST /api/sites/cloudflare) */
  cloudflare_only: boolean
  /** since when visitors only get a notice (POST /api/sites/{name}/pause); 0 = not paused */
  paused_at: number
  /** since when a project's website is off its project, kept but answering with the same notice; 0 = it is not */
  detached_at: number
  /** what its Redis keys start with ("" = not set) */
  redis_prefix: string
}

/** "first": the rest of the website is held back so that this API finds room */
export type ApiLevel = '' | 'first' | 'limit'

/** One API ("/api/user/*") over the window. `load`: its part (0-1) of the time spent answering;
 * `at_once`: requests being answered at a time; `s4` leaves out the refused ones (`s429`). */
export interface TrafficApi {
  path: string
  n: number
  s4: number
  s5: number
  s429: number
  /** -1 = unknown */
  avg_ms: number
  load: number
  at_once: number
  level: ApiLevel
  per_min: number
  conns: number
  /** its answer is kept this long and given to the next visitors; 0 = not */
  cache_sec: number
}

export interface TrafficApis {
  window: number
  apis: TrafficApi[]
  /** requests to APIs not listed */
  other: number
  /** requests at once left to the rest while an API comes first (0 = none does) */
  others: number
  others_default: number
  /** the website has its own nginx file: no level can be set */
  locked: boolean
}

/** 0 = not limited; `others` with level "first" only */
export interface SiteApiReq {
  name: string
  path: string
  level: ApiLevel
  per_min: number
  conns: number
  others: number
  cache_sec: number
}

/** Whether the panel's own try found the answer kept ("" = not tried); `why` not. */
export interface SiteApiResp {
  kept: '' | 'yes' | 'no'
  why: string
}

/** a domain that does not go through Cloudflare; `addresses` is where it leads ([] = nowhere) */
export interface CloudflareProblem {
  site: string
  domain: string
  addresses: string[]
}

/** `problems`: websites left as they were; `skipped`: websites with their own nginx file */
export interface SiteCloudflareResp {
  done: number
  skipped: number
  problems: CloudflareProblem[]
}

/** 429 for an address over `rate` requests per second (0 = no limit), `burst` let through at once;
 * an address refused `ban_after` times in a minute (0 = never) is banned on every port for `ban_hours`. */
export interface SiteRateLimit {
  rate: number
  burst: number
  ban_after: number
  ban_hours: number
}

/** nginx as the Websites page sees it; `server_ips` are this VPS's public addresses (for DNS). */
export interface WebServer {
  installed: boolean
  running: boolean
  version: string
  server_ips: string[]
}

export interface SitesResp {
  sites: Site[]
  server: WebServer
  php: SitePhpDefaults
}

/**
 * letsencrypt: starts a job (needs `agree_tos`; `email` optional); custom:
 * installs `cert` (PEM chain, the site's certificate first) and `key`;
 * none: removes the certificate (back to HTTP only, force_https and hsts off).
 */
export interface SiteSslReq {
  mode: 'letsencrypt' | 'custom' | 'none'
  email?: string
  agree_tos?: boolean
  cert?: string
  key?: string
}

/** `job` for letsencrypt, `site` otherwise. */
export interface SiteSslResp {
  job: Job | null
  site: Site | null
}

/** access: raw nginx combined lines (4xx/5xx come with priority 4); error: nginx's error log. */
export type SiteLogSource = 'access' | 'error'

export type SiteLogsResp = LogsResp

/** Where a name points, and whether that is this VPS. `error`: no DNS record, or the lookup failed. */
/**
 * A website's own nginx configuration. Mode "panel": the panel writes the file
 * and adds `server` inside each server block serving the site, `location`
 * inside its "location /". Mode "full": `full` is the whole file, which the
 * panel no longer rewrites.
 */
export type SiteNginxMode = 'panel' | 'full'

export interface SiteNginx {
  mode: SiteNginxMode
  server: string
  location: string
  full: string
}

export interface SiteNginxVersion {
  id: number
  time: number
  mode: SiteNginxMode
}

/** `file`: what nginx uses now; `generated`: what the panel writes in mode panel; `warnings`: what a full file breaks. */
export interface SiteNginxResp extends SiteNginx {
  path: string
  file: string
  generated: string
  warnings: string[]
  history: SiteNginxVersion[]
}

export interface DomainCheck {
  domain: string
  addresses: string[]
  points_here: boolean
  server_ips: string[]
  error: string
}

// ---- scheduled tasks (cron) ----

export type ScheduleType = 'minutes' | 'hourly' | 'daily' | 'weekly' | 'monthly' | 'cron'

/** When a task runs, read in the server's timezone. */
export interface ScheduleSpec {
  type: ScheduleType
  /** minutes: 1, 2, 3, 4, 5, 6, 10, 12, 15, 20 or 30; hourly: 1, 2, 3, 4, 6, 8 or 12 */
  every: number
  minute: number
  hour: number
  /** 0 = Sunday … 6 = Saturday */
  weekdays: number[]
  /** 1–28, 0 = the last day of the month */
  day: number
  /** five-field cron expression */
  expr: string
}

export type TaskKind = 'shell' | 'url' | 'builtin' | 'backup_files' | 'backup_mariadb'
export type TaskAction = 'project_restart' | 'service_restart' | 'clean_files'
export type TaskRunState = 'running' | 'ok' | 'failed' | 'skipped'

/** What the administrator sets; the fields of other kinds are empty. */
export interface TaskSettings {
  id: number
  name: string
  kind: TaskKind
  schedule: ScheduleSpec
  enabled: boolean
  /** shell: a bash command */
  command: string
  /** shell: the account it runs as (root, www-data, app-<project>); '' = root */
  run_as: string
  url: string
  method: 'GET' | 'POST' | ''
  /** url: may reach this machine / private networks. Set by the core (saved with 2FA). */
  allow_local?: boolean
  action: TaskAction | ''
  /** project name, service name or folder */
  target: string
  days: number
  pattern: string
  /** backup_files: folders in /www/wwwroot, and name patterns left out */
  sources: string[]
  exclude: string[]
  /** backup_mariadb: empty = every application database */
  databases: string[]
  /** backups: copies kept (per database), storages copied to, keep one on this VPS */
  keep: number
  targets: number[]
  keep_local: boolean
  /** 0 = the default for the kind */
  timeout_sec: number
}

export interface Task extends TaskSettings {
  describe: string
  next_run: number
  last_run: number
  last_state: TaskRunState | ''
  last_error: string
  last_ok: number
  running: boolean
  created_at: number
}

export interface TasksResp {
  tasks: Task[]
  timezone: string
}

/** trigger: schedule, manual or catchup (the panel was down when it was due) */
export interface TaskRun {
  id: number
  task_id: number
  started: number
  finished: number
  state: TaskRunState
  trigger: 'schedule' | 'manual' | 'catchup' | (string & {})
  error: string
}

export interface TaskDetail {
  task: Task
  runs: TaskRun[]
}

export interface TaskRunLog {
  run: TaskRun
  log: string
}

export interface TaskPreview {
  describe: string
  /** formatted in the server's timezone */
  next: string[]
  timezone: string
}

// ---- backups and storages ----

export interface Backup {
  id: number
  task_id: number
  task_name: string
  kind: 'files' | 'mariadb'
  database: string
  name: string
  size: number
  sha256: string
  created: number
  /** a copy is on this VPS */
  local: boolean
  /** storages holding a copy */
  targets: number[]
}

export interface BackupsResp {
  backups: Backup[]
  targets: BackupTarget[]
  /** free space for local backups, -1 unknown */
  free_bytes: number
}

/** 's3'; 'sftp' only for a storage made by 0.13–0.14, which no longer works */
export type TargetKind = 's3' | 'sftp'

/** An S3 bucket (or compatible). secret_key is write-only: empty on save keeps it. */
export interface BackupTarget {
  id: number
  name: string
  kind: TargetKind
  endpoint: string
  region: string
  bucket: string
  prefix: string
  access_key: string
  secret_key?: string
  path_style: boolean
  has_secret: boolean
  created: number
}

export interface BackupTargetTest {
  ok: boolean
  error: string
}

export interface BackupRestoreReq {
  dest: string
  overwrite: boolean
  database: string
  /** 0 = this VPS if it has a copy, else the first storage */
  from: number
}

// ---- phpMyAdmin ----

/**
 * phpMyAdmin as the panel runs it: the browser opens
 * https://<the panel's host>:port + path. `state` is its php-fpm's.
 */
export interface PmaStatus {
  installed: boolean
  version: string
  latest: string
  php: string
  port: number
  path: string
  allow: string[]
  state: string
  nginx: boolean
  mariadb: boolean
  /** installed PHP versions it runs on, newest first */
  php_versions: string[]
  /** newest PHP it supports officially */
  php_max: string
  default_port: number
  /** what the panel does on its firewall ('' when there is none) */
  firewall: string
  job: Job | null
}

export interface PmaInstallReq {
  php: string
  port: number
  allow: string[]
}

export interface PmaSettingsReq extends PmaInstallReq {
  new_path: boolean
}

// ---- browser terminal ----

/** One open terminal (a root shell on the VPS). */
export interface TermSession {
  id: string
  /** panel account that opened it */
  user: string
  /** address it was opened from */
  ip: string
  /** account the shell runs as */
  shell: string
  /** unix seconds */
  started: number
  /** unix seconds of the last input or output */
  last_active: number
  /** opened from this panel session */
  mine: boolean
}

export interface TermListResp {
  sessions: TermSession[]
  /** open at once */
  max: number
  /** closed after this long without input or output */
  idle_sec: number
  /** false where the panel cannot start a terminal (development) */
  supported: boolean
}

// ---- customers' domains and the remote API ----

/**
 * A customer's name attached to a website (through the remote API or by
 * hand), with its own certificate. `ssl`: pending (being issued or waiting
 * for a retry), active, or failed (`error` says why; retried every hour).
 */
export interface CustomDomain {
  domain: string
  site: string
  ssl: 'pending' | 'active' | 'failed' | (string & {})
  error: string
  expires_at: number
  renew_at: number
  issuer: string
  test: boolean
  last_try: number
  created_at: number
  /** "api:<token>" or the administrator's name */
  added_by: string
  job: Job | null
}

export interface CustomDomainsResp {
  domains: CustomDomain[]
}

/** A remote API key as listed; the key itself is only shown at creation. */
export interface ApiToken {
  id: number
  name: string
  /** the key's first characters, to recognise it */
  prefix: string
  /** websites it may change; empty: all */
  sites: string[]
  /** addresses or CIDR ranges it may be used from; empty: any */
  allow_ips: string[]
  created_at: number
  last_used: number
  last_ip: string
}

export interface ApiTokensResp {
  tokens: ApiToken[]
}

export interface ApiTokenCreateReq {
  name: string
  sites: string[]
  allow_ips: string[]
}

export interface ApiTokenCreateResp {
  key: string
  token: ApiToken
}
