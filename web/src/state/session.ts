// Who is signed in. This is the only "store" in the app: a reactive object
// filled from GET /api/auth/me. The session cookie itself is HttpOnly and is
// never visible here; nothing from this module is persisted.

import { reactive } from 'vue'
import { api } from '../api'
import { ApiError } from '../api/http'
import type { MeResp, Stage } from '../api/types'
import { toastError } from './toast'

export type SessionStage = Stage | 'none'

export const session = reactive({
  user: null as MeResp | null,
  /** true once /api/auth/me has answered (200 or 401) */
  ready: false,
  /** in-app path to return to after signing in again */
  returnTo: '',
  /**
   * The server's entrance gate no longer lets this browser through (see
   * api/http.ts). While set, App.vue unmounts every page, which also stops
   * all polling.
   */
  gateClosed: false,
})

export function currentStage(): SessionStage {
  const s = session.user?.stage
  return s === 'totp' || s === 'enroll' || s === 'full' ? s : 'none'
}

export function stagePath(stage: SessionStage): string {
  switch (stage) {
    case 'full':
      return '/'
    case 'totp':
      return '/login/totp'
    case 'enroll':
      return '/login/enroll'
    default:
      return '/login'
  }
}

let booting: Promise<void> | null = null

/** Startup probe; resolves once we know whether a session exists. */
export function ensureSession(): Promise<void> {
  if (session.ready) return Promise.resolve()
  booting ??= (async () => {
    try {
      session.user = await api.me({ skipAuthRedirect: true })
      session.ready = true
    } catch (e) {
      session.user = null
      if (e instanceof ApiError && e.status === 401) {
        session.ready = true
      } else {
        // Panel unreachable: show the login screen and probe again on the
        // next navigation.
        toastError(e)
      }
    } finally {
      booting = null
    }
  })()
  return booting
}

export async function refreshSession(): Promise<void> {
  session.user = await api.me()
  session.ready = true
}

/** After POST /api/auth/login: remember the half-finished stage locally. */
export function beginSession(username: string, stage: Stage): void {
  session.user = {
    username,
    stage,
    elevated_until: 0,
    totp_enabled: stage !== 'enroll',
    recovery_left: 0,
    hostname: '',
    version: '',
    step_up: false,
  }
  session.ready = true
}

/** After the second factor succeeded: load the full profile. */
export async function completeSignIn(): Promise<void> {
  try {
    await refreshSession()
  } catch {
    if (session.user) session.user.stage = 'full'
  }
}

export function clearSession(): void {
  session.user = null
  session.ready = true
}

export async function signOut(): Promise<void> {
  try {
    await api.logout()
  } catch {
    // The local state is dropped regardless; the server session expires on its own.
  }
  session.returnTo = ''
  clearSession()
}

/** Path to open after sign-in (only ever an in-app path). */
export function takeReturnTo(): string {
  const p = session.returnTo
  session.returnTo = ''
  return p.startsWith('/') && !p.startsWith('//') && !p.startsWith('/login') ? p : '/'
}
