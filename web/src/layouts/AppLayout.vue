<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import ThemeToggle from '../components/ThemeToggle.vue'
import UserMenu from '../components/UserMenu.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BrandMark from '../components/ui/BrandMark.vue'
import { useHealth } from '../composables/useHealth'
import { navItems, type NavBadge, type NavItem } from '../nav'
import { session } from '../state/session'

const route = useRoute()
const drawerOpen = ref(false)
const menuButton = ref<HTMLButtonElement | null>(null)
const sidebar = ref<HTMLElement | null>(null)

const hostname = computed(() => session.user?.hostname || window.location.hostname)
const version = computed(() => session.user?.version ?? '')

// Keeps the health summary polled (once a minute, tab visible) for the
// "Giám sát" badge; the dashboard and the health page read the same copy.
useHealth()

const badges = computed(() => {
  const out: Record<string, NavBadge | null> = {}
  for (const item of navItems) out[item.name] = item.badge?.() ?? null
  return out
})

/** On phones the sidebar is a closed drawer: a badge also flags the menu button. */
const menuAlert = computed(() => {
  for (const item of navItems) {
    const b = badges.value[item.name]
    if (b) return { tone: b.tone, label: `${item.label}: ${b.label}` }
  }
  return null
})

// Not RouterLink's own "active" class: the home entry has an empty child path,
// which vue-router treats as active on every sibling route.
function isActive(item: NavItem): boolean {
  const base = `/${item.path}`
  return item.path === '' ? route.path === '/' : route.path === base || route.path.startsWith(`${base}/`)
}

async function openDrawer(): Promise<void> {
  drawerOpen.value = true
  await nextTick()
  sidebar.value?.querySelector<HTMLElement>('.nav-link')?.focus()
}

function closeDrawer(returnFocus = false): void {
  if (!drawerOpen.value) return
  drawerOpen.value = false
  if (returnFocus) menuButton.value?.focus()
}

function onKeydown(e: KeyboardEvent): void {
  if (e.key === 'Escape' && drawerOpen.value) closeDrawer(true)
}

watch(
  () => route.fullPath,
  () => closeDrawer(),
)

onMounted(() => document.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => document.removeEventListener('keydown', onKeydown))
</script>

<template>
  <div class="shell" :class="{ 'is-drawer-open': drawerOpen }">
    <a class="skip-link" href="#main">Bỏ qua, tới nội dung chính</a>

    <aside id="sidebar" ref="sidebar" class="sidebar">
      <div class="sidebar-brand">
        <BrandMark :size="26" />
        <span class="sidebar-name">VPanel</span>
        <button type="button" class="icon-btn sidebar-close" aria-label="Đóng menu" @click="closeDrawer(true)">
          <AppIcon name="close" :size="18" />
        </button>
      </div>
      <nav class="nav" aria-label="Điều hướng chính">
        <RouterLink
          v-for="item in navItems"
          :key="item.name"
          :to="{ name: item.name }"
          class="nav-link"
          :class="{ 'is-active': isActive(item) }"
          :aria-current="isActive(item) ? 'page' : undefined"
        >
          <AppIcon :name="item.icon" :size="18" />
          <span>{{ item.label }}</span>
          <template v-if="badges[item.name]">
            <span
              class="nav-badge"
              :class="[`is-${badges[item.name]!.tone}`, { 'is-dot': !badges[item.name]!.count }]"
              :title="badges[item.name]!.label"
              aria-hidden="true"
              >{{ badges[item.name]!.count || '' }}</span
            >
            <span class="sr-only">({{ badges[item.name]!.label }})</span>
          </template>
        </RouterLink>
      </nav>
      <p v-if="version" class="sidebar-foot">Phiên bản {{ version }}</p>
    </aside>
    <div class="scrim" aria-hidden="true" @click="closeDrawer()" />

    <div class="main-col">
      <header class="topbar">
        <button
          ref="menuButton"
          type="button"
          class="icon-btn menu-btn"
          :aria-label="menuAlert ? `Mở menu (${menuAlert.label})` : 'Mở menu'"
          aria-controls="sidebar"
          :aria-expanded="drawerOpen"
          @click="openDrawer"
        >
          <AppIcon name="menu" :size="20" />
          <span v-if="menuAlert" class="menu-alert" :class="`is-${menuAlert.tone}`" aria-hidden="true" />
        </button>
        <div class="topbar-host" title="Tên máy chủ">
          <AppIcon name="server" />
          <span class="topbar-hostname">{{ hostname }}</span>
        </div>
        <div class="topbar-tools">
          <ThemeToggle />
          <UserMenu />
        </div>
      </header>
      <main id="main" class="content" tabindex="-1">
        <RouterView />
      </main>
    </div>
  </div>
</template>
