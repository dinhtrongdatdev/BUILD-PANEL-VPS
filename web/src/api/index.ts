// One function per endpoint. Go encodes nil slices as JSON null, so every
// array in a response is normalised to [] here and pages can iterate freely.

import { get, post, upload, type RequestOptions, type UploadOptions } from './http'
import type {
  AIChat,
  AIChatFull,
  AIConf,
  AlertPlan,
  IncidentDetail,
  IncidentLog,
  ReportKind,
  WatchItem,
  WatchKind,
  WatchUsage,
  ApiToken,
  ApiTokenCreateReq,
  ApiTokenCreateResp,
  ApiTokensResp,
  CustomDomain,
  CustomDomainsResp,
  AttackerDetail,
  AttackerRow,
  AttackersParams,
  AttackersResp,
  AuditEntry,
  AuditVerifyResp,
  BansParams,
  BansResp,
  ChangePasswordReq,
  DomainCheck,
  ElevateResp,
  StepUpResp,
  EnrollConfirmResp,
  EnrollStartResp,
  FileEntry,
  FileExtractResp,
  FileListResp,
  FileReadResp,
  FileSearchResp,
  FileSizeResp,
  FileWriteReq,
  FirewallBanManyReq,
  FirewallBanReq,
  FirewallBulkResp,
  FirewallRules,
  FirewallRulesSet,
  FirewallStatus,
  GuardRule,
  GuardSettings,
  GuardSettingsResp,
  AlertsChat,
  AlertsConf,
  Board,
  BoardRange,
  HealthHistory,
  HealthRange,
  HealthResp,
  History,
  Incident,
  IncidentsResp,
  JobResp,
  JobStartResp,
  ListParams,
  LogUnit,
  LogUnitsResp,
  LoginAttempt,
  MariaDBBackupsResp,
  MariaDBCreateReq,
  MariaDBCreateResp,
  MariaDBPasswordResp,
  MariaDBSlow,
  MariaDBStatus,
  MeResp,
  Overview,
  Page,
  Project,
  ProjectAction,
  ProjectListResp,
  ProjectLogsResp,
  ProjectSettings,
  ProjectStatus,
  PhpExtension,
  PhpInfo,
  NodeInfo,
  SiteApiReq,
  SiteApiResp,
  SiteCloudflareResp,
  SiteRateLimit,
  TrafficApis,
  TrafficDetail,
  TrafficResp,
  TrafficSite,
  SuspectsFilter,
  TrafficBanAllResp,
  TrafficSuspectsResp,
  PythonInfo,
  RecoveryCodesResp,
  RedisSettingsReq,
  RedisStatus,
  CloudflareBlockedResp,
  CloudflareResp,
  NeverBan,
  RedisKeyRef,
  RedisKeysResp,
  RedisOverview,
  RedisScope,
  RedisUser,
  RedisValue,
  RedisUserSetReq,
  RedisUsersResp,
  RequestLogResp,
  RootInfo,
  RootPasswordReq,
  RootPasswordResp,
  ServiceAction,
  ServiceConfig,
  ServiceConfigSetReq,
  ServiceInfo,
  ServiceLogsResp,
  SessionInfo,
  SessionsResp,
  Site,
  SiteCert,
  SiteLogSource,
  SiteLogsResp,
  SiteNginx,
  SiteNginxResp,
  SiteSettings,
  SitesResp,
  SiteSslReq,
  SiteSslResp,
  Backup,
  BackupRestoreReq,
  BackupsResp,
  BackupTarget,
  BackupTargetTest,
  ScheduleSpec,
  Task,
  TaskDetail,
  TaskPreview,
  TaskRun,
  TaskRunLog,
  TaskSettings,
  TasksResp,
  StageResp,
  SystemLogParams,
  SystemLogResp,
  SwapStatus,
  SystemUpdates,
  TrashItem,
  TuningResp,
  UpdateSettings,
  UpdateStatus,
  UpgradeLogResp,
  WebServer,
  PmaInstallReq,
  PmaSettingsReq,
  TermListResp,
  PmaStatus,
} from './types'

/** Reply of the file operations that produce one entry (and of an upload). */
interface FileEntryResp {
  entry: FileEntry
}

function list<T>(v: T[] | null | undefined): T[] {
  return Array.isArray(v) ? v : []
}

function page<T>(p: Page<T>): Page<T> {
  return { items: list(p.items), next_before: p.next_before || 0 }
}

function listQuery(p: ListParams): Record<string, string | number | undefined> {
  return { before: p.before || undefined, limit: p.limit, q: p.q?.trim() || undefined }
}

function project(p: Project): Project {
  p.args = list(p.args)
  p.env = list(p.env)
  p.exec = p.exec || ''
  p.dir = p.dir || ''
  if (p.runtime === 'python') {
    p.writable = list(p.writable)
    p.venv_python = p.venv_python || ''
    p.job = p.job ?? null
  }
  if (p.runtime === 'node') {
    p.writable = list(p.writable)
    p.node_version = p.node_version || ''
    p.job = p.job ?? null
    if (p.node_code) p.node_code.scripts = list(p.node_code.scripts)
  }
  return p
}

function nodeInfo(r: NodeInfo): NodeInfo {
  return {
    dir: r.dir || '',
    default: r.default || '',
    foreign: !!r.foreign,
    installed: list(r.installed).map((v) => ({ ...v, upgrade: v.upgrade || '', projects: list(v.projects) })),
    available: list(r.available),
    job: r.job ?? null,
  }
}

function trafficSite<T extends TrafficSite>(s: T): T {
  s.series = list(s.series)
  s.err5 = list(s.err5)
  s.domain = s.domain || ''
  s.project = s.project || ''
  s.top_ip = s.top_ip || ''
  return s
}

function trafficSuspects(r: TrafficSuspectsResp): TrafficSuspectsResp {
  return { ...r, items: list(r.items).map((s) => ({ ...s, sites: list(s.sites) })), sites: list(r.sites), never: list(r.never) }
}

function cloudflareResp(r: CloudflareResp): CloudflareResp {
  return { ...r, conns: list(r.conns).map((k) => ({ ...k, zones: list(k.zones) })), missing: list(r.missing) }
}

function redisUser(u: RedisUser): RedisUser {
  return {
    name: u.name || '',
    prefix: u.prefix || '',
    password: u.password || '',
    url: u.url || '',
    created: u.created || 0,
    project: !!u.project,
  }
}

function serviceConfig(c: ServiceConfig): ServiceConfig {
  return {
    params: list(c.params).map((p) => ({
      ...p,
      options: list(p.options),
      unit: p.unit || '',
      help: p.help || '',
      auto: p.auto ?? '',
      value: p.value ?? '',
      min: p.min || 0,
      max: p.max || 0,
    })),
    custom: c.custom || '',
    custom_path: c.custom_path || '',
    custom_help: c.custom_help || '',
    effective: c.effective || '',
    effective_path: c.effective_path || '',
  }
}

function updateStatus(s: UpdateStatus): UpdateStatus {
  return {
    ...s,
    current: s.current || '',
    latest: s.latest || '',
    available: !!s.available,
    checked_at: s.checked_at || 0,
    check_error: s.check_error || '',
    page: s.page || '',
    source: s.source || '',
    supported: !!s.supported,
    reason: s.reason || '',
    settings: { auto: !!s.settings?.auto, hour: s.settings?.hour ?? 4 },
    job: s.job ?? null,
    last: s.last ? { ...s.last, error: s.last.error || '', actor: s.last.actor || '' } : null,
    in_progress: !!s.in_progress,
  }
}

function systemUpdates(s: SystemUpdates): SystemUpdates {
  const u = s.upgrade
  return {
    os: s.os || '',
    kernel_running: s.kernel_running || '',
    kernel_latest: s.kernel_latest || '',
    uptime_sec: s.uptime_sec || 0,
    lists_at: s.lists_at || 0,
    checked_at: s.checked_at || 0,
    packages: list(s.packages).map((p) => ({
      name: p.name || '',
      current: p.current || '',
      candidate: p.candidate || '',
      origin: p.origin || '',
      security: !!p.security,
    })),
    total: s.total || 0,
    security: s.security || 0,
    removals: list(s.removals),
    reboot_required: !!s.reboot_required,
    reboot_packages: list(s.reboot_packages),
    auto_security: !!s.auto_security,
    check: s.check ?? null,
    upgrade: {
      running: !!u?.running,
      mode: u?.mode || '',
      started: u?.started || 0,
      finished: u?.finished || 0,
      ok: !!u?.ok,
      error: u?.error || '',
      upgraded: u?.upgraded || 0,
    },
    reboot_at: s.reboot_at || 0,
  }
}

