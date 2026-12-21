// What the Node.js project pages have in common.

import type { Project, ProjectSettings } from '../../api/types'
import { stateInfo as goStateInfo, type BadgeTone } from '../projects/shared'

/** Starting points for the usual kinds of projects: they fill in the form, every field stays free to edit. */
export interface Preset {
  label: string
  command: string
  /** "" = the project's package manager, install and build */
  build: string
  writable?: string
  /** runs without Node.js */
  bare?: boolean
}
export const PRESETS: Preset[] = [
  { label: 'npm start', command: 'npm start', build: '' },
  { label: 'Next.js', command: 'npx next start -p $PORT', build: '', writable: 'data, .next/cache' },
  { label: 'NestJS', command: 'node dist/main.js', build: '' },
  { label: 'Nuxt', command: 'node .output/server/index.mjs', build: '' },
  { label: 'Express', command: 'node server.js', build: 'npm install' },
  { label: 'Rust', command: './target/release/TEN_APP', build: 'cargo build --release', bare: true },
]

/** What runs, in one line. Projects made by 0.26.0 have a script or a file instead of a command. */
export function runLine(p: Pick<ProjectSettings, 'start' | 'app' | 'args' | 'command'>): string {
  if (p.start === 'shell') return p.command ?? ''
  if (p.start === 'command') return `node ${p.args.join(' ')}`.trim()
  return `npm run ${p.app ?? ''}${p.args.length ? ' -- ' + p.args.join(' ') : ''}`.trim()
}

export function installRunning(p: Project | null): boolean {
  return p?.job?.state === 'running'
}

/** The project runs on Node.js and its version is not installed. */
export function nodeMissing(p: Project): boolean {
  return !!p.node && !p.node_version
}

/** package.json asks for packages and there is no node_modules (fine for a bundled app). */
export function needsInstall(p: Project): boolean {
  return !!p.node && !!p.node_code && p.node_code.deps > 0 && !p.node_code.modules
}

/** The badge of a project: what it waits for comes before "Đã dừng". */
export function projectBadge(p: Project): { label: string; tone: BadgeTone } {
  if (installRunning(p)) return { label: 'Đang cài thư viện', tone: 'accent' }
  const s = p.status.state
  if (s === 'no_binary') {
    if (p.node_code?.files === 0) return { label: 'Chưa có code', tone: 'warn' }
    if (nodeMissing(p)) return { label: 'Chưa cài Node.js', tone: 'warn' }
    return { label: 'Chưa chạy được', tone: 'warn' }
  }
  if (s === 'stopped' && needsInstall(p)) return { label: 'Chưa cài thư viện', tone: 'warn' }
  return goStateInfo(s)
}

export type StepState = 'done' | 'current' | 'todo' | 'running' | 'failed'

/**
 * Where a project is on its way to running: 1 folder (always made with the
 * project), 2 code uploaded, 3 packages installed and the app built (by the
 * administrator: the panel does not tell whether code is built), 4 started.
 */
export function setupSteps(p: Project): { code: StepState; deps: StepState; start: StepState; complete: boolean } {
  const ready = (p.node_code?.files ?? 0) > 0
  const up = ['running', 'starting'].includes(p.status.state)
  let deps: StepState = !ready ? 'todo' : needsInstall(p) ? 'current' : 'done'
  if (installRunning(p)) deps = 'running'
  else if (deps === 'current' && p.job?.state === 'failed') deps = 'failed'
  const start: StepState = up ? 'done' : deps === 'done' && !nodeMissing(p) ? 'current' : 'todo'
  // A project that ran and then failed is past setting up: its page shows the failure instead.
  return { code: ready ? 'done' : 'current', deps, start, complete: ready && !nodeMissing(p) && (up || p.status.state === 'failed') }
}

/**
 * Builds the project (what the administrator chose, else its package
 * manager's install, devDependencies too, and build) as its own user and with
 * its Node.js: one line for the root shell of the Terminal.
 */
export function buildCommand(p: Project): string {
  const lock = p.node_code?.lock
  const run =
    p.build_cmd ||
    (lock === 'pnpm-lock.yaml'
      ? 'npx --yes pnpm install && npx --yes pnpm run build'
      : lock === 'yarn.lock'
        ? 'npx --yes yarn install && npx --yes yarn run build'
        : 'npm install && npm run build')
  const path = `${p.node ? `/opt/vpanel/node/${p.node}/bin:` : ''}/usr/local/bin:/usr/bin:/bin`
  return (
    `chown -R ${p.user}:${p.user} ${p.dir} && cd ${p.dir} && ` +
    `runuser -u ${p.user} -- env HOME=${p.dir}/.cache PATH=${path} bash -c '${run.replaceAll("'", "'\\''")}'`
  )
}

/** Common folders an app writes to, offered as one click each. */
export const WRITABLE_SUGGESTIONS = ['data', 'uploads', 'logs', 'storage', '.next/cache']

/** "24.24.0" (or "24") → "24". */
export function majorOf(v: string): string {
  return v.split('.')[0] ?? ''
}
