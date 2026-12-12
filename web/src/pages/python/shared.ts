// What the "Python Project" pages have in common.

import type { Project, ProjectSettings, PythonStart } from '../../api/types'
import { stateInfo as goStateInfo, type BadgeTone } from '../projects/shared'

export const START_OPTIONS: { value: PythonStart; label: string; hint: string }[] = [
  { value: 'gunicorn', label: 'Gunicorn (WSGI)', hint: 'Flask, Django, Bottle… Ứng dụng dạng app:app hoặc mysite.wsgi:application.' },
  { value: 'uvicorn', label: 'Uvicorn (ASGI)', hint: 'FastAPI, Starlette, Django ASGI… Ứng dụng dạng main:app.' },
  { value: 'command', label: 'Lệnh tự viết', hint: 'Python của project chạy lệnh bạn nhập, ví dụ main.py (bot, worker, app tự mở port).' },
]

export function startLabel(s: string | undefined): string {
  return START_OPTIONS.find((o) => o.value === s)?.label ?? s ?? ''
}

/** What runs, in one line: "gunicorn app:app" or "python main.py". */
export function runLine(p: Pick<ProjectSettings, 'start' | 'app' | 'args'>): string {
  if (p.start === 'command') return `python ${p.args.join(' ')}`.trim()
  return `${p.start} ${p.app ?? ''}${p.args.length ? ' ' + p.args.join(' ') : ''}`.trim()
}

/** A Python project without its environment is waiting for its packages, not for a binary. */
export function stateInfo(state: string): { label: string; tone: BadgeTone } {
  if (state === 'no_binary') return { label: 'Chưa cài thư viện', tone: 'warn' }
  return goStateInfo(state)
}

/** The badge of a project: an empty folder waits for code before anything else. */
export function projectBadge(p: Project): { label: string; tone: BadgeTone } {
  if (installRunning(p)) return { label: 'Đang cài thư viện', tone: 'accent' }
  if (p.status.state === 'no_binary' && p.code && p.code.files === 0) return { label: 'Chưa có code', tone: 'warn' }
  return stateInfo(p.status.state)
}

export type StepState = 'done' | 'current' | 'todo' | 'running' | 'failed'

/**
 * Where a project is on its way to running: 1 folder (always made with the
 * project), 2 code uploaded, 3 .venv made and packages installed, 4 started.
 */
export function setupSteps(p: Project): { code: StepState; venv: StepState; start: StepState; complete: boolean } {
  const hasCode = (p.code?.files ?? 1) > 0
  const envReady = !!p.venv_python && p.status.state !== 'no_binary'
  const up = ['running', 'starting'].includes(p.status.state)
  const code: StepState = hasCode ? 'done' : 'current'
  let venv: StepState = !hasCode ? 'todo' : envReady ? 'done' : 'current'
  if (installRunning(p)) venv = 'running'
  else if (venv === 'current' && p.job?.state === 'failed') venv = 'failed'
  const start: StepState = up ? 'done' : venv === 'done' ? 'current' : 'todo'
  // A project that ran and then failed is past setting up: its page shows the failure instead.
  return { code, venv, start, complete: hasCode && envReady && (up || p.status.state !== 'stopped') }
}

export function installRunning(p: Project | null): boolean {
  return p?.job?.state === 'running'
}

/** Common folders an app writes to, offered as one click each. */
export const WRITABLE_SUGGESTIONS = ['data', 'uploads', 'media', 'instance', 'logs', 'static']
