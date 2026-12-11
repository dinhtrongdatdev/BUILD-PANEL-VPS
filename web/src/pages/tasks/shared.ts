import type { IconName } from '../../components/ui/icons'
import type { ScheduleSpec, Task, TaskAction, TaskKind, TaskRunState, TaskSettings } from '../../api/types'

export const KINDS: { value: TaskKind; label: string; desc: string; icon: IconName }[] = [
  { value: 'shell', label: 'Lệnh shell', desc: 'Chạy lệnh hoặc script bash', icon: 'terminal' },
  { value: 'url', label: 'Gọi URL', desc: 'Gửi GET/POST tới một địa chỉ, như cron của web app', icon: 'link' },
  { value: 'builtin', label: 'Tác vụ có sẵn', desc: 'Khởi động lại project, dịch vụ; dọn file cũ', icon: 'box' },
]

export const ACTIONS: { value: TaskAction; label: string }[] = [
  { value: 'project_restart', label: 'Khởi động lại một project' },
  { value: 'service_restart', label: 'Khởi động lại một dịch vụ' },
  { value: 'clean_files', label: 'Xóa file cũ trong một thư mục' },
]

export const SERVICES = [
  { value: 'nginx', label: 'Nginx' },
  { value: 'mariadb', label: 'MariaDB' },
  { value: 'redis', label: 'Redis' },
]

export const MINUTE_STEPS = [1, 2, 3, 4, 5, 6, 10, 12, 15, 20, 30]
export const HOUR_STEPS = [1, 2, 3, 4, 6, 8, 12]
/** Monday first, the way the week reads in Vietnamese */
export const WEEKDAYS = [
  { value: 1, label: 'T2' },
  { value: 2, label: 'T3' },
  { value: 3, label: 'T4' },
  { value: 4, label: 'T5' },
  { value: 5, label: 'T6' },
  { value: 6, label: 'T7' },
  { value: 0, label: 'CN' },
]

export const SHELL_TIMEOUT_DEFAULT = 3600
export const URL_TIMEOUT_DEFAULT = 60

export function emptySchedule(): ScheduleSpec {
  return { type: 'daily', every: 5, minute: 0, hour: 3, weekdays: [1], day: 1, expr: '0 3 * * *' }
}

export function emptyTask(): TaskSettings {
  return {
    id: 0,
    name: '',
    kind: 'shell',
    schedule: emptySchedule(),
    enabled: true,
    command: '',
    run_as: '',
    url: '',
    method: 'GET',
    action: 'project_restart',
    target: '',
    days: 7,
    pattern: '*.log',
    sources: [],
    exclude: [],
    databases: [],
    keep: 7,
    targets: [],
    keep_local: true,
    timeout_sec: 0,
  }
}

/** A new backup task: every night at 02:00, seven kept. */
export function emptyBackupTask(kind: 'backup_files' | 'backup_mariadb'): TaskSettings {
  return {
    ...emptyTask(),
    kind,
    schedule: { ...emptySchedule(), hour: 2 },
    exclude: kind === 'backup_files' ? [...DEFAULT_EXCLUDE] : [],
  }
}

export const DEFAULT_EXCLUDE = ['node_modules', '.git', '*.log', 'cache']

export function isBackup(k: TaskKind | string): k is 'backup_files' | 'backup_mariadb' {
  return k === 'backup_files' || k === 'backup_mariadb'
}

export function kindLabel(k: TaskKind | string): string {
  if (k === 'backup_files') return 'Sao lưu thư mục'
  if (k === 'backup_mariadb') return 'Sao lưu MariaDB'
  return KINDS.find((x) => x.value === k)?.label ?? k
}

/** One line on what the task does, for the list. */
export function taskWhat(t: TaskSettings): string {
  switch (t.kind) {
    case 'shell':
      return `bằng ${t.run_as || 'root'}: ` + t.command.split('\n')[0] + (t.command.includes('\n') ? ' …' : '')
    case 'url':
      return `${t.method} ${t.url}`
    case 'builtin':
      if (t.action === 'project_restart') return `Khởi động lại project ${t.target}`
      if (t.action === 'service_restart') return `Khởi động lại ${SERVICES.find((s) => s.value === t.target)?.label ?? t.target}`
      if (t.action === 'clean_files')
        return `Xóa file${t.pattern ? ` ${t.pattern}` : ''} cũ hơn ${t.days} ngày trong ${t.target}`
      break
    case 'backup_files':
      return t.sources.join(', ')
    case 'backup_mariadb':
      return t.databases.length ? t.databases.join(', ') : 'Mọi database'
  }
  return ''
}

export interface StateInfo {
  label: string
  tone: 'neutral' | 'accent' | 'ok' | 'warn' | 'danger'
}

export function runState(s: TaskRunState | '' | string): StateInfo {
  switch (s) {
    case 'running':
      return { label: 'Đang chạy', tone: 'accent' }
    case 'ok':
      return { label: 'Thành công', tone: 'ok' }
    case 'failed':
      return { label: 'Thất bại', tone: 'danger' }
    case 'skipped':
      return { label: 'Bỏ qua', tone: 'warn' }
  }
  return { label: 'Chưa chạy', tone: 'neutral' }
}

export function triggerLabel(t: string): string {
  if (t === 'manual') return 'Chạy tay'
  if (t === 'catchup') return 'Chạy bù'
  return 'Theo lịch'
}

/** The task as last known, with a run that just started. */
export function withRunning(t: Task): Task {
  return { ...t, running: true, last_state: 'running', last_error: '' }
}
