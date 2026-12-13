// Helpers shared by the MariaDB and Redis tabs of the "Cơ sở dữ liệu" page.

import type { Job } from '../../api/types'

export const MARIADB_HOST = '127.0.0.1'
export const MARIADB_PORT = 3306

/** Names the server accepts: letters, digits and _ (database up to 64, user up to 32). */
const NAME_RE = /^[A-Za-z0-9_]+$/
export const DB_NAME_MAX = 64
export const DB_USER_MAX = 32

export function nameError(value: string, what: 'database' | 'user'): string {
  const max = what === 'database' ? DB_NAME_MAX : DB_USER_MAX
  const label = what === 'database' ? 'Tên database' : 'Tên user'
  if (!value) return `Nhập ${label.toLowerCase()}.`
  if (!NAME_RE.test(value)) return `${label} chỉ gồm chữ cái không dấu, chữ số và dấu gạch dưới (_).`
  if (value.length > max) return `${label} dài tối đa ${max} ký tự.`
  return ''
}

const ALPHABET = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789'

/** A random password from letters and digits only, so it can go into a DSN or a .env file unquoted. */
export function generatePassword(length = 24): string {
  const out: string[] = []
  const buf = new Uint8Array(length * 2)
  while (out.length < length) {
    crypto.getRandomValues(buf)
    for (const b of buf) {
      // rejection sampling keeps every character equally likely
      if (b < 256 - (256 % ALPHABET.length) && out.length < length) out.push(ALPHABET[b % ALPHABET.length])
    }
  }
  return out.join('')
}

/** The DSN go-sql-driver/mysql expects. */
export function goDsn(user: string, password: string, database: string, port = MARIADB_PORT): string {
  return `${user}:${password}@tcp(${MARIADB_HOST}:${port})/${database}?parseTime=true&charset=utf8mb4`
}

/** What DbCredentialsDialog shows after a database is created or a password changed. */
export interface Credentials {
  title: string
  /** "" when no database goes with it (a user that has several, or none) */
  database: string
  /** "" when the database was created without a user */
  user: string
  password: string
  port: number
}

export type Tone = 'neutral' | 'accent' | 'ok' | 'warn' | 'danger'

export function jobInfo(job: Job): { label: string; tone: Tone } {
  switch (job.state) {
    case 'running':
      return { label: 'Đang chạy', tone: 'accent' }
    case 'done':
      return { label: 'Hoàn tất', tone: 'ok' }
    case 'failed':
      return { label: 'Thất bại', tone: 'danger' }
    default:
      return { label: job.state || 'Không rõ', tone: 'neutral' }
  }
}

/** Orders release series numerically: "10.11" < "11.4" < "11.8" < "12.3". */
export function compareSeries(a: string, b: string): number {
  const x = a.split('.').map(Number)
  const y = b.split('.').map(Number)
  for (let i = 0; i < Math.max(x.length, y.length); i++) {
    const d = (x[i] || 0) - (y[i] || 0)
    if (d) return d
  }
  return a.localeCompare(b)
}

export const isRunning = (job: Job | null | undefined): boolean => job?.state === 'running'

/** An uninstall or an upgrade is not an install, even on a service that is not installed (any more). */
export const isInstallJob = (job: Job | null | undefined): job is Job =>
  !!job && job.kind !== 'uninstall' && job.kind !== 'upgrade'

export interface PolicyInfo {
  value: string
  label: string
  hint: string
}

export const REDIS_POLICIES: PolicyInfo[] = [
  {
    value: 'noeviction',
    label: 'noeviction',
    hint: 'Không xoá khoá nào: khi đầy bộ nhớ, lệnh ghi mới bị từ chối. Hợp khi Redis giữ dữ liệu không được mất (hàng đợi, phiên).',
  },
  {
    value: 'allkeys-lru',
    label: 'allkeys-lru',
    hint: 'Xoá các khoá lâu nhất không được dùng, trong mọi khoá. Lựa chọn phổ biến khi Redis làm bộ nhớ đệm (cache).',
  },
  {
    value: 'volatile-lru',
    label: 'volatile-lru',
    hint: 'Như allkeys-lru nhưng chỉ xoá các khoá có thời hạn (TTL); khoá không có TTL được giữ lại.',
  },
  {
    value: 'allkeys-lfu',
    label: 'allkeys-lfu',
    hint: 'Xoá các khoá ít được dùng nhất, trong mọi khoá. Giữ lại tốt hơn những khoá được đọc thường xuyên.',
  },
  {
    value: 'volatile-lfu',
    label: 'volatile-lfu',
    hint: 'Như allkeys-lfu nhưng chỉ xoá các khoá có thời hạn (TTL).',
  },
  {
    value: 'volatile-ttl',
    label: 'volatile-ttl',
    hint: 'Xoá trước các khoá có thời hạn sắp hết nhất.',
  },
]
