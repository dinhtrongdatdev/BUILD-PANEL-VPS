// How the "Giám sát" page shows a level or a group. Every level has its own
// icon and word, so none of them is told apart by colour alone.

import type { HealthGroup, HealthLevel } from '../../api/types'
import type { IconName } from '../../components/ui/icons'
import { duration, timeAgo } from '../../utils/format'

export type LevelTone = 'ok' | 'neutral' | 'warn' | 'danger'

export interface LevelMeta {
  label: string
  tone: LevelTone
  icon: IconName
}

const LEVELS: Record<HealthLevel, LevelMeta> = {
  ok: { label: 'Bình thường', tone: 'ok', icon: 'check-circle' },
  info: { label: 'Thông tin', tone: 'neutral', icon: 'info' },
  warn: { label: 'Cảnh báo', tone: 'warn', icon: 'alert' },
  crit: { label: 'Nghiêm trọng', tone: 'danger', icon: 'x-circle' },
}

export function levelMeta(level: string): LevelMeta {
  return LEVELS[level as HealthLevel] ?? LEVELS.info
}

export const isProblem = (level: string): boolean => level === 'warn' || level === 'crit'

export interface GroupMeta {
  id: HealthGroup | (string & {})
  label: string
  icon: IconName
}

export const GROUPS: GroupMeta[] = [
  { id: 'system', label: 'Hệ thống', icon: 'server' },
  { id: 'services', label: 'Dịch vụ', icon: 'apps' },
  { id: 'mariadb', label: 'MariaDB', icon: 'database' },
  { id: 'redis', label: 'Redis', icon: 'memory' },
  { id: 'web', label: 'Website', icon: 'globe' },
  { id: 'tasks', label: 'Tác vụ định kỳ', icon: 'clock' },
  { id: 'security', label: 'Bảo mật', icon: 'shield' },
]

export function groupMeta(id: string): GroupMeta {
  return GROUPS.find((g) => g.id === id) ?? { id, label: id || 'Khác', icon: 'info' }
}

export interface Overall {
  title: string
  tone: 'ok' | 'warn' | 'danger'
  icon: IconName
}

/** The banner: the worst level decides; info counts as healthy. */
export function overall(crit: number, warn: number): Overall {
  if (crit) return { title: 'Có sự cố nghiêm trọng', tone: 'danger', icon: 'x-circle' }
  if (warn) return { title: 'Có cảnh báo', tone: 'warn', icon: 'alert' }
  return { title: 'Ổn định', tone: 'ok', icon: 'check-circle' }
}

/** "12 phút trước" for a start time; "–" when unknown. */
export const since = (ts: number, now: number): string => (ts > 0 ? timeAgo(Math.min(ts, now), now) : '–')

/** How long something lasted (or has lasted so far). */
export const lasted = (from: number, to: number): string => (to - from < 60 ? 'dưới 1 phút' : duration(to - from))

/** checks whose plain "/security" link is better served by one tab of that page */
const SECURITY_TAB: Record<string, string> = {
  'sec:panel': 'attacks',
  'sec:ssh': 'attacks',
  'sec:bans': 'bans',
}

/**
 * The panel route a check links to, if it is one: an in-app path
 * ("/apps/mariadb", "/security?x=1"), never another origin. Given the
 * check's key, a bare "/security" opens the tab that check is about.
 */
export function panelRoute(link: string, key = ''): string | null {
  if (!link.startsWith('/') || link.startsWith('//')) return null
  const tab = SECURITY_TAB[key]
  return link === '/security' && tab ? `/security?tab=${tab}` : link
}
