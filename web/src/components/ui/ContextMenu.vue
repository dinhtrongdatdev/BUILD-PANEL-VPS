<script setup lang="ts" generic="Id extends string">
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'
import AppIcon from './AppIcon.vue'
import type { IconName } from './icons'

// A menu opened at a point (right-click, long press) or hanging from an
// element (a "⋮" button, the focused row for Shift+F10). It is rendered in
// <body> with fixed coordinates, so no scrolling or clipping parent cuts it
// off, and it is kept inside the window: it opens to the left of / above the
// point when there is no room to the right / below.
//
// The parent owns the open state: it sets `at` to open, and clears it on
// `close` and after `pick`, returning focus where the menu came from.

export interface MenuItem<T extends string = string> {
  id: T
  label: string
  icon?: IconName
  /** the shortcut, shown at the right ("Ctrl+C") */
  hint?: string
  /** the same for assistive tech, in aria-keyshortcuts form ("Control+C") */
  keys?: string
  danger?: boolean
}

/** a box in viewport coordinates; a point is a box of size 0 (a DOMRect fits) */
export interface MenuAt {
  left: number
  top: number
  width: number
  height: number
}

const props = withDefaults(
  defineProps<{
    /** drawn with a separator between groups */
    groups: MenuItem<Id>[][]
    /** where it opens; null = closed */
    at: MenuAt | null
    /** 'end': right edge on the right edge of `at` (a button at the end of a row) */
    align?: 'start' | 'end'
    label: string
    /** a line above the items, e.g. "3 mục đã chọn" */
    header?: string
    /** it closes when this element moves (the list scrolled) */
    anchor?: HTMLElement | null
    /** the button that opened it: a press there is left to that button (it toggles the menu) */
    trigger?: HTMLElement | null
  }>(),
  { align: 'start', header: '', anchor: null, trigger: null },
)
const emit = defineEmits<{ pick: [id: Id, ev: MouseEvent]; close: [returnFocus: boolean] }>()

const MARGIN = 8

const menu = ref<HTMLElement | null>(null)
const pos = ref({ top: 0, left: 0 })
/** where the anchor was when the menu was placed */
let anchorAt = { top: 0, left: 0 }
/**
 * Pointer clicks count only after a press inside the menu: the finger that
 * long-pressed a row is still down when the menu appears under it, and
 * lifting it must not pick an item.
 */
let armed = false

function items(): HTMLElement[] {
  return Array.from(menu.value?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])
}

function clamp(v: number, size: number, room: number): number {
  return Math.max(MARGIN, Math.min(v, room - size - MARGIN))
}

function place(): void {
  const el = menu.value
  const at = props.at
  if (!el || !at) return
  const w = el.offsetWidth
  const h = el.offsetHeight
  const vw = document.documentElement.clientWidth
  const vh = window.innerHeight
  const box = at.width > 0 || at.height > 0
  const gap = box ? 4 : 0
  let left: number
  if (props.align === 'end') {
    left = at.left + at.width - w
    if (left < MARGIN) left = at.left
  } else {
    left = at.left
    // no room on the right: open towards the left of the point
    if (left + w > vw - MARGIN) left = at.left + at.width - w
  }
  let top = at.top + at.height + gap
  // no room below: open upwards
  if (top + h > vh - MARGIN) top = at.top - gap - h
  pos.value = { left: clamp(left, w, vw), top: clamp(top, h, vh) }
  const r = props.anchor?.getBoundingClientRect()
  anchorAt = { top: r?.top ?? 0, left: r?.left ?? 0 }
}

function onPointer(e: PointerEvent): void {
  const t = e.target as Node
  if (menu.value?.contains(t) || props.trigger?.contains(t)) return
  emit('close', false)
}

// The page scrolled under the menu: it no longer points at what it is about.
function onScroll(e: Event): void {
  if (e.target instanceof Node && menu.value?.contains(e.target)) return
  const a = props.anchor
  if (a?.isConnected) {
    const r = a.getBoundingClientRect()
    if (Math.abs(r.top - anchorAt.top) < 1 && Math.abs(r.left - anchorAt.left) < 1) return
  }
  emit('close', false)
}

function onDismiss(): void {
  emit('close', false)
}

function listen(on: boolean): void {
  if (on) {
    document.addEventListener('pointerdown', onPointer)
    // capture: scroll events of inner scrollers do not bubble
    window.addEventListener('scroll', onScroll, true)
    window.addEventListener('resize', onDismiss)
    window.addEventListener('blur', onDismiss)
  } else {
    document.removeEventListener('pointerdown', onPointer)
    window.removeEventListener('scroll', onScroll, true)
    window.removeEventListener('resize', onDismiss)
    window.removeEventListener('blur', onDismiss)
  }
}

watch(
  () => props.at,
  async (at) => {
    listen(false)
    if (!at) return
    armed = false
    // measured at the top left, where nothing narrows it
    pos.value = { top: 0, left: 0 }
    await nextTick()
    if (props.at !== at) return
    place()
    items()[0]?.focus({ preventScroll: true })
    listen(true)
  },
)

