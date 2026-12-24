<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import QuickSearch from '../components/QuickSearch.vue'
import ThemeToggle from '../components/ThemeToggle.vue'
import UserMenu from '../components/UserMenu.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BrandMark from '../components/ui/BrandMark.vue'
import BrandWord from '../components/ui/BrandWord.vue'
import { useHealth } from '../composables/useHealth'
import { navItems, type NavBadge, type NavItem } from '../nav'
import { session } from '../state/session'

const route = useRoute()
const router = useRouter()
const drawerOpen = ref(false)
/** how far a finger has pushed the drawer out, in px; null = no drag */
const drag = ref<number | null>(null)
const scrolled = ref(false)
const menuButton = ref<HTMLButtonElement | null>(null)
const sidebar = ref<HTMLElement | null>(null)

const hostname = computed(() => session.user?.hostname || window.location.hostname)
const version = computed(() => session.user?.version ?? '')

// Keeps the health summary polled (once a minute, tab visible) for the
// "Sự cố" badge; the overview and the incidents page read the same copy.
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

// Not RouterLink's own "active" class: that goes by the path, and one module's
// path may start with another's (/health and /health/traffic).
function isActive(item: NavItem): boolean {
  return route.name === item.name || !!item.subPages?.some((s) => s.name === route.name)
}

// ---- Tìm nhanh ----
const searching = ref(false)
const mac = /Mac|iPhone|iPad/.test(navigator.platform)

async function openDrawer(): Promise<void> {
  drawerOpen.value = true
  await nextTick()
  const links = sidebar.value
  ;(links?.querySelector<HTMLElement>('.nav-link.is-active') ?? links?.querySelector<HTMLElement>('.nav-link'))?.focus()
}

function closeDrawer(returnFocus = false): void {
  if (!drawerOpen.value) return
  drawerOpen.value = false
  // once the page is no longer inert
  if (returnFocus) void nextTick(() => menuButton.value?.focus({ preventScroll: true }))
}

function onKeydown(e: KeyboardEvent): void {
  if (e.key === 'Escape' && drawerOpen.value) closeDrawer(true)
  // the terminal and the editors keep their own Ctrl+K
  if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'k' && !e.defaultPrevented) {
    if ((e.target as HTMLElement | null)?.closest?.('.xterm, .cm-editor') || document.querySelector('.modal-backdrop')) return
    e.preventDefault()
    searching.value = true
  }
}

// Pushing the open drawer back to the left closes it, as in phone apps.
let from: { x: number; y: number; at: number } | null = null

function onTouchStart(e: TouchEvent): void {
  const t = e.touches[0]
  from = drawerOpen.value && e.touches.length === 1 ? { x: t.clientX, y: t.clientY, at: e.timeStamp } : null
}

function onTouchMove(e: TouchEvent): void {
  if (!from) return
  const dx = e.touches[0].clientX - from.x
  if (drag.value === null) {
    const dy = Math.abs(e.touches[0].clientY - from.y)
    if (dy > 10 && dy > Math.abs(dx)) from = null // the menu is being scrolled
    else if (dx < -10) drag.value = 0
    return
  }
  drag.value = Math.min(0, dx)
}

function onTouchEnd(e: TouchEvent): void {
  const moved = drag.value
  const start = from
  drag.value = null
  from = null
  if (moved === null || !start || e.type === 'touchcancel') return
  const speed = -moved / Math.max(1, e.timeStamp - start.at)
  if (moved < -(sidebar.value?.offsetWidth ?? 300) / 3 || speed > 0.5) closeDrawer(true)
}

// The phone's Back closes the open drawer and stays on the page. Back moves
// the browser's history before the guards run; a link moves it after them.
const position = (): unknown => window.history.state?.position
let settled = position()
const stopGuard = router.beforeEach(() => {
  if (!drawerOpen.value || position() === settled) return true
  closeDrawer()
  return false
})
const stopAfter = router.afterEach((_to, _from, failure) => {
  if (!failure) settled = position()
})

/** On phones the tabs of a page are one row that scrolls: keep the current one in sight. */
async function showCurrentTab(): Promise<void> {
  await nextTick()
  for (const bar of document.querySelectorAll<HTMLElement>('.content .tabs')) {
    const tab = bar.querySelector<HTMLElement>('[aria-selected="true"], [aria-current="page"]')
    if (tab && bar.scrollWidth > bar.clientWidth) {
      const off = tab.getBoundingClientRect().left - bar.getBoundingClientRect().left
      bar.scrollLeft += off - (bar.clientWidth - tab.offsetWidth) / 2
    }
  }
}

