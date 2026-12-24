<script setup lang="ts">
import { computed, nextTick, onMounted, ref, shallowRef } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { SystemUpdates } from '../api/types'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import { session } from '../state/session'
import { toast, toastError } from '../state/toast'
import { clock, nowSec } from '../utils/format'
import PackageUpdates from './system/PackageUpdates.vue'
import RebootCard from './system/RebootCard.vue'
import RebootDialog from './system/RebootDialog.vue'
import RebootWait from './system/RebootWait.vue'
import ServerInfo from './system/ServerInfo.vue'
import SystemInfo from './system/SystemInfo.vue'
import TuningCard from './system/TuningCard.vue'

// "Hệ thống": the operating system's package updates and restarting the VPS
// (the first tab: the health checks "sys:updates" and "sys:reboot" link here),
// then the server's own figures (?tab=info) and what the panel sized for it
// (?tab=tuning). One status
// (GET /api/system/updates) feeds every card; the package card reads it again
// every few seconds while an upgrade runs. Once a reboot is under way the
// whole app waits for the VPS to come back, then reloads.

type TabId = 'update' | 'info' | 'tuning'
const TABS: { id: TabId; label: string }[] = [
  { id: 'update', label: 'Cập nhật và khởi động lại' },
  { id: 'info', label: 'Thông tin máy chủ' },
  { id: 'tuning', label: 'Cấu hình tối ưu' },
]
const route = useRoute()
const router = useRouter()
const tab = computed<TabId>(() => TABS.find((t) => t.id === route.query.tab)?.id ?? 'update')
const tablist = ref<HTMLElement | null>(null)

async function select(id: TabId): Promise<void> {
  if (id !== tab.value) await router.replace({ query: { tab: id === 'update' ? undefined : id } })
}

// Arrow keys move between tabs (roving tabindex), as in the ARIA tabs pattern.
async function onTabKeydown(e: KeyboardEvent): Promise<void> {
  const i = TABS.findIndex((t) => t.id === tab.value)
  const next = { ArrowRight: i + 1, ArrowLeft: i - 1 + TABS.length, Home: 0, End: TABS.length - 1 }[e.key]
  if (next === undefined) return
  e.preventDefault()
  await select(TABS[next % TABS.length].id)
  await nextTick()
  tablist.value?.querySelector<HTMLElement>('[aria-selected="true"]')?.focus()
}

const status = shallowRef<SystemUpdates | null>(null)
/** unix s of the answer in `status` */
const loadedAt = ref(0)
const loadError = ref('')
const loading = ref(false)
/** the reboot dialog: null = closed, otherwise the delay preselected (seconds) */
const rebootAsk = ref<number | null>(null)
/** > 0: the VPS is restarting (unix s it was due) and the page waits for it */
const waitAt = ref(0)

const hostname = computed(() => session.user?.hostname ?? '')

function take(st: SystemUpdates): void {
  status.value = st
  loadedAt.value = nowSec()
  loadError.value = ''
}

let seq = 0

async function load(): Promise<void> {
  const mine = ++seq
  loading.value = true
  try {
    const st = await api.systemUpdates()
    if (mine === seq) take(st)
  } catch (e) {
    if (mine !== seq || isHandled(e)) return
    if (status.value) toastError(e)
    else loadError.value = errorMessage(e)
  } finally {
    if (mine === seq) loading.value = false
  }
}

function askReboot(delay: number): void {
  const st = status.value
  if (st?.upgrade.running) {
    toast.info('Đang cập nhật gói: chờ cập nhật xong rồi hãy khởi động lại.')
    return
  }
  if (st && st.reboot_at > 0) {
    toast.info(`Đã hẹn khởi động lại lúc ${clock(st.reboot_at, true)}.`)
    return
  }
  rebootAsk.value = delay
}

function onRebootDone(delay: number, at: number): void {
  rebootAsk.value = null
  if (delay === 0) {
    waitAt.value = at || nowSec() + 5
    return
  }
  const when = at || nowSec() + delay
  if (status.value) status.value = { ...status.value, reboot_at: when }
  toast.success(`Đã hẹn khởi động lại VPS lúc ${clock(when)}`)
  void load()
}

function onCancelled(): void {
  if (status.value) status.value = { ...status.value, reboot_at: 0 }
  void load()
}

onMounted(() => void load())
</script>

<template>
  <div class="page">
    <PageHeader
      title="Hệ thống"
      description="Cập nhật hệ điều hành, khởi động lại VPS, xem phần cứng và tài nguyên của máy chủ."
    >
      <BaseButton v-if="tab === 'update'" :loading="loading && !!status" :disabled="!status && !loadError" @click="load">
        <template #icon><AppIcon name="refresh" :size="14" /></template>
        Làm mới
      </BaseButton>
    </PageHeader>

    <div ref="tablist" class="tabs" role="tablist" aria-label="Các phần của Hệ thống" @keydown="onTabKeydown">
      <button
        v-for="t in TABS"
        :id="`systab-${t.id}`"
        :key="t.id"
        type="button"
        class="tab"
        role="tab"
        :aria-selected="tab === t.id"
        :aria-controls="`syspanel-${t.id}`"
        :tabindex="tab === t.id ? 0 : -1"
        @click="select(t.id)"
      >
        {{ t.label }}
      </button>
    </div>

    <div :id="`syspanel-${tab}`" role="tabpanel" :aria-labelledby="`systab-${tab}`">
      <ServerInfo v-if="tab === 'info'" />
      <TuningCard v-else-if="tab === 'tuning'" />
      <div v-else-if="!status && loadError" class="card">
        <EmptyState icon="alert" title="Không tải được thông tin hệ thống">
          {{ loadError }}
          <template #actions>
            <BaseButton :loading="loading" @click="load">
              <template #icon><AppIcon name="refresh" :size="14" /></template>
              Thử lại
            </BaseButton>
          </template>
        </EmptyState>
      </div>

      <div v-else-if="!status" class="stack" aria-hidden="true">
        <div class="card card-pad skeleton-grid">
          <div v-for="i in 4" :key="i" class="skeleton-stack">
            <SkeletonBlock width="50%" height="12px" />
            <SkeletonBlock width="80%" height="18px" />
          </div>
        </div>
        <div class="card card-pad skeleton-stack">
          <SkeletonBlock width="35%" height="20px" />
          <SkeletonBlock width="55%" />
          <SkeletonBlock v-for="j in 4" :key="j" :width="`${90 - j * 10}%`" />
        </div>
        <div class="card card-pad skeleton-stack">
          <SkeletonBlock width="25%" />
          <SkeletonBlock width="70%" />
        </div>
      </div>

      <div v-else class="stack">
        <SystemInfo :status="status" :loaded-at="loadedAt" @reboot="askReboot(0)" />
        <PackageUpdates :status="status" @status="take" @refresh="load" @reboot="askReboot(0)" />
        <RebootCard :status="status" @ask="askReboot" @cancelled="onCancelled" @due="(at) => (waitAt = at)" />
      </div>
    </div>

    <RebootDialog
      :delay="rebootAsk"
      :hostname="hostname"
      @close="rebootAsk = null"
      @done="onRebootDone"
      @refresh="load"
    />
    <RebootWait v-if="waitAt" :at="waitAt" />
  </div>
</template>

<style scoped>
.skeleton-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 210px), 1fr));
  gap: 16px 24px;
}
</style>
