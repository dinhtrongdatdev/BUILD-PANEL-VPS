import type { GuardRule, GuardSettings } from '../../api/types'

// Automatic bans: the kinds of attack, their limits (the same as the
// server's) and how a rule is put into words.

export type GuardKind = keyof GuardSettings

export interface GuardKindInfo {
  key: GuardKind
  title: string
  /** what one failure is, after the number: "10 kết nối SSH thất bại" */
  unit: string
  /** what a ban of this kind blocks */
  scope: string
  minFails: number
  maxFails: number
}

export const GUARD_KINDS: GuardKindInfo[] = [
  {
    key: 'ssh',
    title: 'Dò mật khẩu SSH',
    unit: 'kết nối SSH thất bại',
    scope: 'Chặn mọi cổng của máy chủ (SSH, website, panel).',
    minFails: 3,
    maxFails: 1000,
  },
  {
    key: 'panel',
    title: 'Đăng nhập panel sai',
    unit: 'lần đăng nhập sai',
    scope: 'Chỉ chặn cổng panel.',
    minFails: 3,
    maxFails: 1000,
  },
  {
    key: 'probe',
    title: 'Dò đường dẫn panel',
    unit: 'yêu cầu sai đường dẫn',
    scope: 'Chỉ chặn cổng panel.',
    minFails: 5,
    maxFails: 10000,
  },
]

export const MAX_RULES = 3
/** 7 days: the longest window a rule may count over */
export const MAX_WINDOW = 7 * 1440
/** 30 days: the longest ban, repeat offences included */
export const MAX_BAN = 30 * 1440
/** how much longer the 2nd, 3rd and later bans last than the first */
export const BAN_MULTIPLIERS = [1, 4, 24, 96]

export type TimeUnit = 1 | 60 | 1440

export const TIME_UNITS: { value: TimeUnit; label: string }[] = [
  { value: 1, label: 'phút' },
  { value: 60, label: 'giờ' },
  { value: 1440, label: 'ngày' },
]

/** minutes as a number of the largest unit that divides them */
export function splitMinutes(m: number): { n: number; unit: TimeUnit } {
  if (m > 0 && m % 1440 === 0) return { n: m / 1440, unit: 1440 }
  if (m > 0 && m % 60 === 0) return { n: m / 60, unit: 60 }
  return { n: m, unit: 1 }
}

/** "10 phút", "1 giờ 30 phút", "1 ngày 2 giờ" */
export function minutesText(m: number): string {
  const d = Math.floor(m / 1440)
  const h = Math.floor((m % 1440) / 60)
  const min = m % 60
  const parts: string[] = []
  if (d) parts.push(`${d} ngày`)
  if (h) parts.push(`${h} giờ`)
  if (min && !d) parts.push(`${min} phút`)
  return parts.join(' ') || '0 phút'
}

/** the ban of the count-th offence (from 1) under a rule whose first ban is `ban` minutes */
export function banFor(ban: number, count: number): number {
  const k = BAN_MULTIPLIERS[Math.min(Math.max(count, 1), BAN_MULTIPLIERS.length) - 1]
  return Math.min(ban * k, MAX_BAN)
}

/** "lần 2: 1 giờ · lần 3: 6 giờ · từ lần 4: 1 ngày" */
export function repeatText(ban: number): string {
  return BAN_MULTIPLIERS.slice(1)
    .map((_, i) => {
      const n = i + 2
      const label = n === BAN_MULTIPLIERS.length ? `từ lần ${n}` : `lần ${n}`
      return `${label}: ${minutesText(banFor(ban, n))}`
    })
    .join(' · ')
}

/** what is wrong with one rule among its list, or '' */
export function ruleError(kind: GuardKindInfo, rules: GuardRule[], i: number): string {
  const r = rules[i]
  if (!Number.isInteger(r.fails) || r.fails < kind.minFails || r.fails > kind.maxFails) {
    return `Số lần từ ${kind.minFails} đến ${kind.maxFails}.`
  }
  if (!Number.isInteger(r.window) || r.window < 1 || r.window > MAX_WINDOW) {
    return 'Khoảng thời gian từ 1 phút đến 7 ngày.'
  }
  if (!Number.isInteger(r.ban) || r.ban < 1 || r.ban > MAX_BAN) {
    return 'Thời gian chặn từ 1 phút đến 30 ngày.'
  }
  const j = rules.findIndex((o, k) => k < i && o.fails === r.fails && o.window === r.window)
  if (j >= 0) return `Trùng với quy tắc ${j + 1}.`
  return ''
}