onBeforeUnmount(() => listen(false))

/** "Đổi tên" -> "doi ten": typing "d" finds it */
function fold(s: string): string {
  return s
    .normalize('NFD')
    .replace(/\p{M}/gu, '')
    .replace(/đ/gi, 'd')
    .toLowerCase()
}

function onKeydown(e: KeyboardEvent): void {
  const list = items()
  const i = list.indexOf(document.activeElement as HTMLElement)
  const go = (n: number): void => {
    e.preventDefault()
    list[(n + list.length) % list.length]?.focus()
  }
  if (e.key === 'ArrowDown') go(i + 1)
  else if (e.key === 'ArrowUp') go(i < 0 ? -1 : i - 1)
  else if (e.key === 'Home') go(0)
  else if (e.key === 'End') go(-1)
  else if (e.key === 'Escape') {
    e.preventDefault()
    e.stopPropagation()
    emit('close', true)
  } else if (e.key === 'Tab') {
    // focus goes back to where the menu came from, and Tab moves on from there
    emit('close', true)
  } else if (e.key.length === 1 && e.key !== ' ' && !e.ctrlKey && !e.metaKey && !e.altKey) {
    // first letter: the next item starting with it
    const ch = fold(e.key)
    for (let k = 1; k <= list.length; k++) {
      const el = list[(i + k + list.length) % list.length]
      if (fold(el.dataset.label ?? '').startsWith(ch)) {
        e.preventDefault()
        el.focus()
        break
      }
    }
  }
}

// Hover and keyboard share one highlighted item.
function onHover(e: PointerEvent): void {
  if (e.pointerType === 'mouse') (e.currentTarget as HTMLElement).focus({ preventScroll: true })
}

function pick(id: Id, e: MouseEvent): void {
  // detail 0: Enter/Space on the item
  if (e.detail > 0 && !armed) return
  emit('pick', id, e)
}

function arm(): void {
  armed = true
}

function onFocusOut(e: FocusEvent): void {
  const to = e.relatedTarget
  if (to instanceof Node && !menu.value?.contains(to)) emit('close', false)
}
</script>

<template>
  <Teleport to="body">
    <div
      v-if="at"
      ref="menu"
      class="menu cmenu"
      role="menu"
      :aria-label="label"
      tabindex="-1"
      :style="{ top: `${pos.top}px`, left: `${pos.left}px` }"
      @keydown="onKeydown"
      @pointerdown="arm"
      @contextmenu.prevent
      @focusout="onFocusOut"
    >
      <p v-if="header" class="menu-head cmenu-head" aria-hidden="true">{{ header }}</p>
      <template v-for="(group, g) in groups" :key="g">
        <div v-if="g > 0" class="cmenu-sep" role="separator" />
        <button
          v-for="item in group"
          :key="item.id"
          type="button"
          class="menu-item"
          :class="{ 'is-danger': item.danger }"
          role="menuitem"
          tabindex="-1"
          :data-label="item.label"
          :aria-keyshortcuts="item.keys || undefined"
          @click="pick(item.id, $event)"
          @pointerenter="onHover"
        >
          <AppIcon v-if="item.icon" :name="item.icon" />
          <span class="cmenu-label">{{ item.label }}</span>
          <kbd v-if="item.hint" class="cmenu-hint" aria-hidden="true">{{ item.hint }}</kbd>
        </button>
      </template>
    </div>
  </Teleport>
</template>

<style scoped>
.cmenu {
  position: fixed;
  right: auto;
  /* above the top bar and the drawer; below modals (200+) and toasts */
  z-index: 150;
  min-width: 220px;
  max-width: min(340px, calc(100vw - 16px));
  max-height: calc(100vh - 16px);
  max-height: calc(100dvh - 16px);
  overflow-y: auto;
  overscroll-behavior: contain;
}
.cmenu:focus {
  outline: none;
}
.cmenu-head {
  font-weight: 600;
  color: var(--text);
  font-variant-numeric: tabular-nums;
}
.cmenu-sep {
  height: 1px;
  margin: 4px -4px;
  background: var(--border);
}
.cmenu-label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.cmenu-hint {
  flex: none;
  margin-left: 16px;
  font-family: inherit;
  font-size: var(--fs-xs);
  color: var(--text-3);
  white-space: nowrap;
}
/* inside the scrolling box: an outline outside the item would be cut off */
.menu-item:focus-visible {
  outline-offset: -2px;
}
.menu-item.is-danger,
.menu-item.is-danger .icon {
  color: var(--danger);
}
.menu-item.is-danger:hover,
.menu-item.is-danger:focus-visible {
  background: var(--danger-soft);
}
/* fingers: taller rows; no keyboard, so no shortcut hints */
@media (pointer: coarse) {
  .menu-item {
    padding-top: 10px;
    padding-bottom: 10px;
  }
}
@media (hover: none) {
  .cmenu-hint {
    display: none;
  }
}
</style>
