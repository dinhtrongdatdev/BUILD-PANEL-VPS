import { reactive } from 'vue'
import { errorMessage, isHandled } from '../api/http'

export type ToastKind = 'success' | 'error' | 'info'

export interface ToastItem {
  id: number
  kind: ToastKind
  message: string
}

const MAX_VISIBLE = 4
const DURATION: Record<ToastKind, number> = { success: 4000, info: 5000, error: 8000 }

export const toasts = reactive<ToastItem[]>([])

const timers = new Map<number, number>()
let seq = 0

function arm(id: number, kind: ToastKind): void {
  window.clearTimeout(timers.get(id))
  timers.set(
    id,
    window.setTimeout(() => dismissToast(id), DURATION[kind]),
  )
}

function push(kind: ToastKind, message: string): void {
  // The same message again (e.g. a retry that fails the same way) only
  // restarts the timer instead of stacking duplicates.
  const same = toasts.find((t) => t.kind === kind && t.message === message)
  if (same) {
    arm(same.id, kind)
    return
  }
  const id = ++seq
  toasts.push({ id, kind, message })
  arm(id, kind)
  while (toasts.length > MAX_VISIBLE) dismissToast(toasts[0].id)
}

export function dismissToast(id: number): void {
  window.clearTimeout(timers.get(id))
  timers.delete(id)
  const i = toasts.findIndex((t) => t.id === id)
  if (i >= 0) toasts.splice(i, 1)
}

export const toast = {
  success: (message: string) => push('success', message),
  info: (message: string) => push('info', message),
  error: (message: string) => push('error', message),
}

/** Shows a thrown value as an error toast, unless the API layer already handled it. */
export function toastError(e: unknown): void {
  if (isHandled(e)) return
  toast.error(errorMessage(e))
}