function firewallRules(r: FirewallRules): FirewallRules {
  return {
    active: !!r.active,
    ssh_ports: list(r.ssh_ports),
    panel_port: r.panel_port || 0,
    web_ports: list(r.web_ports),
    ssh_rate_limit: !!r.ssh_rate_limit,
    panel_allow: list(r.panel_allow),
    deny: list(r.deny),
    extra: list(r.extra).map((x) => ({
      proto: x.proto || 'tcp',
      port: x.port || 0,
      port_end: x.port_end || 0,
      source: x.source || '',
      comment: x.comment || '',
    })),
    your_ip: r.your_ip || '',
    pending: !!r.pending,
    pending_until: r.pending_until || 0,
  }
}

function attackerRow(r: AttackerRow): AttackerRow {
  return {
    ip: r.ip || '',
    panel: r.panel || 0,
    ssh: r.ssh || 0,
    probes: r.probes || 0,
    rate_limited: r.rate_limited || 0,
    total: r.total || 0,
    first_seen: r.first_seen || 0,
    last_seen: r.last_seen || 0,
    banned: !!r.banned,
    ban_until: r.ban_until || 0,
    ban_reason: r.ban_reason || '',
    ban_soft: !!r.ban_soft,
    admin: !!r.admin,
    users: list(r.users),
    paths: list(r.paths),
  }
}

function bulkResp(r: FirewallBulkResp): FirewallBulkResp {
  return {
    done: r.done || 0,
    results: list(r.results).map((x) => ({ ip: x.ip || '', ok: !!x.ok, error: x.error || '' })),
  }
}

function guardRules(rs: GuardRule[] | null | undefined): GuardRule[] {
  return list(rs).map((r) => ({ fails: r.fails || 0, window: r.window || 0, ban: r.ban || 0 }))
}

function guardSettings(s: GuardSettings | null | undefined): GuardSettings {
  return { ssh: guardRules(s?.ssh), panel: guardRules(s?.panel), probe: guardRules(s?.probe) }
}

function guardResp(r: GuardSettingsResp): GuardSettingsResp {
  return { settings: guardSettings(r.settings), defaults: guardSettings(r.defaults) }
}

function rootInfo(r: RootInfo | null | undefined): RootInfo {
  return {
    status: r?.status || '',
    changed: r?.changed || 0,
    ssh_root_login: r?.ssh_root_login || '',
    ssh_password_auth: !!r?.ssh_password_auth,
  }
}

function siteCert(c: SiteCert | null | undefined): SiteCert {
  return {
    mode: c?.mode || '',
    issuer: c?.issuer || '',
    issuer_org: c?.issuer_org || '',
    domains: list(c?.domains),
    not_before: c?.not_before || 0,
    not_after: c?.not_after || 0,
    key_type: c?.key_type || '',
    renew_at: c?.renew_at || 0,
    last_error: c?.last_error || '',
    last_try: c?.last_try || 0,
    email: c?.email || '',
    test: !!c?.test,
  }
}

function site(s: Site): Site {
  return {
    name: s.name || '',
    domains: list(s.domains),
    kind: s.kind || 'static',
    root: s.root || '',
    upstream: s.upstream || '',
    project: s.project || '',
    force_https: !!s.force_https,
    hsts: !!s.hsts,
    max_body_mb: s.max_body_mb || 0,
    timeout_sec: s.timeout_sec || 0,
    streaming: !!s.streaming,
    allow_hidden: !!s.allow_hidden,
    php: s.php || '',
    php_memory_mb: s.php_memory_mb || 0,
    php_children: s.php_children || 0,
    php_allow_exec: !!s.php_allow_exec,
    fastcgi_cache: !!s.fastcgi_cache,
    cache_minutes: s.cache_minutes || 0,
    noexec_dirs: list(s.noexec_dirs),
    php_state: s.php_state ?? null,
    target: s.target || '',
    created_at: s.created_at || 0,
    redis_prefix: s.redis_prefix || '',
    cert: siteCert(s.cert),
    job: s.job ?? null,
    rate_limit: {
      rate: s.rate_limit?.rate || 0,
      burst: s.rate_limit?.burst || 0,
      ban_after: s.rate_limit?.ban_after || 0,
      ban_hours: s.rate_limit?.ban_hours || 0,
    },
    cloudflare_only: !!s.cloudflare_only,
    paused_at: s.paused_at || 0,
    detached_at: s.detached_at || 0,
  }
}

function webServer(w: WebServer | null | undefined): WebServer {
  return {
    installed: !!w?.installed,
    running: !!w?.running,
    version: w?.version || '',
    server_ips: list(w?.server_ips),
  }
}

/** number fields that were emptied hold '' */
const aiBody = (c: AIConf): AIConf => ({ ...c, limit: Number(c.limit) || 0, limit_usd: Number(c.limit_usd) || 0 })

const aiChat = (c: AIChatFull): AIChatFull => ({
  ...c,
  messages: list(c.messages).map((m) => ({ ...m, steps: list(m.steps), findings: list(m.findings).map((f) => ({ ...f, steps: list(f.steps) })) })),
})

function alertPlan(p: AlertPlan): AlertPlan {
  return { ...p, rules: list(p.rules), channels: list(p.channels), maintenance: list(p.maintenance).map((m) => ({ ...m, targets: list(m.targets) })) }
}

/** a number field that was emptied holds '' */
const alertsBody = (c: AlertsConf): AlertsConf => ({ ...c, smtp_port: Number(c.smtp_port) || 0 })

const serviceUrl = (name: string, rest: string): string => `/api/services/${encodeURIComponent(name)}${rest}`

const projectUrl =(name: string, rest = ''): string => `/api/projects/${encodeURIComponent(name)}${rest}`

const siteUrl = (name: string, rest = ''): string => `/api/sites/${encodeURIComponent(name)}${rest}`

function customDomain(d: CustomDomain): CustomDomain {
  return {
    domain: d.domain || '',
    site: d.site || '',
    ssl: d.ssl || 'pending',
    error: d.error || '',
    expires_at: d.expires_at || 0,
    renew_at: d.renew_at || 0,
    issuer: d.issuer || '',
    test: !!d.test,
    last_try: d.last_try || 0,
    created_at: d.created_at || 0,
    added_by: d.added_by || '',
    job: d.job ?? null,
  }
}

function apiToken(t: ApiToken | null | undefined): ApiToken {
  return {
    id: t?.id || 0,
    name: t?.name || '',
    prefix: t?.prefix || '',
    sites: list(t?.sites),
    allow_ips: list(t?.allow_ips),
    created_at: t?.created_at || 0,
    last_used: t?.last_used || 0,
    last_ip: t?.last_ip || '',
  }
}

function siteNginx(r: SiteNginxResp): SiteNginxResp {
  return {
    mode: r.mode === 'full' ? 'full' : 'panel',
    server: r.server || '',
    location: r.location || '',
    full: r.full || '',
    path: r.path || '',
    file: r.file || '',
    generated: r.generated || '',
    warnings: list(r.warnings),
    history: list(r.history),
  }
}

function task(t: Task): Task {
  t.schedule.weekdays = list(t.schedule.weekdays)
  t.sources = list(t.sources)
  t.exclude = list(t.exclude)
  t.databases = list(t.databases)
  t.targets = list(t.targets)
  return t
}

function backup(b: Backup): Backup {
  b.targets = list(b.targets)
  return b
}

const taskUrl = (id: number, rest = ''): string => `/api/tasks/${id}${rest}`

