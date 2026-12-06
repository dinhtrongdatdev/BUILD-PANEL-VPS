// What the list page and the detail page of "Go Project" have in common.

import { shallowRef } from 'vue'
import { api } from '../../api'
import type { ProjectDefaults, ProjectStatus } from '../../api/types'
import { duration, num } from '../../utils/format'

export type BadgeTone = 'neutral' | 'accent' | 'ok' | 'warn' | 'danger'

const STATES: Record<string, { label: string; tone: BadgeTone }> = {
  running: { label: 'Đang chạy', tone: 'ok' },
  starting: { label: 'Đang khởi động', tone: 'accent' },
  stopped: { label: 'Đã dừng', tone: 'neutral' },
  failed: { label: 'Lỗi', tone: 'danger' },
  no_binary: { label: 'Chưa có binary', tone: 'warn' },
}

export function stateInfo(state: string): { label: string; tone: BadgeTone } {
  return STATES[state] ?? { label: state || 'Không rõ', tone: 'neutral' }
}

export function isUp(state: string): boolean {
  return state === 'running' || state === 'starting'
}

/** "3 giờ 4 phút" while the service is up, "–" otherwise (`since` is when the current state began). */
export function uptime(status: ProjectStatus, now: number): string {
  return isUp(status.state) && status.since > 0 ? duration(now - status.since) : '–'
}

/** CPU time consumed: "0,4 giây" for short runs, then the usual duration wording. */
export function cpuTime(sec: number): string {
  return sec < 60 ? `${num(sec, 1)} giây` : duration(sec)
}

/** First 12 hex digits, enough to tell releases apart at a glance. */
export function shortSha(sha256: string): string {
  return sha256.slice(0, 12)
}

/** Upload limit enforced by the server (binary or archive). */
export const MAX_UPLOAD_BYTES = 300 * 1024 * 1024

// The values suggested for a new project (and the core count shown next to
// the CPU quota) only come with the project list. The list page stores them
// here on every poll; the detail page asks once when it was opened directly.
export const projectDefaults = shallowRef<ProjectDefaults | null>(null)

export async function ensureProjectDefaults(): Promise<void> {
  if (projectDefaults.value) return
  try {
    projectDefaults.value = (await api.projects()).defaults
  } catch {
    // only a hint in the form depends on it
  }
}
