<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import type { FileEntry } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import type { IconName } from '../../components/ui/icons'
import { isArchive } from './paths'

// The "⋮" menu of one row. It is rendered once for the whole table, in
// <body> with fixed coordinates, because the table scrolls sideways and would
// clip a menu positioned inside it.
export type RowAction = 'open' | 'rename' | 'copypath' | 'perms' | 'extract' | 'size' | 'download' | 'project' | 'delete'

const props = defineProps<{
  entry: FileEntry | null
  /** the button the menu hangs from */
  anchor: HTMLElement | null
}>()
const emit = defineEmits<{ close: [returnFocus: boolean]; pick: [action: RowAction, entry: FileEntry] }>()

const menu = ref<HTMLElement | null>(null)
const pos = ref({ top: 0, left: 0 })

const items = computed(() => {
  const e = props.entry
  if (!e) return []
  const out: { id: RowAction; label: string; icon: IconName; danger?: boolean }[] = []
  if (e.type === 'dir') out.push({ id: 'open', label: 'Mở', icon: 'folder' })
  else if (e.type === 'file') out.push({ id: 'open', label: 'Sửa', icon: 'edit' })
  out.push({ id: 'rename', label: 'Đổi tên', icon: 'edit' })
  out.push({ id: 'copypath', label: 'Sao chép đường dẫn', icon: 'copy' })
  out.push({ id: 'perms', label: 'Phân quyền', icon: 'key' })
  if (e.type === 'file' && isArchive(e.name)) out.push({ id: 'extract', label: 'Giải nén', icon: 'archive' })
  if (e.type === 'dir') out.push({ id: 'size', label: 'Dung lượng', icon: 'disk' })
  out.push({ id: 'download', label: e.type === 'dir' ? 'Tải xuống (.zip)' : 'Tải xuống', icon: 'download' })
  if (e.type === 'file' && e.executable) out.push({ id: 'project', label: 'Tạo Go project từ file này', icon: 'box' })
  out.push({ id: 'delete', label: 'Xóa', icon: 'trash', danger: true })
  // "Sửa" and "Đổi tên" would share an icon
  if (out[0].id === 'open' && e.type === 'file') out[0].icon = 'file'
  return out
})

function buttons(): HTMLElement[] {
  return Array.from(menu.value?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])
}

function place(): void {
  const el = menu.value
  const a = props.anchor
  if (!el || !a) return
  const r = a.getBoundingClientRect()
  const w = el.offsetWidth
  const h = el.offsetHeight
  const gap = 4
  // under the button, right edges aligned; above it when there is no room below
  let top = r.bottom + gap
  if (top + h > window.innerHeight - 8) top = Math.max(8, r.top - gap - h)
  const left = Math.min(Math.max(8, r.right - w), window.innerWidth - w - 8)
  pos.value = { top, left }
  placedAt = { top: r.top, left: r.left }
}

/** where the button was when the menu was placed */
let placedAt = { top: 0, left: 0 }

function onPointer(e: PointerEvent): void {
  const target = e.target as Node
  if (menu.value?.contains(target) || props.anchor?.contains(target)) return
  emit('close', false)
}

// Something resized or scrolled: close if that moved the row away from under the menu.
function onReflow(): void {
  const r = props.anchor?.getBoundingClientRect()
  if (r && Math.abs(r.top - placedAt.top) < 1 && Math.abs(r.left - placedAt.left) < 1) return
  emit('close', false)
}

function listen(on: boolean): void {
  if (on) {
    document.addEventListener('pointerdown', onPointer)
    window.addEventListener('resize', onReflow)
    // capture: scroll events of inner scrollers do not bubble
    window.addEventListener('scroll', onReflow, true)
  } else {
    document.removeEventListener('pointerdown', onPointer)
    window.removeEventListener('resize', onReflow)
    window.removeEventListener('scroll', onReflow, true)
  }
}

watch(
  () => props.entry,
  async (e) => {
    listen(false)
    if (!e) return
    await nextTick()
    place()
    buttons()[0]?.focus()
    listen(true)
  },
)

onBeforeUnmount(() => listen(false))

function onKeydown(e: KeyboardEvent): void {
  const list = buttons()
  const i = list.indexOf(document.activeElement as HTMLElement)
  if (e.key === 'ArrowDown') {
    e.preventDefault()
    list[(i + 1) % list.length]?.focus()
  } else if (e.key === 'ArrowUp') {
    e.preventDefault()
    list[(i - 1 + list.length) % list.length]?.focus()
  } else if (e.key === 'Home') {
    e.preventDefault()
    list[0]?.focus()
  } else if (e.key === 'End') {
    e.preventDefault()
    list[list.length - 1]?.focus()
  } else if (e.key === 'Escape') {
    e.preventDefault()
    emit('close', true)
  } else if (e.key === 'Tab') {
    emit('close', true)
  }
}

function pick(id: RowAction): void {
  const e = props.entry
  if (e) emit('pick', id, e)
}
</script>

<template>
  <Teleport to="body">
    <div
      v-if="entry"
      ref="menu"
      class="menu row-menu"
      role="menu"
      :aria-label="`Thao tác với ${entry.name}`"
      :style="{ top: `${pos.top}px`, left: `${pos.left}px` }"
      @keydown="onKeydown"
    >
      <button
        v-for="item in items"
        :key="item.id"
        type="button"
        class="menu-item"
        :class="{ 'is-danger': item.danger }"
        role="menuitem"
        @click="pick(item.id)"
      >
        <AppIcon :name="item.icon" />
        {{ item.label }}
      </button>
    </div>
  </Teleport>
</template>

<style scoped>
.row-menu {
  position: fixed;
  right: auto;
  z-index: 120;
  min-width: 220px;
  max-height: calc(100vh - 16px);
  overflow-y: auto;
}
.menu-item.is-danger,
.menu-item.is-danger .icon {
  color: var(--danger);
}
</style>
