// What "Sao chép" / "Cắt" picked up, waiting for "Dán". Kept outside the page
// component so it survives moving between folders (and pages of the panel).

import { reactive } from 'vue'

export const clipboard = reactive({
  mode: '' as '' | 'copy' | 'cut',
  paths: [] as string[],
})

export function setClipboard(mode: 'copy' | 'cut', paths: string[]): void {
  clipboard.mode = mode
  clipboard.paths = paths
}

export function clearClipboard(): void {
  clipboard.mode = ''
  clipboard.paths = []
}
