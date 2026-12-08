// Helpers of the "Hệ thống" page (operating system updates and reboot).

import type { SystemUpdates } from '../../api/types'

/**
 * The archive a version comes from, short: "Ubuntu:24.04/noble-security,
 * Ubuntu:24.04/noble-updates [amd64]" -> "noble-security, noble-updates".
 */
export function originShort(origin: string): string {
  const parts = origin
    .replace(/\[[^\]]*\]/g, '')
    .split(',')
    .map((p) => p.trim().split('/').pop()?.trim() ?? '')
    .filter(Boolean)
  return [...new Set(parts)].join(', ') || origin.trim() || '–'
}

/** What an upgrade of that mode installs, for sentences ("Cài bản vá bảo mật"). */
export function modeLabel(mode: string): string {
  return mode === 'security' ? 'bản vá bảo mật' : mode === 'all' ? 'tất cả các gói' : 'các gói'
}

/** A newer kernel is installed than the one running (it is used from the next boot on). */
export const kernelPending = (s: SystemUpdates): boolean =>
  !!s.kernel_latest && !!s.kernel_running && s.kernel_latest !== s.kernel_running

/** The VPS should be restarted for installed updates to take effect. */
export const needsReboot = (s: SystemUpdates): boolean => s.reboot_required || kernelPending(s)

/** Why, in a few words: "để dùng kernel mới" / "để áp dụng bản cập nhật". */
export const rebootReason = (s: SystemUpdates): string =>
  kernelPending(s) ? 'để dùng kernel mới' : 'để áp dụng bản cập nhật'

/** The delays offered for a reboot, in seconds (0 = now; the server waits at least 5 s). */
export const REBOOT_DELAYS = [
  { sec: 0, label: 'Ngay' },
  { sec: 60, label: '1 phút' },
  { sec: 300, label: '5 phút' },
  { sec: 900, label: '15 phút' },
  { sec: 1800, label: '30 phút' },
  { sec: 3600, label: '60 phút' },
] as const

/** A countdown: 299 -> "04:59", 3600 -> "60:00". */
export function countdown(sec: number): string {
  const s = Math.max(0, Math.ceil(sec))
  return `${String(Math.floor(s / 60)).padStart(2, '0')}:${String(s % 60).padStart(2, '0')}`
}

/** At most `max` names, then "và N gói khác". */
export function nameList(names: string[], max = 6): string {
  if (names.length <= max) return names.join(', ')
  return `${names.slice(0, max).join(', ')} và ${names.length - max} gói khác`
}
