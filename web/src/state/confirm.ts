import { reactive } from 'vue'

export interface ConfirmOptions {
  title: string
  message: string
  confirmText?: string
  cancelText?: string
  danger?: boolean
}

export const confirmState = reactive({
  open: false,
  options: { title: '', message: '' } as ConfirmOptions,
})

let resolver: ((ok: boolean) => void) | null = null

/** Opens the shared confirm dialog; resolves true when the user confirms. */
export function confirmDialog(options: ConfirmOptions): Promise<boolean> {
  resolver?.(false)
  confirmState.options = options
  confirmState.open = true
  return new Promise<boolean>((resolve) => {
    resolver = resolve
  })
}

export function settleConfirm(ok: boolean): void {
  confirmState.open = false
  resolver?.(ok)
  resolver = null
}
