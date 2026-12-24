import type { RouteLocationRaw } from 'vue-router'
import type { BoardEvent } from '../../api/types'
import type { ChartMark } from '../../components/charts/types'
import type { IconName } from '../../components/ui/icons'
import { actionLabel } from '../../utils/actions'

export interface EventView {
  id: string
  t: number
  icon: IconName
  tone: 'ok' | 'warn' | 'danger' | 'neutral'
  title: string
  target: string
  /** who did it, or what exactly */
  sub: string
  to: RouteLocationRaw
}

const ICONS: Record<string, IconName> = {
  restart: 'restart',
  start: 'play',
  stop: 'stop',
  pause: 'pause',
  resume: 'play',
  delete: 'trash',
  create: 'plus',
  install: 'download',
  upgrade: 'download',
  backup: 'archive',
  reboot: 'restart',
}

function link(e: BoardEvent): RouteLocationRaw {
  if (e.kind !== 'audit') return e.id ? { name: 'incident', params: { id: e.id } } : { name: 'health-incidents' }
  if (!/\.delete$/.test(e.action)) {
    if (e.action.startsWith('site.')) return { name: 'website-detail', params: { name: e.target } }
    if (e.action.startsWith('project.')) return { name: 'project-detail', params: { name: e.target } }
  }
  return { name: 'logs' }
}

export function eventView(e: BoardEvent, i: number): EventView {
  const id = `${e.t}-${i}`
  if (e.kind === 'audit') {
    const verb = e.action.split('.')[1] ?? ''
    return {
      id,
      t: e.t,
      icon: ICONS[verb] ?? (e.action.startsWith('firewall.') ? 'shield' : 'edit'),
      tone: 'neutral',
      title: actionLabel(e.action),
      target: e.target,
      sub: e.actor,
      to: link(e),
    }
  }
  const crit = e.level === 'crit'
  return {
    id,
    t: e.t,
    icon: e.kind === 'solved' ? 'check-circle' : crit ? 'x-circle' : 'alert',
    tone: e.kind === 'solved' ? 'ok' : crit ? 'danger' : 'warn',
    title: e.kind === 'solved' ? `Đã hết: ${e.detail}` : e.detail,
    target: e.target,
    sub: '',
    to: link(e),
  }
}

const COLORS = { ok: '--ok-solid', warn: '--meter-warn', danger: '--danger-solid', neutral: '--text-3' }

export const eventMark = (e: EventView): ChartMark => ({ t: e.t, color: COLORS[e.tone], label: `${e.title}${e.target ? ` · ${e.target}` : ''}` })
