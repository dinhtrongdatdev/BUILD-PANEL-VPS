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

export function installRunning(p: Project | null): boolean {
  return p?.job?.state === 'running'
}

/** Common folders an app writes to, offered as one click each. */
export const WRITABLE_SUGGESTIONS = ['data', 'uploads', 'media', 'instance', 'logs', 'static']