export const api = {
  // ---- auth ----
  login: (username: string, password: string) =>
    post<StageResp>('/api/auth/login', { username, password }, { skipAuthRedirect: true }),
  totp: (code: string) => post<StageResp>('/api/auth/totp', { code }),
  enrollStart: () => post<EnrollStartResp>('/api/auth/enroll/start'),
  enrollConfirm: async (code: string): Promise<EnrollConfirmResp> => {
    const r = await post<EnrollConfirmResp>('/api/auth/enroll/confirm', { code })
    r.recovery_codes = list(r.recovery_codes)
    return r
  },
  me: (opts?: RequestOptions) => get<MeResp>('/api/auth/me', undefined, opts),
  logout: () => post<unknown>('/api/auth/logout', {}, { skipAuthRedirect: true }),
  elevate: (code: string) => post<ElevateResp>('/api/auth/elevate', { code }, { skipElevation: true }),
  setStepUp: (enabled: boolean, code: string) =>
    post<StepUpResp>('/api/auth/step-up', { enabled, code }, { skipElevation: true }),
  changePassword: (req: ChangePasswordReq) => post<unknown>('/api/auth/password', req),
  regenerateRecovery: async (code: string): Promise<string[]> =>
    list((await post<RecoveryCodesResp>('/api/auth/recovery/regenerate', { code })).recovery_codes),
  sessions: async (): Promise<SessionInfo[]> => list((await get<SessionsResp>('/api/auth/sessions')).sessions),
  revokeSession: (id: string) => post<unknown>('/api/auth/sessions/revoke', { id }),

  // ---- system ----
  overview: async (opts?: RequestOptions): Promise<Overview> => {
    const o = await get<Overview>('/api/system/overview', undefined, opts)
    o.disks = list(o.disks)
    o.procs = list(o.procs)
    o.services = list(o.services)
    return o
  },
  history: async (opts?: RequestOptions): Promise<History> => {
    const h = await get<History>('/api/system/history', undefined, opts)
    h.t = list(h.t)
    h.cpu = list(h.cpu)
    h.mem = list(h.mem)
    h.load = list(h.load)
    h.rx = list(h.rx)
    h.tx = list(h.tx)
    h.disk_read = list(h.disk_read)
    h.disk_write = list(h.disk_write)
    return h
  },
  tuning: () => get<TuningResp>('/api/system/tuning'),
  swapStatus: async (opts?: RequestOptions): Promise<SwapStatus> => {
    const r = await get<SwapStatus>('/api/system/swap', undefined, opts)
    return { ...r, sizes: list(r.sizes), reason: r.reason || '', job: r.job ?? null }
  },
  /** Creates a swap file as a job; only one of the sizes swapStatus offered, on a VPS without swap. */
  swapCreate: async (sizeMB: number) => (await post<JobStartResp>('/api/system/swap', { size_mb: sizeMB })).job,
  /** The Linux root account: password status and what sshd allows for root. */
  rootInfo: async (opts?: RequestOptions) => rootInfo(await get<RootInfo>('/api/system/root', undefined, opts)),
  /** Sets root's password (needs 2FA); with `generate` the server makes one and returns it once. */
  rootPassword: async (req: RootPasswordReq): Promise<RootPasswordResp> => {
    const r = await post<RootPasswordResp>('/api/system/root/password', req)
    return { password: r.password || '', info: rootInfo(r.info) }
  },

  // ---- operating system packages and reboot ----
  systemUpdates: async (opts?: RequestOptions) =>
    systemUpdates(await get<SystemUpdates>('/api/system/updates', undefined, opts)),
  /** Downloads fresh package lists (apt-get update) as a job; read the status again once it is done. */
  systemUpdatesCheck: async () => (await post<JobStartResp>('/api/system/updates/check')).job,
  /** Needs 2FA. Runs outside the panel; follow it with systemUpgradeLog and systemUpdates. */
  systemUpgrade: (securityOnly: boolean) => post<unknown>('/api/system/upgrade', { security_only: securityOnly }),
  /** The apt output of the last upgrade. Same cursor rules as projectLogs. */
  systemUpgradeLog: async (p: { lines: number; after?: string }, opts?: RequestOptions): Promise<UpgradeLogResp> => {
    const r = await get<UpgradeLogResp>('/api/system/upgrade/log', { lines: p.lines, after: p.after }, opts)
    return {
      entries: list(r.entries).map((e) => ({
        time: e.time || 0,
        priority: Number.isFinite(e.priority) ? e.priority : 6,
        pid: e.pid || 0,
        system: !!e.system,
        message: e.message || '',
      })),
      cursor: r.cursor || '',
    }
  },
  /**
   * Needs 2FA; refused while an upgrade runs. `delaySec` 0-3600 (the server
   * waits at least 5 s so the answer gets out). Returns when it will happen
   * (0 = the answer did not say: read the status again).
   */
  systemReboot: async (delaySec: number): Promise<number> =>
    (await post<{ reboot_at?: number }>('/api/system/reboot', { delay_sec: delaySec })).reboot_at || 0,
  /** Cancels a scheduled reboot. */
  systemRebootCancel: () => post<unknown>('/api/system/reboot/cancel'),

  // ---- updating the panel itself ----
  /** `refresh` asks the release source now; otherwise the server reuses its answer for up to 6 hours. */
  updateStatus: async (refresh = false, opts?: RequestOptions) =>
    updateStatus(await get<UpdateStatus>('/api/update', { refresh: refresh ? 1 : undefined }, opts)),
  /** `version` is the newest release's tag as shown; once it is installed the panel restarts. */
  updateApply: async (version: string) => (await post<JobStartResp>('/api/update/apply', { version })).job,
  updateSettings: async (settings: UpdateSettings) =>
    updateStatus(await post<UpdateStatus>('/api/update/settings', settings)),

  // ---- the overview page ----
  board: async (range: BoardRange, opts?: RequestOptions): Promise<Board> => {
    const b = await get<Board>('/api/monitor/board', { range }, opts)
    b.items = list(b.items)
    b.events = list(b.events)
    return b
  },

  watchItem: async (kind: WatchKind, name: string, range: BoardRange, opts?: RequestOptions): Promise<WatchItem> => {
    const w = await get<WatchItem>('/api/monitor/item', { kind, name, range }, opts)
    w.events = list(w.events)
    w.incidents = list(w.incidents)
    w.uptime = list(w.uptime)
    return w
  },
  /** `from` and `to` in Unix seconds, within the last 30 days */
  watchUsage: async (from: number, to: number, opts?: RequestOptions): Promise<WatchUsage> => {
    const u = await get<WatchUsage>('/api/monitor/usage', { from: Math.round(from), to: Math.round(to) }, opts)
    u.items = list(u.items)
    return u
  },
  incident: async (id: number, opts?: RequestOptions): Promise<IncidentDetail> => {
    const d = await get<IncidentDetail>('/api/health/incident', { id }, opts)
    d.sites = list(d.sites)
    d.changes = list(d.changes)
    d.events = list(d.events)
    d.usage.items = list(d.usage.items)
    return d
  },
  /** what was logged from two minutes before an incident to ten minutes into it */
  incidentLog: async (id: number, opts?: RequestOptions): Promise<IncidentLog> => {
    const l = await get<IncidentLog>('/api/health/incident/log', { id }, opts)
    l.entries = list(l.entries)
    return l
  },

  // ---- the administrator's own thresholds, quiet hours, maintenance, reports ----
  ai: (opts?: RequestOptions) => get<AIConf>('/api/ai', undefined, opts),
  /** Needs 2FA. When on, one small question checks the key and the model. */
  aiSet: (c: AIConf) => post<AIConf>('/api/ai', aiBody(c)),
  /** Needs 2FA. The models the key in the form (or the stored one) can use. */
  aiModels: async (c: AIConf): Promise<string[]> => list((await post<{ models: string[] }>('/api/ai/models', aiBody(c))).models),
  aiChats: async (opts?: RequestOptions): Promise<AIChat[]> => list((await get<{ chats: AIChat[] }>('/api/ai/chats', undefined, opts)).chats),
  aiChat: async (id: number, opts?: RequestOptions): Promise<AIChatFull> => aiChat(await get<AIChatFull>('/api/ai/chat', { id }, opts)),
  /** chat 0 = a new conversation */
  aiAsk: (chat: number, text: string) => post<AIChat>('/api/ai/ask', { chat, text }),
  aiStop: () => post<unknown>('/api/ai/stop', {}),
  aiForget: (id: number) => post<unknown>('/api/ai/forget', { id }),
  alertPlan: async (opts?: RequestOptions): Promise<AlertPlan> => alertPlan(await get<AlertPlan>('/api/alerts/plan', undefined, opts)),
  /** Needs 2FA. The whole plan as it should be. */
  alertPlanSet: async (p: AlertPlan): Promise<AlertPlan> => alertPlan(await post<AlertPlan>('/api/alerts/plan', p)),
  report: (kind: ReportKind, opts?: RequestOptions) => get<{ subject: string; text: string }>('/api/alerts/report', { kind }, opts),
  /** Needs 2FA. Sends it now. */
  reportSend: (kind: ReportKind) => post<unknown>('/api/alerts/report', { kind }),

  // ---- health ----
  health: async (opts?: RequestOptions): Promise<HealthResp> => {
    const r = await get<HealthResp>('/api/health', undefined, opts)
    r.checks = list(r.checks).map((c) => ({
      ...c,
      where: c.where || '',
      value: c.value || '',
      detail: c.detail || '',
      hint: c.hint || '',
      link: c.link || '',
      fix: c.fix?.id ? c.fix : null,
      since: c.since || 0,
      incident: c.incident || 0,
      ignored: !!c.ignored,
      ignored_until: c.ignored_until || 0,
    }))
    const a = r.attacks
    r.attacks = {
      panel_fails: a?.panel_fails || 0,
      ssh_fails: a?.ssh_fails || 0,
      probes: a?.probes || 0,
      bans: a?.bans || 0,
      new_bans: a?.new_bans || 0,
      top: list(a?.top),
      ssh_password_auth: !!a?.ssh_password_auth,
    }
    return r
  },
  /** Hides problems for `hours` (0 = until they are watched again), or watches them again (needs 2FA). */
  healthIgnore: (keys: string[], on: boolean, hours = 0) => post<unknown>('/api/health/ignore', { keys, on, hours }),
  alerts: () => get<AlertsConf>('/api/alerts'),
  alertsSet: (c: AlertsConf) => post<AlertsConf>('/api/alerts', alertsBody(c)),
  /** Sends a message with what is in the form, saved or not. */
  alertsTest: (channel: 'telegram' | 'email', c: AlertsConf) =>
    post<unknown>('/api/alerts/test', { channel, ...alertsBody(c) }),
  /** Who wrote to the bot lately. An empty token = the stored one. */
  alertsChats: async (token: string): Promise<{ bot: string; chats: AlertsChat[] }> => {
    const r = await post<{ bot: string; chats: AlertsChat[] }>('/api/alerts/telegram-chats', { telegram_token: token })
    return { bot: r.bot || '', chats: list(r.chats) }
  },
  /** Runs one of the repairs the core offers on a check (HealthCheck.fix.id). */
  healthFix: async (id: string) => (await post<JobStartResp>('/api/health/fix', { id })).job,
  /** Newest first; the next page is `before` = the smallest id seen. Fewer than `limit` rows = the end. */
  healthIncidents: async (p: { before?: number; limit: number }, opts?: RequestOptions): Promise<Incident[]> =>
    list((await get<IncidentsResp>('/api/health/incidents', { before: p.before || undefined, limit: p.limit }, opts)).incidents),
  healthHistory: async (range: HealthRange, opts?: RequestOptions): Promise<HealthHistory> => {
    const h = await get<HealthHistory>('/api/health/history', { range }, opts)
    return {
      step_sec: h.step_sec || 60,
      t: list(h.t),
      cpu: list(h.cpu),
      mem: list(h.mem),
      swap: list(h.swap),
      load: list(h.load),
      disk: list(h.disk),
      rx: list(h.rx),
      tx: list(h.tx),
      disk_read: list(h.disk_read),
      disk_write: list(h.disk_write),
      db_conns: list(h.db_conns),
      redis_mem: list(h.redis_mem),
      fails: list(h.fails),
    }
  },

  // ---- audit & login history ----
  audit: async (p: ListParams) => page(await get<Page<AuditEntry>>('/api/audit', listQuery(p))),
  auditVerify: () => get<AuditVerifyResp>('/api/audit/verify'),
  logins: async (p: ListParams) => page(await get<Page<LoginAttempt>>('/api/logins', listQuery(p))),

  // ---- system journal, the panel's request log ----
  /** Without `after`: the last `lines` lines (oldest first). With it: only lines newer than that cursor. */
  systemLogs: async (p: SystemLogParams, opts?: RequestOptions): Promise<SystemLogResp> => {
    const r = await get<SystemLogResp>(
      '/api/logs/system',
      {
        source: p.source,
        unit: p.source === 'unit' ? p.unit : undefined,
        priority: p.priority || undefined,
        q: p.q?.trim() || undefined,
        lines: p.lines,
        after: p.after || undefined,
      },
      opts,
    )
    return {
      entries: list(r.entries).map((e) => ({
        time: e.time || 0,
        priority: Number.isFinite(e.priority) ? e.priority : 6,
        unit: e.unit || '',
        ident: e.ident || '',
        pid: e.pid || 0,
        message: e.message || '',
      })),
      cursor: r.cursor || '',
    }
  },
  logUnits: async (opts?: RequestOptions): Promise<LogUnit[]> =>
    list((await get<LogUnitsResp>('/api/logs/units', undefined, opts)).units),
  /** Same cursor rules as systemLogs; `q` matches the path, the address or the status. */
  requestLogs: async (p: { q?: string; lines: number; after?: string }, opts?: RequestOptions): Promise<RequestLogResp> => {
    const r = await get<RequestLogResp>(
      '/api/logs/requests',
      { q: p.q?.trim() || undefined, lines: p.lines, after: p.after || undefined },
      opts,
    )
    return {
      entries: list(r.entries).map((e) => ({
        time: e.time || 0,
        method: e.method || '',
        path: e.path || '',
        status: e.status || 0,
        ip: e.ip || '',
        ms: e.ms || 0,
      })),
      cursor: r.cursor || '',
    }
  },

  // ---- firewall ----
  firewallStatus: async (): Promise<FirewallStatus> => {
    const s = await get<FirewallStatus>('/api/firewall/status')
    s.ssh_ports = list(s.ssh_ports)
    s.web_ports = list(s.web_ports)
    s.bans = list(s.bans)
    return s
  },
  /** The bans in force, longest first, a page at a time. */
  firewallBans: async (p: BansParams, opts?: RequestOptions): Promise<BansResp> => {
    const r = await get<BansResp>(
      '/api/firewall/bans',
      { q: p.q?.trim() || undefined, limit: p.limit, offset: p.offset || undefined },
      opts,
    )
    return { total: r.total || 0, all: r.all || 0, items: list(r.items) }
  },
  firewallUnban: (ip: string) => post<unknown>('/api/firewall/unban', { ip }),
  /** Bans one address on every port for a while (needs 2FA). */
  firewallBan: (req: FirewallBanReq) => post<unknown>('/api/firewall/ban', req),
  /** Bans up to 200 addresses (needs 2FA); refusals (own address, an administrator's…) come back in `results`. */
  firewallBanMany: async (req: FirewallBanManyReq) =>
    bulkResp(await post<FirewallBulkResp>('/api/firewall/ban-many', req)),
  firewallUnbanMany: async (ips: string[]) =>
    bulkResp(await post<FirewallBulkResp>('/api/firewall/unban-many', { ips })),

  // ---- automatic bans: thresholds ----
  securityGuard: async (opts?: RequestOptions): Promise<GuardSettingsResp> =>
    guardResp(await get<GuardSettingsResp>('/api/security/guard', undefined, opts)),
  /** Needs 2FA; the server checks every rule. */
  securityGuardSet: async (settings: GuardSettings): Promise<GuardSettingsResp> =>
    guardResp(await post<GuardSettingsResp>('/api/security/guard', settings)),

  // ---- attacking addresses ----
  securityAttackers: async (p: AttackersParams, opts?: RequestOptions): Promise<AttackersResp> => {
    const r = await get<AttackersResp>(
      '/api/security/attackers',
      { hours: p.hours, q: p.q?.trim() || undefined, limit: p.limit, offset: p.offset || undefined },
      opts,
    )
    return { total: r.total || 0, items: list(r.items).map(attackerRow) }
  },
  /** The address's counts over the last `hours` and its last 200 events, newest first. */
  securityAttacker: async (ip: string, hours: number, opts?: RequestOptions): Promise<AttackerDetail> => {
    const r = await get<AttackerDetail>('/api/security/attackers/detail', { ip, hours }, opts)
    return {
      row: attackerRow(r.row ?? ({ ip } as AttackerRow)),
      events: list(r.events).map((e) => ({
        time: e.time || 0,
        kind: e.kind || '',
        detail: e.detail || '',
        count: e.count || 0,
      })),
    }
  },
  firewallRules: async (opts?: RequestOptions) =>
    firewallRules(await get<FirewallRules>('/api/firewall/rules', undefined, opts)),
  /** Live at once (needs 2FA), but rolls back by itself at `pending_until` unless confirmed. */
  firewallApply: async (set: FirewallRulesSet) => firewallRules(await post<FirewallRules>('/api/firewall/rules', set)),
  firewallConfirm: async () => firewallRules(await post<FirewallRules>('/api/firewall/confirm', {})),
  /** Back to the rules from before the pending change. */
  firewallRollback: async () => firewallRules(await post<FirewallRules>('/api/firewall/rollback', {})),

  // ---- Go projects ----
  /** In the list, `env` is not filled (it arrives as []). Go projects by default; `runtime` "python", "node" or "all". */
  projects: async (opts?: RequestOptions, runtime?: 'python' | 'node' | 'all'): Promise<ProjectListResp> => {
    const r = await get<ProjectListResp>('/api/projects', runtime ? { runtime } : undefined, opts)
    r.projects = list(r.projects).map(project)
    r.defaults.pythons = list(r.defaults.pythons)
    r.defaults.nodes = list(r.defaults.nodes)
    return r
  },
  /** Python projects: makes the environment and installs the packages (a job), then restarts it. */
  projectPythonInstall: (name: string) => post<JobStartResp>(projectUrl(name, '/python-install')),
  python: async (opts?: RequestOptions): Promise<PythonInfo> => {
    const r = await get<PythonInfo>('/api/python', undefined, opts)
    return {
      uv: r.uv || '',
      uv_wanted: r.uv_wanted || '',
      dir: r.dir || '',
      installed: list(r.installed).map((v) => ({ ...v, upgrade: v.upgrade || '', projects: list(v.projects) })),
      available: list(r.available),
      job: r.job ?? null,
    }
  },
  /** `version` is a minor version ("3.13"); each answers with a job. Uninstalling needs 2FA. */
  installPython: (version: string) => post<JobStartResp>('/api/python/install', { version }),
  upgradePython: (version: string) => post<JobStartResp>('/api/python/upgrade', { version }),
  uninstallPython: (version: string) => post<JobStartResp>('/api/python/uninstall', { version }),
  /** What each website received over the last `window` minutes (1, 5, 15 or 60). */
  traffic: async (window: number, opts?: RequestOptions): Promise<TrafficResp> => {
    const r = await get<TrafficResp>('/api/traffic', { window }, opts)
    r.sites = list(r.sites).map(trafficSite)
    return r
  },
  trafficSite: async (name: string, window: number, opts?: RequestOptions): Promise<TrafficDetail> => {
    const r = await get<TrafficDetail>('/api/traffic/site', { name, window }, opts)
    return { ...r, ...trafficSite(r), ip_list: list(r.ip_list), paths: list(r.paths), uas: list(r.uas) }
  },
  trafficSuspects: async (p: SuspectsFilter & { limit: number; offset: number }, opts?: RequestOptions): Promise<TrafficSuspectsResp> =>
    trafficSuspects(await get<TrafficSuspectsResp>('/api/traffic/suspects', { ...p }, opts)),
  /** Needs 2FA. Bans every address the filter finds. */
  trafficBanAll: (filter: SuspectsFilter, hours: number, reason: string) =>
    post<TrafficBanAllResp>('/api/traffic/suspects/ban', { ...filter, hours, reason }),
  /** Needs 2FA. Replaces the list; bans of addresses on it are lifted. */
  trafficNever: async (items: NeverBan[]): Promise<TrafficSuspectsResp> =>
    trafficSuspects(await post<TrafficSuspectsResp>('/api/traffic/never', { items })),
  /** Needs 2FA. What websites do by themselves when attacked. */
  trafficGuard: (names: string[], auto: boolean, attack: boolean) => post<object>('/api/traffic/guard', { names, auto, attack }),
  /** Needs 2FA. Cloudflare's Under Attack mode, for an hour. */
  trafficAttack: (name: string, on: boolean) => post<object>('/api/traffic/attack', { name, on }),
  cloudflare: async (opts?: RequestOptions): Promise<CloudflareResp> => cloudflareResp(await get<CloudflareResp>('/api/cloudflare', undefined, opts)),
  /** The addresses refused at Cloudflare, newest first; firewallUnbanMany lets them back in there too. */
  cloudflareBlocked: async (p: BansParams, opts?: RequestOptions): Promise<CloudflareBlockedResp> => {
    const r = await get<CloudflareBlockedResp>(
      '/api/cloudflare/blocked',
      { q: p.q?.trim() || undefined, limit: p.limit, offset: p.offset || undefined },
      opts,
    )
    return { total: r.total || 0, all: r.all || 0, items: list(r.items).map((b) => ({ ...b, domains: list(b.domains) })) }
  },
  /** Needs 2FA. Checks the token with Cloudflare before it is kept. */
  cloudflareConnect: async (token: string): Promise<CloudflareResp> =>
    cloudflareResp(await post<CloudflareResp>('/api/cloudflare/connect', { token })),
  /** Needs 2FA. Its rules are taken back in the background. */
  cloudflareRemove: async (id: string): Promise<CloudflareResp> =>
    cloudflareResp(await post<CloudflareResp>('/api/cloudflare/remove', { id })),
  trafficApis: async (name: string, window: number, opts?: RequestOptions): Promise<TrafficApis> => {
    const r = await get<TrafficApis>('/api/traffic/apis', { name, window }, opts)
    return { ...r, apis: list(r.apis) }
  },
  /** The level of one API of a website (needs 2FA). */
  siteApiRule: (req: SiteApiReq) => post<SiteApiResp>('/api/sites/api-rule', req),
  /** Node.js projects: installs the packages (a job), then restarts it. */
  projectNodeInstall: (name: string) => post<JobStartResp>(projectUrl(name, '/node-install')),
  node: async (opts?: RequestOptions): Promise<NodeInfo> => {
    return nodeInfo(await get<NodeInfo>('/api/node', undefined, opts))
  },
  /** The version the Terminal runs as node, npm and npx ("" removes it). */
  setNodeDefault: async (version: string) => nodeInfo(await post<NodeInfo>('/api/node/default', { version })),
  /** `version` is a major version ("24"); each answers with a job. Uninstalling needs 2FA. */
  installNode: (version: string) => post<JobStartResp>('/api/node/install', { version }),
  upgradeNode: (version: string) => post<JobStartResp>('/api/node/upgrade', { version }),
  uninstallNode: (version: string) => post<JobStartResp>('/api/node/uninstall', { version }),
  php: async (opts?: RequestOptions): Promise<PhpInfo> => {
    const r = await get<PhpInfo>('/api/php', undefined, opts)
    return {
      source: r.source || '',
      repo: !!r.repo,
      installed: list(r.installed).map((v) => ({ ...v, upgrade: v.upgrade || '', eol: !!v.eol, sites: list(v.sites) })),
      available: list(r.available),
      job: r.job ?? null,
      brotli: !!r.brotli,
    }
  },
  pma: async (opts?: RequestOptions): Promise<PmaStatus> => {
    const r = await get<PmaStatus>('/api/phpmyadmin', undefined, opts)
    return { ...r, allow: list(r.allow), php_versions: list(r.php_versions), job: r.job ?? null }
  },
  /** Installs phpMyAdmin, or brings it to the panel's release (the fields are then ignored): a job. */
  pmaInstall: (req: PmaInstallReq) => post<JobStartResp>('/api/phpmyadmin/install', req),
  pmaSettings: (req: PmaSettingsReq) => post<PmaStatus>('/api/phpmyadmin/settings', req),
  /** Needs 2FA. */
  pmaUninstall: () => post<unknown>('/api/phpmyadmin/uninstall'),
  /** `version` is a minor version ("8.3"); each answers with a job. Uninstalling needs 2FA. */
  installPhp: (version: string) => post<JobStartResp>('/api/php/install', { version }),
  upgradePhp: (version: string) => post<JobStartResp>('/api/php/upgrade', { version }),
  uninstallPhp: (version: string) => post<JobStartResp>('/api/php/uninstall', { version }),
  phpExtensions: async (version: string, opts?: RequestOptions): Promise<PhpExtension[]> =>
    list((await get<{ extensions: PhpExtension[] }>('/api/php/extensions', { version }, opts)).extensions),
  /** Switching an extension on may install its package: a job; the version's websites restart. */
  setPhpExtension: (version: string, module: string, enabled: boolean) =>
    post<JobStartResp>('/api/php/extensions', { version, module, enabled }),
  phpConfig: async (version: string, opts?: RequestOptions) =>
    serviceConfig(await get<ServiceConfig>('/api/php/config', { version }, opts)),
  /** Needs 2FA. php-fpm -t refuses it: the previous files stay. The version's websites reload. */
  phpConfigSet: async (version: string, req: ServiceConfigSetReq) =>
    serviceConfig(await post<ServiceConfig>('/api/php/config', { version, ...req })),
  /** PHP websites: restart its php-fpm, or empty its page cache. */
  sitePhpAction: (name: string, action: 'restart' | 'purge') => post<unknown>(siteUrl(name, '/php'), { action }),
  /** Needs 2FA. Gives the PHP website's folder back to its own account. */
  siteFixPerms: (name: string) => post<unknown>(siteUrl(name, '/fix-perms')),
  project: async (name: string, opts?: RequestOptions) => project(await get<Project>(projectUrl(name), undefined, opts)),
  createProject: async (settings: ProjectSettings) => project(await post<Project>('/api/projects', settings)),
  updateProject: async (name: string, settings: ProjectSettings) => project(await post<Project>(projectUrl(name), settings)),
  deleteProject: (name: string) => post<unknown>(projectUrl(name, '/delete')),
  /** How many copies of the app run (1 = only itself). */
  projectCopies: async (name: string, copies: number, sticky: boolean) =>
    project(await post<Project>(projectUrl(name, '/copies'), { copies, sticky })),
  projectAction: (name: string, action: ProjectAction) => post<ProjectStatus>(projectUrl(name, '/action'), { action }),
  /** Stops whatever holds the project's port (never a system service) and starts the project. Needs 2FA. */
  projectFreePort: (name: string) => post<ProjectStatus>(projectUrl(name, '/free-port'), {}),
  /** Gives the project's user ownership of its directory and makes the program executable. */
  fixProjectPermissions: async (name: string) => project(await post<Project>(projectUrl(name, '/fix-permissions'))),
  /** Without `after`: the last `lines` lines. With it: only lines newer than that cursor. */
  projectLogs: async (name: string, p: { lines: number; after?: string }, opts?: RequestOptions): Promise<ProjectLogsResp> => {
    const r = await get<ProjectLogsResp>(projectUrl(name, '/logs'), { lines: p.lines, after: p.after }, opts)
    return { entries: list(r.entries), cursor: r.cursor || '' }
  },

  // ---- websites (nginx) ----
  sites: async (opts?: RequestOptions): Promise<SitesResp> => {
    const r = await get<SitesResp>('/api/sites', undefined, opts)
    const p = r.php
    return {
      sites: list(r.sites).map(site),
      server: webServer(r.server),
      php: {
        versions: list(p?.versions),
        memory_limit_mb: p?.memory_limit_mb || 0,
        children: p?.children || 0,
        pm: p?.pm || '',
        noexec_dirs: list(p?.noexec_dirs),
      },
    }
  },
  site: async (name: string, opts?: RequestOptions) => site(await get<Site>(siteUrl(name), undefined, opts)),
  /** An empty `name` is made from the first domain. */
  createSite: async (settings: SiteSettings) => site(await post<Site>('/api/sites', settings)),
  /** Shuts one website (visitors get a notice, its PHP stops) or opens it again (needs 2FA). */
  pauseSite: async (name: string, on: boolean) => site(await post<Site>(`${siteUrl(name)}/pause`, { on })),
  /** Takes a website off its project (it stays, visitors get a notice) or puts it back. */
  detachSite: async (name: string, on: boolean) => site(await post<Site>(`${siteUrl(name)}/detach`, { on })),
  /** Visitors from Cloudflare only, for several websites (needs 2FA). Looks at their DNS first. */
  sitesCloudflare: async (names: string[], on: boolean): Promise<SiteCloudflareResp> => {
    const r = await post<SiteCloudflareResp>('/api/sites/cloudflare', { names, on })
    return {
      done: r.done || 0,
      skipped: r.skipped || 0,
      problems: list(r.problems).map((p) => ({ ...p, addresses: list(p.addresses) })),
    }
  },
  /** One rate limit on several websites (needs 2FA); `rate` 0 switches it off. */
  sitesRateLimit: (names: string[], rule: SiteRateLimit) =>
    post<{ done: number; skipped: number }>('/api/sites/rate-limit', { names, ...rule }),
  updateSite: async (name: string, settings: SiteSettings) => site(await post<Site>(siteUrl(name), settings)),
  /** Needs 2FA. `deleteFiles` moves a static site's folder to the recycle bin; the certificate always goes. */
  deleteSite: (name: string, deleteFiles: boolean) =>
    post<unknown>(siteUrl(name, '/delete'), { delete_files: deleteFiles }),
  /** letsencrypt answers with a job to follow; custom and none with the updated site. */
  siteSsl: async (name: string, req: SiteSslReq): Promise<SiteSslResp> => {
    const r = await post<SiteSslResp>(siteUrl(name, '/ssl'), req)
    return { job: r.job ?? null, site: r.site ? site(r.site) : null }
  },
  siteNginx: async (name: string): Promise<SiteNginxResp> => siteNginx(await get<SiteNginxResp>(siteUrl(name, '/nginx'))),
  /** Needs 2FA. nginx -t refuses it: the previous file stays and the error says why. */
  setSiteNginx: async (name: string, ng: SiteNginx): Promise<SiteNginxResp> =>
    siteNginx(await post<SiteNginxResp>(siteUrl(name, '/nginx'), ng)),
  /** The file the panel would write with these snippets (nothing is saved). */
  previewSiteNginx: async (name: string, ng: Pick<SiteNginx, 'server' | 'location'>): Promise<string> =>
    (await post<{ file: string }>(siteUrl(name, '/nginx/preview'), { mode: 'panel', ...ng })).file || '',
  siteNginxVersion: async (name: string, id: number): Promise<SiteNginx> => {
    const r = await get<SiteNginx>(siteUrl(name, `/nginx/history/${id}`))
    return { mode: r.mode === 'full' ? 'full' : 'panel', server: r.server || '', location: r.location || '', full: r.full || '' }
  },
  /** Same cursor rules as projectLogs. */
  siteLogs: async (
    name: string,
    p: { source: SiteLogSource | (string & {}); lines: number; after?: string },
    opts?: RequestOptions,
  ): Promise<SiteLogsResp> => {
    const q = { source: p.source, lines: p.lines, after: p.after }
    const r = await get<SiteLogsResp>(siteUrl(name, '/logs'), q, opts)
    return { entries: list(r.entries), cursor: r.cursor || '' }
  },
  /** Customers' domains attached to the website (through the remote API or by hand). */
  customDomains: async (name: string, opts?: RequestOptions): Promise<CustomDomain[]> =>
    list((await get<CustomDomainsResp>(siteUrl(name, '/custom-domains'), undefined, opts)).domains).map(customDomain),
  addCustomDomain: async (name: string, domain: string): Promise<CustomDomain> =>
    customDomain(await post<CustomDomain>(siteUrl(name, '/custom-domains'), { domain })),
  removeCustomDomain: (name: string, domain: string) =>
    post<unknown>(siteUrl(name, '/custom-domains/remove'), { domain }),
  /** Asks Let's Encrypt for the name's certificate again now. */
  retryCustomDomain: async (name: string, domain: string): Promise<CustomDomain> =>
    customDomain(await post<CustomDomain>(siteUrl(name, '/custom-domains/ssl'), { domain })),

  // ---- remote API tokens ----
  apiTokens: async (): Promise<ApiToken[]> => list((await get<ApiTokensResp>('/api/api-tokens')).tokens).map(apiToken),
  /** Needs 2FA. The key is in the reply only. */
  createApiToken: async (req: ApiTokenCreateReq): Promise<ApiTokenCreateResp> => {
    const r = await post<ApiTokenCreateResp>('/api/api-tokens', req)
    return { key: r.key || '', token: apiToken(r.token) }
  },
  /** Needs 2FA. */
  revokeApiToken: (id: number) => post<unknown>('/api/api-tokens/revoke', { id }),

  /** Resolves the name on the server and compares it with this VPS's addresses. */
  siteCheck: async (domain: string, opts?: RequestOptions): Promise<DomainCheck> => {
    const r = await get<DomainCheck>('/api/sites/check', { domain }, opts)
    return {
      domain: r.domain || domain,
      addresses: list(r.addresses),
      points_here: !!r.points_here,
      server_ips: list(r.server_ips),
      error: r.error || '',
    }
  },

  // ---- file manager ----
  /** Empty `path` = the root (/www/wwwroot). */
  files: async (path: string, opts?: RequestOptions): Promise<FileListResp> => {
    const r = await get<FileListResp>('/api/files', { path }, opts)
    r.entries = list(r.entries)
    return r
  },
  fileRead: (path: string) => get<FileReadResp>('/api/files/read', { path }),
  fileSearch: async (path: string, q: string, opts?: RequestOptions): Promise<FileSearchResp> => {
    const r = await get<FileSearchResp>('/api/files/search', { path, q }, opts)
    r.entries = list(r.entries)
    return r
  },
  fileSize: (path: string) => get<FileSizeResp>('/api/files/size', { path }),
  fileOwners: async (): Promise<string[]> => list((await get<{ owners: string[] | null }>('/api/files/owners')).owners),
  fileWrite: async (req: FileWriteReq) => (await post<FileEntryResp>('/api/files/write', req)).entry,
  fileMkdir: async (path: string) => (await post<FileEntryResp>('/api/files/mkdir', { path })).entry,
  fileRename: async (path: string, name: string) => (await post<FileEntryResp>('/api/files/rename', { path, name })).entry,
  /** Copies `sources` into the directory `dest`; without `overwrite` an existing name fails with code "exists". */
  fileCopy: (sources: string[], dest: string, overwrite = false) =>
    post<unknown>('/api/files/copy', { sources, dest, overwrite }),
  fileMove: (sources: string[], dest: string, overwrite = false) =>
    post<unknown>('/api/files/move', { sources, dest, overwrite }),
  /** To the recycle bin, or for good with `permanent`. */
  fileDelete: (paths: string[], permanent = false) => post<unknown>('/api/files/delete', { paths, permanent }),
  fileChmod: (paths: string[], mode: string, recursive: boolean) =>
    post<unknown>('/api/files/chmod', { paths, mode, recursive }),
  fileChown: (paths: string[], owner: string, recursive: boolean) =>
    post<unknown>('/api/files/chown', { paths, owner, recursive }),
  /** Tags and a note on a path; both empty clears them. */
  fileLabel: (path: string, tags: string[], note: string) => post<unknown>('/api/files/label', { path, tags, note }),
  fileExtract: async (path: string, dest: string, overwrite: boolean): Promise<FileExtractResp> => {
    const r = await post<FileExtractResp>('/api/files/extract', { path, dest, overwrite })
    r.skipped = list(r.skipped)
    r.made = list(r.made)
    return r
  },
  /** `dest` is the new archive; its name ends in .zip or .tar.gz. */
  fileCompress: async (paths: string[], dest: string) =>
    (await post<FileEntryResp>('/api/files/compress', { paths, dest })).entry,
  /** The file is the raw request body; `opts.onProgress` reports the upload. */
  fileUpload: async (dir: string, name: string, file: Blob, overwrite: boolean, opts?: UploadOptions) => {
    const qs = new URLSearchParams({ dir, name })
    if (overwrite) qs.set('overwrite', '1')
    return (await upload<FileEntryResp>('PUT', `/api/files/upload?${qs}`, file, opts)).entry
  },
  /** For a plain link: the browser downloads it with the session cookie (a directory comes as .zip). */
  fileDownloadUrl: (path: string): string => `/api/files/download?${new URLSearchParams({ path })}`,
  /** For an <img>: images only. `v` (its time) makes a changed file a new address. */
  fileViewUrl: (path: string, v: number): string => `/api/files/view?${new URLSearchParams({ path, v: String(v) })}`,
  trash: async (): Promise<TrashItem[]> => list((await get<{ items: TrashItem[] | null }>('/api/files/trash')).items),
  trashRestore: (id: string) => post<unknown>('/api/files/trash/restore', { id }),
  /** An empty id empties the bin. */
  trashPurge: (id: string) => post<unknown>('/api/files/trash/purge', { id }),

  // ---- services (MariaDB, Redis) and their background jobs ----
  services: async (opts?: RequestOptions): Promise<ServiceInfo[]> =>
    list((await get<{ services: ServiceInfo[] | null }>('/api/services', undefined, opts)).services).map((s) => ({
      ...s,
      versions: list(s.versions),
      upgrades: list(s.upgrades),
      series: s.series || '',
      source: s.source || '',
      enabled: !!s.enabled,
      log_sources: list(s.log_sources),
      data_dir: s.data_dir || '',
    })),
  /** An empty version installs the default series. */
  serviceInstall: async (name: string, version = '') =>
    (await post<JobStartResp>(serviceUrl(name, '/install'), version ? { version } : {})).job,
  /** Moves MariaDB to a newer release series (every database is backed up first). */
  serviceUpgrade: async (name: string, version: string) =>
    (await post<JobStartResp>(serviceUrl(name, '/upgrade'), { version })).job,
  /** start, stop, restart; enable / disable = start at boot or not */
  serviceAction: (name: string, action: ServiceAction) => post<unknown>(serviceUrl(name, '/action'), { action }),
  /** Same cursor rules as projectLogs; `source` is one of the service's `log_sources`. */
  serviceLogs: async (
    name: string,
    p: { source: string; lines: number; after?: string },
    opts?: RequestOptions,
  ): Promise<ServiceLogsResp> => {
    const r = await get<ServiceLogsResp>(serviceUrl(name, '/logs'), p, opts)
    return { entries: list(r.entries), cursor: r.cursor || '' }
  },
  serviceConfig: async (name: string, opts?: RequestOptions) =>
    serviceConfig(await get<ServiceConfig>(serviceUrl(name, '/config'), undefined, opts)),
  /** Writes the configuration and restarts the service; on failure the old configuration is back. */
  serviceConfigSet: async (name: string, req: ServiceConfigSetReq) =>
    serviceConfig(await post<ServiceConfig>(serviceUrl(name, '/config'), req)),
  /** Without `keepData` the data directory goes too (MariaDB: each database is backed up first). */
  serviceUninstall: async (name: string, keepData: boolean) =>
    (await post<JobStartResp>(serviceUrl(name, '/uninstall'), { keep_data: keepData })).job,
  /** New log lines from index `after` on; `next` is the `after` of the following call. */
  job: async (id: string, after: number, opts?: RequestOptions): Promise<JobResp> => {
    const r = await get<JobResp>(`/api/jobs/${encodeURIComponent(id)}`, { after }, opts)
    return { job: r.job, lines: list(r.lines), next: Number.isFinite(r.next) ? r.next : after }
  },

  mariadb: async (opts?: RequestOptions): Promise<MariaDBStatus> => {
    const s = await get<MariaDBStatus>('/api/mariadb', undefined, opts)
    s.databases = list(s.databases).map((d) => ({ ...d, users: list(d.users) }))
    s.users = list(s.users).map((u) => ({ ...u, databases: list(u.databases) }))
    s.tuning ??= { buffer_pool_mb: 0, log_file_mb: 0, max_connections: 0, tmp_table_mb: 0 }
    return s
  },
  mariadbCreate: (req: MariaDBCreateReq) => post<MariaDBCreateResp>('/api/mariadb/databases', req),
  mariadbDrop: (database: string, dropUsers: boolean) =>
    post<unknown>('/api/mariadb/databases/delete', { database, drop_users: dropUsers }),
  /** An empty password: the server generates one. */
  mariadbPassword: (user: string, password: string) =>
    post<MariaDBPasswordResp>('/api/mariadb/users/password', { user, password }),
  /** Reads back a user's stored password (2FA re-check; every read is audited). */
  mariadbPasswordShow: (user: string) => post<MariaDBPasswordResp>('/api/mariadb/users/password/show', { user }),
  /** Re-applies the auto-tuned configuration and restarts MariaDB. */
  mariadbTune: () => post<unknown>('/api/mariadb/tune'),
  mariadbSlow: async (hours: number, opts?: RequestOptions): Promise<MariaDBSlow> => {
    const r = await get<MariaDBSlow>('/api/mariadb/slow', { hours }, opts)
    return { ...r, queries: list(r.queries).map((q) => ({ ...q, columns: list(q.columns) })) }
  },
  /** Makes an index while the applications go on (2FA re-check; a job). */
  mariadbIndex: async (database: string, table: string, columns: string[]) =>
    (await post<JobStartResp>('/api/mariadb/index', { database, table, columns })).job,
  /** An empty database backs up every database, one file each. */
  mariadbBackup: async (database: string) => (await post<JobStartResp>('/api/mariadb/backups', { database })).job,
  mariadbBackups: async (opts?: RequestOptions): Promise<MariaDBBackupsResp> => {
    const r = await get<MariaDBBackupsResp>('/api/mariadb/backups', undefined, opts)
    return { backups: list(r.backups), keep_days: r.keep_days || 0 }
  },
  mariadbBackupDelete: (id: string) => post<unknown>('/api/mariadb/backups/delete', { id }),
  mariadbRestore: async (id: string, database: string) =>
    (await post<JobStartResp>('/api/mariadb/backups/restore', { id, database })).job,
  /** For a plain link: the browser downloads the dump with the session cookie. */
  mariadbBackupUrl: (id: string): string => `/api/mariadb/backups/download?${new URLSearchParams({ id })}`,
  /** A .sql or .sql.gz file as the raw body, run into `database`. */
  mariadbImport: async (database: string, file: Blob, opts?: UploadOptions) =>
    (await upload<JobStartResp>('PUT', `/api/mariadb/import?${new URLSearchParams({ database })}`, file, opts)).job,

  redis: (opts?: RequestOptions) => get<RedisStatus>('/api/redis', undefined, opts),
  redisSettings: (req: RedisSettingsReq) => post<RedisStatus>('/api/redis/settings', req),
  /** The projects' own Redis users. Fails with code not_installed when Redis is not installed. */
  redisUsers: async (opts?: RequestOptions): Promise<RedisUser[]> =>
    list((await get<RedisUsersResp>('/api/redis/users', undefined, opts)).users).map(redisUser),
  /** Needs 2FA. Creates or updates a project's user; `set_env` also restarts the project. */
  redisUserSet: async (req: RedisUserSetReq) => redisUser(await post<RedisUser>('/api/redis/users', req)),
  /** Needs 2FA. The keys stay; so do the REDIS_* variables already in the project's environment. */
  redisUserDelete: (name: string) => post<unknown>('/api/redis/users/delete', { name }),

  /** `match` is a pattern that follows the scope's prefix. */
  redisKeys: async (scope: RedisScope, match: string): Promise<RedisKeysResp> => {
    const r = await post<RedisKeysResp>('/api/redis/keys', { ...scope, match })
    return { ...r, keys: list(r.keys) }
  },
  redisValue: async (scope: RedisScope, k: RedisKeyRef): Promise<RedisValue> => {
    const r = await post<RedisValue>('/api/redis/value', { ...scope, db: k.db, id: k.id })
    return { ...r, items: list(r.items) }
  },
  redisKeysDelete: (scope: RedisScope, what: { keys?: RedisKeyRef[]; match?: string }) =>
    post<{ deleted: number; complete: boolean }>('/api/redis/keys/delete', { ...scope, ...what }),
  /** 0 = never expires */
  redisTtl: (scope: RedisScope, k: RedisKeyRef, ttl: number) =>
    post<unknown>('/api/redis/keys/ttl', { ...scope, db: k.db, id: k.id, ttl }),
  redisOverview: async (opts?: RequestOptions): Promise<RedisOverview> => {
    const r = await get<RedisOverview>('/api/redis/overview', undefined, opts)
    return { ...r, groups: list(r.groups) }
  },
  redisFlush: () => post<unknown>('/api/redis/flush'),
  siteRedisPrefix: (name: string, prefix: string) => post<unknown>(`/api/sites/${encodeURIComponent(name)}/redis-prefix`, { prefix }),

  // ---- scheduled tasks (cron) ----
  tasks: async (opts?: RequestOptions): Promise<TasksResp> => {
    const r = await get<TasksResp>('/api/tasks', undefined, opts)
    return { tasks: list(r.tasks).map(task), timezone: r.timezone || '' }
  },
  task: async (id: number, opts?: RequestOptions): Promise<TaskDetail> => {
    const r = await get<TaskDetail>(taskUrl(id), undefined, opts)
    return { task: task(r.task), runs: list(r.runs) }
  },
  /** A shell task needs 2FA (the API layer asks for it). */
  createTask: async (s: TaskSettings) => task(await post<Task>('/api/tasks', s)),
  updateTask: async (s: TaskSettings) => task(await post<Task>(taskUrl(s.id), s)),
  deleteTask: (id: number) => post<unknown>(taskUrl(id, '/delete'), {}),
  toggleTask: async (id: number, enabled: boolean) => task(await post<Task>(taskUrl(id, '/toggle'), { enabled })),
  runTask: async (id: number): Promise<TaskRun> => (await post<{ run: TaskRun }>(taskUrl(id, '/run'), {})).run,
  taskRunLog: (id: number, run: number, opts?: RequestOptions) =>
    get<TaskRunLog>(taskUrl(id, `/runs/${run}`), undefined, opts),
  taskPreview: async (schedule: ScheduleSpec, opts?: RequestOptions): Promise<TaskPreview> => {
    const r = await post<TaskPreview>('/api/tasks/preview', { schedule }, opts)
    return { ...r, next: list(r.next) }
  },

  // ---- backups and storages ----
  backups: async (opts?: RequestOptions): Promise<BackupsResp> => {
    const r = await get<BackupsResp>('/api/backups', undefined, opts)
    return { backups: list(r.backups).map(backup), targets: list(r.targets), free_bytes: r.free_bytes ?? -1 }
  },
  deleteBackup: (id: number) => post<unknown>(`/api/backups/${id}/delete`, {}),
  /** Needs 2FA. Runs as a background job. */
  restoreBackup: async (id: number, req: BackupRestoreReq) =>
    (await post<JobStartResp>(`/api/backups/${id}/restore`, req)).job,
  /** For a plain link: the browser downloads it with the session cookie. */
  backupUrl: (id: number): string => `/api/backups/${id}/download`,
  backupTargets: async (opts?: RequestOptions): Promise<BackupTarget[]> =>
    list((await get<{ targets: BackupTarget[] }>('/api/backup-targets', undefined, opts)).targets),
  /** Needs 2FA. id 0 creates. */
  saveBackupTarget: (t: BackupTarget) => post<BackupTarget>('/api/backup-targets', t),
  /** Needs 2FA. */
  deleteBackupTarget: (id: number) => post<unknown>(`/api/backup-targets/${id}/delete`, {}),
  testBackupTarget: (id: number) => post<BackupTargetTest>(`/api/backup-targets/${id}/test`, {}),

  // ---- browser terminal ----
  terminalSessions: async (opts?: RequestOptions): Promise<TermListResp> => {
    const r = await get<TermListResp>('/api/terminal/sessions', undefined, opts)
    return { ...r, sessions: list(r.sessions) }
  },
  closeTerminal: (id: string) => post<unknown>('/api/terminal/sessions/close', { id }),
  /** The websocket a terminal runs on (same origin; the session cookie goes along). */
  terminalSocketUrl: (cols: number, rows: number): string => {
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
    return `${proto}//${location.host}/api/terminal/ws?cols=${cols}&rows=${rows}`
  },
}
