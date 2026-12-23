import { dateOnly, dateTime, timeAgo } from '../../utils/format'
import { FRESH_SEC } from './fresh'

/**
 * When an entry last changed: "5 phút trước" within the last hour (whoever
 * changed it), else the date. A server clock slightly ahead counts as now.
 */
export function shortTime(mtime: number, now: number, dayOnly = false): { text: string; recent: boolean } {
  const recent = mtime > 0 && mtime > now - FRESH_SEC && mtime < now + 300
  return { text: recent ? timeAgo(mtime, now) : dayOnly ? dateOnly(mtime) : dateTime(mtime), recent }
}
