<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { session, signOut } from '../state/session'
import AppIcon from './ui/AppIcon.vue'

const router = useRouter()
const open = ref(false)
const busy = ref(false)
const root = ref<HTMLElement | null>(null)
const trigger = ref<HTMLButtonElement | null>(null)
const menu = ref<HTMLElement | null>(null)

const username = computed(() => session.user?.username ?? '')
const initial = computed(() => username.value.charAt(0).toUpperCase() || '?')

function items(): HTMLElement[] {
  return Array.from(menu.value?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])
}

async function show(focusLast = false): Promise<void> {
  open.value = true
  await nextTick()
  const list = items()
  list[focusLast ? list.length - 1 : 0]?.focus()
}

function hide(returnFocus = false): void {
  open.value = false
  if (returnFocus) trigger.value?.focus()
}

function onMenuKeydown(e: KeyboardEvent): void {
  const list = items()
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
    hide(true)
  } else if (e.key === 'Tab') {
    hide()
  }
}

function onDocPointer(e: PointerEvent): void {
  if (root.value && !root.value.contains(e.target as Node)) hide()
}

watch(open, (v) => {
  if (v) document.addEventListener('pointerdown', onDocPointer)
  else document.removeEventListener('pointerdown', onDocPointer)
})
onBeforeUnmount(() => document.removeEventListener('pointerdown', onDocPointer))

function goSettings(): void {
  hide()
  void router.push('/settings')
}

async function logout(): Promise<void> {
  if (busy.value) return
  busy.value = true
  hide()
  await signOut()
  await router.replace('/login')
}
</script>

<template>
  <div ref="root" class="menu-wrap">
    <button
      ref="trigger"
      type="button"
      class="user-btn"
      aria-haspopup="menu"
      :aria-expanded="open"
      @click="open ? hide() : show()"
      @keydown.down.prevent="show()"
      @keydown.up.prevent="show(true)"
    >
      <span class="avatar" aria-hidden="true">{{ initial }}</span>
      <span class="user-name">{{ username }}</span>
      <AppIcon name="chevron-down" :size="14" />
    </button>
    <div v-if="open" ref="menu" class="menu" role="menu" aria-label="Tài khoản" @keydown="onMenuKeydown">
      <p class="menu-head">
        Đăng nhập với tên <strong>{{ username }}</strong>
      </p>
      <button type="button" class="menu-item" role="menuitem" @click="goSettings">
        <AppIcon name="settings" />
        Cài đặt
      </button>
      <button type="button" class="menu-item" role="menuitem" @click="logout">
        <AppIcon name="logout" />
        Đăng xuất
      </button>
    </div>
  </div>
</template>
