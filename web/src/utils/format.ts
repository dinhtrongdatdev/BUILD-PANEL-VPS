// Vietnamese-friendly formatting. Decimal comma, binary units (1 KB = 1024 B),
// durations spelled out ("3 ngày 4 giờ"), dates as dd/mm/yyyy hh:mm:ss.

const LOCALE = 'vi-VN'
const DASH = '–'

const loose = [0, 1, 2].map((d) => new Intl.NumberFormat(LOCALE, { maximumFractionDigits: d }))
const fixed = [0, 1, 2].map(
  (d) => new Intl.NumberFormat(LOCALE, { minimumFractionDigits: d, maximumFractionDigits: d }),
)

/** `fix` keeps trailing zeros so live values do not change width between samples. */
export function num(v: number, digits: 0 | 1 | 2 = 0, fix = false): string {
  if (!Number.isFinite(v)) return DASH
  return (fix ? fixed : loose)[digits].format(v)
}

export function pct(v: number, digits: 0 | 1 = 0): string {
  return Number.isFinite(v) ? `${num(v, digits, digits > 0)}%` : DASH
}

const UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']

export function bytes(n: number): string {
  if (!Number.isFinite(n) || n < 0) return DASH
  let v = n
  let i = 0
  while (v >= 1024 && i < UNITS.length - 1) {
    v /= 1024
    i++
  }
  // Whole numbers for bytes and for 3-digit values, one fixed decimal below
  // that: "512 MB", "24,8 MB", "2,0 GB".
  return `${num(v, i === 0 || v >= 100 ? 0 : 1, true)} ${UNITS[i]}`
}

/** The unit a whole axis should be labelled in, given its largest value. */
export function byteScale(max: number): { div: number; unit: string } {
  let div = 1
  let i = 0
  while (max / div >= 1024 && i < UNITS.length - 1) {
    div *= 1024
    i++
  }
  return { div, unit: UNITS[i] }
}

export const rate = (bytesPerSec: number): string => `${bytes(bytesPerSec)}/s`
export const fromMB = (mb: number): string => bytes(mb * 1024 * 1024)
export const fromGB = (gb: number): string => bytes(gb * 1024 * 1024 * 1024)

export function duration(totalSec: number): string {
  if (!Number.isFinite(totalSec)) return DASH
  let s = Math.max(0, Math.floor(totalSec))
  const d = Math.floor(s / 86400)
  s -= d * 86400
  const h = Math.floor(s / 3600)
  s -= h * 3600
  const m = Math.floor(s / 60)
  s -= m * 60
  if (d > 0) return h > 0 ? `${d} ngày ${h} giờ` : `${d} ngày`
  if (h > 0) return m > 0 ? `${h} giờ ${m} phút` : `${h} giờ`
  if (m > 0) return `${m} phút`
  return `${s} giây`
}

const p2 = (n: number): string => String(n).padStart(2, '0')

export function shortDate(ts: number): string {
  const d = new Date(ts * 1000)
  return `${p2(d.getDate())}/${p2(d.getMonth() + 1)}`
}

export function clock(ts: number, seconds = false): string {
  const d = new Date(ts * 1000)
  const hm = `${p2(d.getHours())}:${p2(d.getMinutes())}`
  return seconds ? `${hm}:${p2(d.getSeconds())}` : hm
}

/** Log timestamps: "14:03:07.042" from unix milliseconds. */
export function clockMs(ms: number): string {
  const d = new Date(ms)
  return `${p2(d.getHours())}:${p2(d.getMinutes())}:${p2(d.getSeconds())}.${String(d.getMilliseconds()).padStart(3, '0')}`
}

/** "05/03/2027" */
export function dateOnly(ts: number): string {
  if (!ts) return DASH
  return `${shortDate(ts)}/${new Date(ts * 1000).getFullYear()}`
}

export function dateTime(ts: number): string {
  if (!ts) return DASH
  return `${shortDate(ts)}/${new Date(ts * 1000).getFullYear()} ${clock(ts, true)}`
}

export function timeAgo(ts: number, nowSec: number): string {
  if (!ts) return DASH
  const diff = nowSec - ts
  return diff < 60 ? 'vừa xong' : `${duration(diff)} trước`
}

export function timeLeft(ts: number, nowSec: number): string {
  const diff = ts - nowSec
  return diff <= 0 ? 'đã hết hạn' : `còn ${duration(diff)}`
}

export function nowSec(): number {
  return Math.floor(Date.now() / 1000)
}

export type Level = 'ok' | 'warn' | 'danger'

/** Meter colour thresholds: >= 75 % warning, >= 90 % danger. */
export function level(percent: number): Level {
  return percent >= 90 ? 'danger' : percent >= 75 ? 'warn' : 'ok'
}

/** "JBSWY3DPEHPK3PXP" -> "JBSW Y3DP EHPK 3PXP" */
export function groupBy4(s: string): string {
  return s.replace(/\s+/g, '').replace(/(.{4})(?=.)/g, '$1 ')
}

/** Short "Chrome 131 · Windows" label; the full string stays available as a tooltip. */
export function userAgentShort(ua: string): string {
  if (!ua) return 'Không rõ'
  let browser = ''
  let m: RegExpExecArray | null
  if ((m = /Edg(?:e|A|iOS)?\/(\d+)/.exec(ua))) browser = `Edge ${m[1]}`
  else if ((m = /OPR\/(\d+)/.exec(ua))) browser = `Opera ${m[1]}`
  else if ((m = /Firefox\/(\d+)/.exec(ua))) browser = `Firefox ${m[1]}`
  else if ((m = /(?:Chrome|CriOS)\/(\d+)/.exec(ua))) browser = `Chrome ${m[1]}`
  else if ((m = /Version\/(\d+)[\d.]* .*Safari\//.exec(ua))) browser = `Safari ${m[1]}`
  else if ((m = /^(curl|Wget|Go-http-client|python-requests)\/([\d.]+)/i.exec(ua))) browser = `${m[1]} ${m[2]}`

  let os = ''
  if (/Windows NT/.test(ua)) os = 'Windows'
  else if (/Android/.test(ua)) os = 'Android'
  else if (/iPhone|iPad|iPod/.test(ua)) os = 'iOS'
  else if (/Mac OS X|Macintosh/.test(ua)) os = 'macOS'
  else if (/CrOS/.test(ua)) os = 'ChromeOS'
  else if (/Linux/.test(ua)) os = 'Linux'

  if (!browser && !os) return ua.length > 48 ? `${ua.slice(0, 48)}…` : ua
  return [browser, os].filter(Boolean).join(' · ')
}
