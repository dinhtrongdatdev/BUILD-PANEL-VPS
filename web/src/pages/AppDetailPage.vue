<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import type { Job } from '../api/types'
import LogViewer, { type LogLoader, type LogSource } from '../components/LogViewer.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import { toast } from '../state/toast'
import AppConfig from './apps/AppConfig.vue'
import AppJobStrip from './apps/AppJobStrip.vue'
import AppOverview from './apps/AppOverview.vue'
import { appInfo, appTitle, LOG_SOURCE_LABELS, serviceState } from './apps/catalog'
import { useServices } from './apps/useServices'
import JobDialog from './database/JobDialog.vue'
import ServiceInstall from './database/ServiceInstall.vue'
import { isInstallJob } from './database/shared'

// One app (/apps/mariadb, /apps/redis, …): tabs Tổng quan, Cấu hình,
// Nhật ký and, for MariaDB, Database and Truy vấn chậm
// (?tab=config|logs|database|slow), for Redis its keys (?tab=keys). An app that
// is not installed shows only its install card.

// The databases and backups UI of "Cơ sở dữ liệu", loaded with its tab.
const RedisData = defineAsyncComponent(() => import('./apps/RedisData.vue'))
const SlowQueries = defineAsyncComponent(() => import('./apps/SlowQueries.vue'))
const MariaDbTab = defineAsyncComponent(() => import('./database/MariaDbTab.vue'))

type TabId = 'overview' | 'config' | 'logs' | 'database' | 'slow' | 'keys'
interface TabDef {
  id: TabId
  label: string
}

const route = useRoute()
const router = useRouter()
const name = computed(() => String(route.params.name ?? ''))

const { services, error, stale, refresh, patch, track, settle, jobOf } = useServices(5000)

const service = computed(() => services.value?.find((s) => s.name === name.value) ?? null)
/** the list arrived and has no such app */
const missing = computed(() => !!services.value && !service.value)
const info = computed(() => appInfo(name.value))
const title = computed(() => (service.value ? appTitle(service.value) : name.value))
const state = computed(() => (service.value ? serviceState(service.value) : null))
const job = computed(() => (service.value ? jobOf(service.value) : null))
/** bumped so the tabs start over after an install or an uninstall */
const generation = ref(0)

// The router titles every page of the module "Ứng dụng" (again after each
// tab switch, which is a navigation too); say which app.
watch(
  [title, () => route.query.tab],
  ([t]) => {
    if (t) document.title = `${t} · Ứng dụng · VPanel`
  },
  { immediate: true, flush: 'post' },
)

// ---- tabs ----
const tabs = computed<TabDef[]>(() => {
  const s = service.value
  const list: TabDef[] = [
    { id: 'overview', label: 'Tổng quan' },
    { id: 'config', label: 'Cấu hình' },
  ]
  if (s && s.log_sources.length) list.push({ id: 'logs', label: 'Nhật ký' })
  if (name.value === 'mariadb') list.push({ id: 'database', label: 'Database' }, { id: 'slow', label: 'Truy vấn chậm' })
  if (name.value === 'redis') list.push({ id: 'keys', label: 'Dữ liệu' })
  return list
})

const tab = computed<TabId>(() => {
  const q = String(route.query.tab ?? '')
  return tabs.value.find((t) => t.id === q)?.id ?? 'overview'
})

async function select(id: TabId): Promise<void> {
  if (id === tab.value) return
  await router.replace({ query: { ...route.query, tab: id === 'overview' ? undefined : id } })
}

const tablist = ref<HTMLElement | null>(null)

// Arrow keys move between tabs (roving tabindex), as in the ARIA tabs pattern.
async function onKeydown(e: KeyboardEvent): Promise<void> {
  const list = tabs.value
  const i = list.findIndex((t) => t.id === tab.value)
  let next = i
  if (e.key === 'ArrowRight') next = (i + 1) % list.length
  else if (e.key === 'ArrowLeft') next = (i - 1 + list.length) % list.length
  else if (e.key === 'Home') next = 0
  else if (e.key === 'End') next = list.length - 1
  else return
  e.preventDefault()
  // the tab is only selected once the router has moved on: wait for it, then for the DOM
  await select(list[next].id)
  await nextTick()
  tablist.value?.querySelector<HTMLElement>('[aria-selected="true"]')?.focus()
}

// ---- logs ----
const LOG_HINTS: Record<string, Partial<LogSource>> = {
  journal: { subtitle: 'Khởi động, dừng, lỗi của dịch vụ và những gì nó ghi ra (systemd journal)' },
  slow: {
    subtitle: 'Các truy vấn SQL chạy lâu hơn ngưỡng đã cấu hình',
    empty: 'Chưa có truy vấn chậm nào được ghi lại.',
  },
  file: { subtitle: 'File log của dịch vụ' },
}

const logSources = computed<LogSource[]>(() =>
  (service.value?.log_sources ?? []).map((id) => ({ id, label: LOG_SOURCE_LABELS[id] ?? id, ...LOG_HINTS[id] })),
)

const loadLogs: LogLoader = (p, opts) => api.serviceLogs(name.value, p, opts)

// ---- jobs (install, upgrade, uninstall) ----
/** the job whose log is open */
const shown = ref<Job | null>(null)

function onStarted(j: Job): void {
  track(name.value, j)
  shown.value = j
  refresh()
}

