// One function per endpoint. Go encodes nil slices as JSON null, so every
// array in a response is normalised to [] here and pages can iterate freely.

import { get, post, upload, type RequestOptions, type UploadOptions } from './http'
import type {
  AuditEntry,
  AuditVerifyResp,
  ChangePasswordReq,
  ElevateResp,
  EnrollConfirmResp,
  EnrollStartResp,
  FirewallStatus,
  History,
  ListParams,
  LoginAttempt,
  MeResp,
  Overview,
  Page,
  Project,
  ProjectAction,
  ProjectListResp,
  ProjectLogsResp,
  ProjectSettings,
  ProjectStatus,
  ProjectUploadResp,
  RecoveryCodesResp,
  SessionInfo,
  SessionsResp,
  StageResp,
  TuningResp,
} from './types'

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
  p.writable = list(p.writable)
  p.exec = p.exec || ''
  p.releases = list(p.releases)
  return p
}

const projectUrl = (name: string, rest = ''): string => `/api/projects/${encodeURIComponent(name)}${rest}`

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

  // ---- audit & login history ----
  audit: async (p: ListParams) => page(await get<Page<AuditEntry>>('/api/audit', listQuery(p))),
  auditVerify: () => get<AuditVerifyResp>('/api/audit/verify'),
  logins: async (p: ListParams) => page(await get<Page<LoginAttempt>>('/api/logins', listQuery(p))),

  // ---- firewall ----
  firewallStatus: async (): Promise<FirewallStatus> => {
    const s = await get<FirewallStatus>('/api/firewall/status')
    s.ssh_ports = list(s.ssh_ports)
    s.web_ports = list(s.web_ports)
    s.bans = list(s.bans)
    return s
  },
  firewallUnban: (ip: string) => post<unknown>('/api/firewall/unban', { ip }),

  // ---- Go projects ----
  /** In the list, `env` and `releases` are not filled (they arrive as []). */
  projects: async (opts?: RequestOptions): Promise<ProjectListResp> => {
    const r = await get<ProjectListResp>('/api/projects', undefined, opts)
    r.projects = list(r.projects).map(project)
    return r
  },
  project: async (name: string, opts?: RequestOptions) => project(await get<Project>(projectUrl(name), undefined, opts)),
  createProject: async (settings: ProjectSettings) => project(await post<Project>('/api/projects', settings)),
  updateProject: async (name: string, settings: ProjectSettings) => project(await post<Project>(projectUrl(name), settings)),
  deleteProject: (name: string) => post<unknown>(projectUrl(name, '/delete')),
  projectAction: (name: string, action: ProjectAction) => post<ProjectStatus>(projectUrl(name, '/action'), { action }),
  rollbackProject: async (name: string, release: string) =>
    project(await post<Project>(projectUrl(name, '/rollback'), { release })),
  /** Without `after`: the last `lines` lines. With it: only lines newer than that cursor. */
  projectLogs: async (name: string, p: { lines: number; after?: string }, opts?: RequestOptions): Promise<ProjectLogsResp> => {
    const r = await get<ProjectLogsResp>(projectUrl(name, '/logs'), { lines: p.lines, after: p.after }, opts)
    return { entries: list(r.entries), cursor: r.cursor || '' }
  },
  /**
   * Deploys a file: a Linux binary, a .zip or a .tar.gz (the server tells
   * them apart by content). It is the raw request body; `opts.onProgress`
   * reports the upload.
   */
  uploadBinary: async (name: string, file: Blob, opts?: UploadOptions): Promise<ProjectUploadResp> => {
    const r = await upload<ProjectUploadResp>('PUT', projectUrl(name, '/binary'), file, opts)
    r.notes = list(r.notes)
    return r
  },
}
