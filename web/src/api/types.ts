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
}

export interface ElevateResp {
  elevated_until: number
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
}

export interface FirewallStatus {
  active: boolean
  panel_port: number
  ssh_ports: number[]
  web_ports: number[]
  bans: Ban[]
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
}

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
}

/** `env` is only filled by GET /api/projects/{name}. */
export interface Project extends ProjectSettings {
  user: string
  created_at: number
  status: ProjectStatus
}

export interface ProjectDefaults {
  memory_max_mb: number
  cpu_cores: number
  next_port: number
  /** the only directory projects (and the file manager) live in */
  root: string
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

export interface ProjectLogsResp {
  entries: LogEntry[]
  /** pass back as `after` to get only newer lines */
  cursor: string
}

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
  files: number
  /** existing files that were kept (no overwrite) */
  skipped: string[]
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

export type ServiceName = 'mariadb' | 'redis'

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
}

export type ServiceAction = 'start' | 'stop' | 'restart'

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
}

export interface MariaDBTuning {
  buffer_pool_mb: number
  log_file_mb: number
  max_connections: number
  tmp_table_mb: number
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