function onFinished(j: Job): void {
  settle(j)
  if (j.state === 'done') {
    toast.success(`${j.title || 'Tác vụ'}: hoàn tất`)
    if (j.kind === 'uninstall') generation.value++
  }
  refresh()
}

function closeJob(): void {
  shown.value = null
  refresh()
}

function onInstalled(): void {
  generation.value++
  refresh()
}
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div class="page-heading">
        <RouterLink class="crumb" :to="{ name: 'apps' }">
          <AppIcon name="arrow-left" :size="14" />
          Ứng dụng
        </RouterLink>
        <div class="title-row">
          <span class="title-icon" aria-hidden="true"><AppIcon :name="info.icon" :size="20" /></span>
          <h1 class="page-title">{{ title }}</h1>
          <BaseBadge v-if="state" :tone="state.tone">
            <span class="state-dot" aria-hidden="true" />
            {{ state.label }}
          </BaseBadge>
        </div>
        <p v-if="info.description" class="page-desc">{{ info.description }}</p>
      </div>
      <div v-if="stale" class="page-actions">
        <span class="stale" role="status">
          <span class="stale-dot" aria-hidden="true" />
          Mất kết nối, đang thử lại…
        </span>
      </div>
    </header>

    <div v-if="missing" class="card">
      <EmptyState icon="apps" title="Không tìm thấy ứng dụng">
        Panel không quản lý ứng dụng nào tên “{{ name }}”.
        <template #actions>
          <RouterLink class="btn btn-secondary btn-md" :to="{ name: 'apps' }">Về danh sách ứng dụng</RouterLink>
        </template>
      </EmptyState>
    </div>

    <div v-else-if="!services && error" class="card">
      <EmptyState icon="alert" title="Không tải được thông tin ứng dụng">
        {{ error }}
        <template #actions>
          <BaseButton @click="refresh">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Thử lại
          </BaseButton>
        </template>
      </EmptyState>
    </div>

    <div v-else-if="!service" class="stack" aria-hidden="true">
      <div class="card card-pad skeleton-stack">
        <SkeletonBlock width="30%" />
        <SkeletonBlock v-for="i in 3" :key="i" :width="`${85 - i * 12}%`" />
      </div>
    </div>

    <!-- not installed: only the install card (or the uninstall that is still finishing) -->
    <template v-else-if="!service.installed">
      <AppJobStrip v-if="job && !isInstallJob(job)" :job="job" @open="shown = job" />
      <ServiceInstall
        v-else
        :key="`install-${name}-${generation}`"
        :name="name"
        :title="title"
        :service="service"
        :points="info.points"
        :icon="info.icon"
        @installed="onInstalled"
      />
    </template>

    <template v-else>
      <AppJobStrip v-if="job" class="page-job" :job="job" @open="shown = job" />

      <div ref="tablist" class="tabs" role="tablist" :aria-label="`Quản lý ${title}`" @keydown="onKeydown">
        <button
          v-for="t in tabs"
          :id="`apptab-${t.id}`"
          :key="t.id"
          type="button"
          class="tab"
          role="tab"
          :aria-selected="tab === t.id"
          :aria-controls="`apppanel-${t.id}`"
          :tabindex="tab === t.id ? 0 : -1"
          @click="select(t.id)"
        >
          {{ t.label }}
        </button>
      </div>

      <div :id="`apppanel-${tab}`" role="tabpanel" :aria-labelledby="`apptab-${tab}`">
        <!-- the configuration form survives a look at another tab -->
        <KeepAlive include="AppConfig" :max="1">
          <AppOverview
            v-if="tab === 'overview'"
            :key="`overview-${name}-${generation}`"
            :service="service"
            :busy="!!job"
            @changed="refresh"
            @enabled="patch(name, { enabled: $event })"
            @started="onStarted"
          />
          <AppConfig v-else-if="tab === 'config'" :key="`config-${name}-${generation}`" :service="service" @saved="refresh" />
          <LogViewer
            v-else-if="tab === 'logs'"
            :key="`logs-${name}-${generation}`"
            :load="loadLogs"
            :label="`Nhật ký của ${title}`"
            :sources="logSources"
            :writer="title"
          />
          <SlowQueries v-else-if="tab === 'slow'" :key="`slow-${generation}`" @config="select('config')" />
          <RedisData v-else-if="tab === 'keys'" :key="`keys-${generation}`" />
          <MariaDbTab
            v-else
            :key="`database-${generation}`"
            :service="service"
            :strip="false"
            @missing="refresh"
            @changed="refresh"
          />
        </KeepAlive>
      </div>
    </template>

    <JobDialog :job="shown" @close="closeJob" @finished="onFinished" />
  </div>
</template>

<style scoped>
.crumb {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  margin-bottom: 2px;
  font-size: var(--fs-sm);
  color: var(--text-2);
  text-decoration: none;
  border-radius: 2px;
}
.crumb:hover {
  color: var(--accent);
}
.title-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 10px;
}
.title-icon {
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  border-radius: var(--radius);
  background: var(--accent-soft);
  color: var(--accent);
}
.title-row .page-title {
  overflow-wrap: anywhere;
}
.state-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}
.page-job {
  margin-bottom: 14px;
}
.stale {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--fs-sm);
  color: var(--warn);
}
.stale-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--meter-warn);
}
</style>
