<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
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
import SystemInfo from './system/SystemInfo.vue'

// "Hệ thống": the operating system's package updates and restarting the VPS
// (the health checks "sys:updates" and "sys:reboot" link here). One status
// (GET /api/system/updates) feeds every card; the package card reads it again
// every few seconds while an upgrade runs. Once a reboot is under way the
// whole app waits for the VPS to come back, then reloads.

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
      description="Cập nhật các gói phần mềm của hệ điều hành và khởi động lại VPS."
    >
      <BaseButton :loading="loading && !!status" :disabled="!status && !loadError" @click="load">
        <template #icon><AppIcon name="refresh" :size="14" /></template>
        Làm mới
      </BaseButton>
    </PageHeader>

    <div v-if="!status && loadError" class="card">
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
