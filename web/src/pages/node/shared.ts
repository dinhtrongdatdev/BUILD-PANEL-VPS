// What the Node.js project pages have in common.

import type { NodeStart, Project, ProjectSettings } from '../../api/types'
import { stateInfo as goStateInfo, type BadgeTone } from '../projects/shared'

export const START_OPTIONS: { value: NodeStart; label: string; hint: string }[] = [
  { value: 'script', label: 'Script trong package.json', hint: 'Như “npm start”: Next.js, NestJS, Nuxt… Script prestart/poststart không tự chạy.' },
  { value: 'command', label: 'File chạy', hint: 'Chạy thẳng một file bằng node, ví dụ server.js (Express, bot, bản standalone của Next.js).' },
]

export function startLabel(s: string | undefined): string {
  return START_OPTIONS.find((o) => o.value === s)?.label ?? s ?? ''
}

/** What runs, in one line: "npm run start" or "node server.js". */
export function runLine(p: Pick<ProjectSettings, 'start' | 'app' | 'args'>): string {
  if (p.start === 'command') return `node ${p.args.join(' ')}`.trim()
  return `npm run ${p.app ?? ''}${p.args.length ? ' -- ' + p.args.join(' ') : ''}`.trim()
}

export function installRunning(p: Project | null): boolean {
  return p?.job?.state === 'running'
}

/** The code has what the project starts from. */
export function codeReady(p: Project): boolean {
  const c = p.node_code
  if (!c || c.files === 0) return false
  if (p.start === 'command') return !c.entry || c.entry_found
  return c.manifest && c.scripts.includes(p.app ?? '')
}

/** package.json asks for packages and there is no node_modules (fine for a bundled app). */
export function needsInstall(p: Project): boolean {
  return !!p.node_code && p.node_code.deps > 0 && !p.node_code.modules
}

/** The badge of a project: what it waits for comes before "Đã dừng". */
export function projectBadge(p: Project): { label: string; tone: BadgeTone } {
  if (installRunning(p)) return { label: 'Đang cài thư viện', tone: 'accent' }
  const s = p.status.state
  if (s === 'no_binary') {
    if (p.node_code?.files === 0) return { label: 'Chưa có code', tone: 'warn' }
    if (codeReady(p) && !p.node_version) return { label: 'Chưa cài Node.js', tone: 'warn' }
    return { label: 'Chưa chạy được', tone: 'warn' }
  }
  if (s === 'stopped' && needsInstall(p)) return { label: 'Chưa cài thư viện', tone: 'warn' }
  return goStateInfo(s)
}

export type StepState = 'done' | 'current' | 'todo' | 'running' | 'failed'

/**
 * Where a project is on its way to running: 1 folder (always made with the
 * project), 2 code uploaded, 3 packages installed (when it needs any), 4 started.
 */
export function setupSteps(p: Project): { code: StepState; deps: StepState; start: StepState; complete: boolean } {
  const ready = codeReady(p)
  const up = ['running', 'starting'].includes(p.status.state)
  let deps: StepState = !ready ? 'todo' : needsInstall(p) ? 'current' : 'done'
  if (installRunning(p)) deps = 'running'
  else if (deps === 'current' && p.job?.state === 'failed') deps = 'failed'
  const start: StepState = up ? 'done' : deps === 'done' && p.node_version ? 'current' : 'todo'
  // A project that ran and then failed is past setting up: its page shows the failure instead.
  return { code: ready ? 'done' : 'current', deps, start, complete: ready && !!p.node_version && (up || p.status.state === 'failed') }
}

/** Common folders an app writes to, offered as one click each. */
export const WRITABLE_SUGGESTIONS = ['data', 'uploads', 'logs', 'storage', '.next/cache']

/** "24.24.0" (or "24") → "24". */
export function majorOf(v: string): string {
  return v.split('.')[0] ?? ''
}
