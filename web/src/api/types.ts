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
 * A project is deployed by uploading a single Linux binary, or an archive
 * (.zip / .tar.gz) holding the binary together with the directories it needs.
 */
export interface ProjectSettings {
  name: string
  port: number
  args: string[]
  env: EnvVar[]
  sandbox: SandboxLevel | (string & {})
  /** 0 = no limit */
  memory_max_mb: number
  /** 100 = one core, 0 = no limit */
  cpu_quota_pct: number
  allow_jit: boolean
  /** executable inside an uploaded archive, relative to its root ("bin/api"); "" = find it */
  exec: string
  /** top-level directories the application writes to; they persist across deployments */
  writable: string[]
}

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
}

/** One upload: a bare binary or an unpacked archive. `size` and `sha256` are those of the uploaded file. */
export interface Release {
  /** sorts by upload time */
  id: string
  time: number
  size: number
  sha256: string
  current: boolean
  /** the executable inside the release */
  exec: string
  /** files in the release; 1 for a bare binary */
  files: number
}

/** `env` and `releases` are only filled by GET /api/projects/{name}. */
export interface Project extends ProjectSettings {
  user: string
  dir: string
  created_at: number
  status: ProjectStatus
  releases: Release[]
}

export interface ProjectDefaults {
  memory_max_mb: number
  cpu_cores: number
  next_port: number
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

export interface ProjectUploadResp {
  release: Release
  status: ProjectStatus
  /** things the administrator should know, e.g. an archive entry that was skipped */
  notes: string[]
}
