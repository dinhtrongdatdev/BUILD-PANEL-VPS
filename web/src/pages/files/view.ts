// How the file manager shows a folder: as a table, a grid of large icons or
// boxes; and how many entries a page has. The choice stays in the browser.

import { ref, watch } from 'vue'
import type { IconName } from '../../components/ui/icons'

export type FileView = 'list' | 'grid' | 'tiles'

export const VIEWS: { id: FileView; label: string; icon: IconName }[] = [
  { id: 'list', label: 'Danh sách', icon: 'list' },
  { id: 'grid', label: 'Lưới', icon: 'grid' },
  { id: 'tiles', label: 'Hộp', icon: 'tiles' },
]
export const PAGE_SIZES = [50, 100, 200, 500]

function stored(key: string): string {
  try {
    return localStorage.getItem(key) ?? ''
  } catch {
    return ''
  }
}

function store(key: string, value: string): void {
  try {
    localStorage.setItem(key, value)
  } catch {
    // Storage unavailable: the choice lasts for this page load only.
  }
}

export const fileView = ref<FileView>(VIEWS.find((v) => v.id === stored('vpanel.files.view'))?.id ?? 'list')
export const pageSize = ref(PAGE_SIZES.find((n) => String(n) === stored('vpanel.files.page')) ?? 100)

watch(fileView, (v) => store('vpanel.files.view', v))
watch(pageSize, (n) => store('vpanel.files.page', String(n)))