const wide = window.matchMedia('(min-width: 901px)')
function onWide(): void {
  if (wide.matches) closeDrawer()
}
function onScroll(): void {
  scrolled.value = window.scrollY > 4
}

watch(
  () => route.fullPath,
  () => {
    closeDrawer()
    void showCurrentTab()
    window.setTimeout(showCurrentTab, 500) // pages that draw their tabs once loaded
  },
  { flush: 'post' },
)
// The page behind the drawer does not scroll.
watch(drawerOpen, (open) => document.documentElement.classList.toggle('drawer-open', open))

onMounted(() => {
  document.addEventListener('keydown', onKeydown)
  window.addEventListener('scroll', onScroll, { passive: true })
  wide.addEventListener('change', onWide)
  void showCurrentTab()
  window.setTimeout(showCurrentTab, 500)
})
onBeforeUnmount(() => {
  document.removeEventListener('keydown', onKeydown)
  window.removeEventListener('scroll', onScroll)
  wide.removeEventListener('change', onWide)
  document.documentElement.classList.remove('drawer-open')
  stopGuard()
  stopAfter()
})
</script>

<template>
  <div class="shell" :class="{ 'is-drawer-open': drawerOpen }">
    <a class="skip-link" href="#main">Bỏ qua, tới nội dung chính</a>

    <aside
      id="sidebar"
      ref="sidebar"
      class="sidebar"
      :class="{ 'is-dragged': drag !== null }"
      :style="drag !== null ? { transform: `translateX(${drag}px)` } : undefined"
      @touchstart.passive="onTouchStart"
      @touchmove.passive="onTouchMove"
      @touchend="onTouchEnd"
      @touchcancel="onTouchEnd"
    >
      <div class="sidebar-brand">
        <BrandMark :size="26" />
        <span class="sidebar-id">
          <BrandWord />
          <span class="sidebar-host">{{ hostname }}</span>
        </span>
        <button type="button" class="icon-btn sidebar-close" aria-label="Đóng menu" @click="closeDrawer(true)">
          <AppIcon name="close" :size="18" />
        </button>
      </div>
      <nav class="nav" aria-label="Điều hướng chính">
        <template v-for="item in navItems" :key="item.name">
          <p v-if="item.section" class="nav-section">{{ item.section }}</p>
          <RouterLink
            :to="{ name: item.name }"
            class="nav-link"
            :class="{ 'is-active': isActive(item) }"
            :aria-current="isActive(item) ? 'page' : undefined"
          >
            <AppIcon :name="item.icon" :size="20" />
            <span class="nav-label">{{ item.label }}</span>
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
        </template>
      </nav>
      <p v-if="version" class="sidebar-foot">Phiên bản {{ version }}</p>
    </aside>
    <div class="scrim" aria-hidden="true" @click="closeDrawer()" />

    <div class="main-col" :inert="drawerOpen">
      <header class="topbar" :class="{ 'is-scrolled': scrolled }">
        <button
          ref="menuButton"
          type="button"
          class="icon-btn menu-btn"
          :aria-label="menuAlert ? `Mở menu (${menuAlert.label})` : 'Mở menu'"
          aria-controls="sidebar"
          :aria-expanded="drawerOpen"
          @click="openDrawer"
        >
          <AppIcon name="menu" :size="22" />
          <span v-if="menuAlert" class="menu-alert" :class="`is-${menuAlert.tone}`" aria-hidden="true" />
        </button>
        <div class="topbar-host" title="Tên máy chủ">
          <AppIcon name="server" />
          <span class="topbar-hostname">{{ hostname }}</span>
        </div>
        <button type="button" class="quick" aria-label="Tìm nhanh" :aria-keyshortcuts="mac ? 'Meta+K' : 'Control+K'" @click="searching = true">
          <AppIcon name="search" :size="16" />
          <span class="quick-text">Tìm website, project, trang…</span>
          <kbd class="quick-key">{{ mac ? '⌘K' : 'Ctrl K' }}</kbd>
        </button>
        <div class="topbar-tools">
          <RouterLink
            class="icon-btn bell"
            :to="{ name: 'health' }"
            :aria-label="badges.health ? `Sự cố: ${badges.health.label}` : 'Sự cố: không có'"
            :title="badges.health?.label ?? 'Không có sự cố'"
          >
            <AppIcon name="bell" :size="18" />
            <span v-if="badges.health" class="menu-alert" :class="`is-${badges.health.tone}`" aria-hidden="true" />
          </RouterLink>
          <ThemeToggle />
          <UserMenu />
        </div>
      </header>
      <main id="main" class="content" tabindex="-1">
        <RouterView />
      </main>
    </div>
    <QuickSearch :open="searching" @close="searching = false" />
  </div>
</template>
