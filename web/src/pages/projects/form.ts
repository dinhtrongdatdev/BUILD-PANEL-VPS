// State and validation of the project settings form (create dialog and the
// "Cấu hình" card). The rules mirror what the server enforces, so mistakes
// are explained next to the field instead of coming back as one API error.

import type { Project, ProjectDefaults, ProjectSettings } from '../../api/types'

export interface EnvRow {
  /** stable v-for key */
  id: number
  key: string
  value: string
}

/** Numbers are kept as typed text so that "abc" or "80.5" can be reported. */
export interface ProjectForm {
  name: string
  port: string
  /** one argument per line */
  args: string
  env: EnvRow[]
  sandbox: string
  memory: string
  cpu: string
  allowJit: boolean
}

export interface ProjectFormErrors {
  name: string
  port: string
  sandbox: string
  memory: string
  cpu: string
  /** by EnvRow.id */
  env: Record<number, string>
}

export const SANDBOX_LEVELS: { value: string; label: string; hint: string }[] = [
  {
    value: 'strict',
    label: 'Nghiêm ngặt (khuyên dùng)',
    hint: 'Cô lập chặt nhất, phù hợp với hầu hết binary Go thuần.',
  },
  {
    value: 'standard',
    label: 'Chuẩn',
    hint: 'Nới bớt một số hạn chế; dùng khi ứng dụng không chạy được ở mức nghiêm ngặt.',
  },
  {
    value: 'compat',
    label: 'Tương thích – cho binary CGO/đặc biệt',
    hint: 'Ít hạn chế nhất; chỉ dùng cho binary CGO hoặc binary có yêu cầu đặc biệt.',
  },
]

/** Set by the panel for every project; declaring them is rejected. */
const RESERVED_ENV = new Set(['PORT', 'GOMEMLIMIT'])
const ENV_KEY = /^[A-Z_][A-Z0-9_]*$/
const UINT = /^\d{1,9}$/

let rowSeq = 0

export function newEnvRow(key = '', value = ''): EnvRow {
  return { id: ++rowSeq, key, value }
}

export function emptyErrors(): ProjectFormErrors {
  return { name: '', port: '', sandbox: '', memory: '', cpu: '', env: {} }
}

export function formForNew(defaults: ProjectDefaults): ProjectForm {
  return {
    name: '',
    port: defaults.next_port > 0 ? String(defaults.next_port) : '',
    args: '',
    env: [],
    sandbox: 'strict',
    memory: String(Math.max(0, defaults.memory_max_mb)),
    cpu: '0',
    allowJit: false,
  }
}

export function formFromProject(p: Project): ProjectForm {
  return {
    name: p.name,
    port: String(p.port),
    args: p.args.join('\n'),
    env: p.env.map((e) => newEnvRow(e.key, e.value)),
    sandbox: p.sandbox || 'strict',
    memory: String(p.memory_max_mb),
    cpu: String(p.cpu_quota_pct),
    allowJit: p.allow_jit,
  }
}

/** Everything the server stores for a project, as one comparable string. */
export function settingsKey(s: ProjectSettings): string {
  return JSON.stringify([s.port, s.args, s.env.map((e) => [e.key, e.value]), s.sandbox, s.memory_max_mb, s.cpu_quota_pct, s.allow_jit])
}

/** The form as typed, as one comparable string (to tell whether it was edited). */
export function formKey(f: ProjectForm): string {
  return JSON.stringify([f.port, f.args, f.env.map((r) => [r.key, r.value]), f.sandbox, f.memory, f.cpu, f.allowJit])
}

function nameError(name: string): string {
  if (!name) return 'Nhập tên project.'
  if (name.length < 3 || name.length > 28) return 'Tên phải dài từ 3 đến 28 ký tự.'
  if (!/^[a-z]/.test(name)) return 'Tên phải bắt đầu bằng một chữ cái thường (a–z).'
  if (/[^a-z0-9-]/.test(name)) return 'Tên chỉ gồm chữ thường (a–z), chữ số và dấu gạch ngang.'
  if (name.endsWith('-')) return 'Tên không được kết thúc bằng dấu gạch ngang.'
  if (name.includes('--')) return 'Không dùng hai dấu gạch ngang liền nhau.'
  return ''
}

function uint(text: string): number | null {
  const t = text.trim()
  return UINT.test(t) ? Number(t) : null
}

function envError(key: string, seen: Set<string>): string {
  if (!key) return 'Thiếu tên biến.'
  if (!ENV_KEY.test(key)) return 'Tên biến chỉ gồm chữ in hoa (A–Z), chữ số và dấu gạch dưới, không bắt đầu bằng số.'
  if (RESERVED_ENV.has(key)) return `${key} do panel tự đặt, không khai báo ở đây.`
  if (seen.has(key)) return `Biến ${key} bị khai báo hai lần.`
  return ''
}

/**
 * Checks the form. Returns the settings to send, or null with `errors` filled.
 * Blank lines in the arguments and env rows left completely empty are dropped.
 */
export function validateForm(f: ProjectForm, errors: ProjectFormErrors): ProjectSettings | null {
  Object.assign(errors, emptyErrors())

  const name = f.name.trim()
  errors.name = nameError(name)

  const port = uint(f.port)
  if (port === null || port < 1024 || port > 65535) errors.port = 'Port là số nguyên từ 1024 đến 65535.'

  const memory = uint(f.memory)
  if (memory === null) errors.memory = 'Nhập số MB nguyên, không âm (0 = không giới hạn).'

  const cpu = uint(f.cpu)
  if (cpu === null) errors.cpu = 'Nhập số phần trăm nguyên, không âm (0 = không giới hạn).'

  if (!SANDBOX_LEVELS.some((l) => l.value === f.sandbox)) errors.sandbox = 'Chọn một mức sandbox.'

  const env: ProjectSettings['env'] = []
  const seen = new Set<string>()
  for (const row of f.env) {
    const key = row.key.trim()
    if (!key && !row.value) continue
    const err = envError(key, seen)
    if (err) errors.env[row.id] = err
    seen.add(key)
    env.push({ key, value: row.value })
  }

  const invalid =
    errors.name || errors.port || errors.memory || errors.cpu || errors.sandbox || Object.keys(errors.env).length > 0
  if (invalid || port === null || memory === null || cpu === null) return null

  return {
    name,
    port,
    args: f.args
      .split('\n')
      .map((line) => line.trim())
      .filter(Boolean),
    env,
    sandbox: f.sandbox,
    memory_max_mb: memory,
    cpu_quota_pct: cpu,
    allow_jit: f.allowJit,
  }
}
