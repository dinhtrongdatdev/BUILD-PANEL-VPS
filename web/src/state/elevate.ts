// State behind the "re-enter your 2FA code" prompt. The API layer calls
// requestElevation() when a request comes back 403 elevation_required;
// components/ElevateDialog.vue renders the prompt and settles the promise.

import { reactive } from 'vue'

export const elevateState = reactive({ open: false })

let resolver: ((ok: boolean) => void) | null = null

export function requestElevation(): Promise<boolean> {
  resolver?.(false)
  elevateState.open = true
  return new Promise<boolean>((resolve) => {
    resolver = resolve
  })
}

export function settleElevation(ok: boolean): void {
  elevateState.open = false
  resolver?.(ok)
  resolver = null
}
