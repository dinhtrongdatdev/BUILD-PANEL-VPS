<script setup lang="ts">
import { computed, nextTick, onMounted, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { ApiError, errorMessage, isHandled } from '../api/http'
import type { Project, ProjectStatus } from '../api/types'
import BarMeter from '../components/BarMeter.vue'
import LogViewer, { type LogLoader } from '../components/LogViewer.vue'
import AlertBox from '../components/ui/AlertBox.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseCard from '../components/ui/BaseCard.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import { useNow } from '../composables/useNow'
import { usePolling } from '../composables/usePolling'
import { confirmDialog } from '../state/confirm'
import { toast, toastError } from '../state/toast'
import { dateTime, fromMB } from '../utils/format'
import { parentDir } from './files/paths'
import ProjectActions from './projects/ProjectActions.vue'
import ProjectConfig from './projects/ProjectConfig.vue'
import ProjectCopies from './projects/ProjectCopies.vue'
import ProjectDanger from './projects/ProjectDanger.vue'
import MonitorPanel from './monitor/MonitorPanel.vue'
import ProjectDomains from './projects/ProjectDomains.vue'
import ProjectWebsite from './projects/ProjectWebsite.vue'
import ProjectRedis from './projects/ProjectRedis.vue'
import ProjectStateBadge from './projects/ProjectStateBadge.vue'
import { cpuTime, ensureProjectDefaults, isUp, projectDefaults, uptime } from './projects/shared'

// One Go project (/projects/<name>): tabs Tổng quan, Cấu hình, Redis and
// Nhật ký (?tab=config|redis|logs), laid out like a website's page.

type TabId = 'overview' | 'web' | 'config' | 'redis' | 'logs'
const TABS: { id: TabId; label: string }[] = [
  { id: 'overview', label: 'Tổng quan' },
  { id: 'web', label: 'Website' },
  { id: 'config', label: 'Cài đặt' },
  { id: 'redis', label: 'Redis' },
  { id: 'logs', label: 'Nhật ký' },
]

const route = useRoute()
const router = useRouter()
const name = computed(() => String(route.params.name ?? ''))

const project = shallowRef<Project | null>(null)
const error = ref('')
/** the server says there is no such project */
const missing = ref(false)
/** a refresh failed after data was already shown: keep it, flag it */
const stale = ref(false)
const now = useNow(1000)

// Bumped whenever an action answers with newer data, so that a poll that was
// already on its way (and carries the state from before) is dropped.
let epoch = 0
/** the project was just deleted: nothing left to ask for */
let gone = false

const poll = usePolling(async (signal) => {
  const wanted = name.value
  // `name` is empty for a moment while the router leaves this page
  if (!wanted || gone || missing.value) return
  const mine = epoch
  try {
    const p = await api.project(wanted, { signal })
    if (wanted !== name.value || mine !== epoch) return
    // Links that only know a project's name (a website's, Sự cố's) lead
    // here whatever it is: Python and Node.js projects have their own page.
    if (p.runtime === 'python' || p.runtime === 'node') {
      gone = true
      void router.replace({ name: `${p.runtime}-project-detail`, params: { name: p.name }, query: route.query })
      return
    }
    project.value = p
    error.value = ''
    stale.value = false
  } catch (e) {
    if (isHandled(e) || wanted !== name.value || mine !== epoch) return
    if (e instanceof ApiError && e.status === 404) {
      missing.value = true
      project.value = null
    } else if (project.value) {
      stale.value = true
    } else {
      error.value = errorMessage(e)
    }
  }
}, 3000)

// The router titles every page of the module "Project" (again after each
// tab switch, which is a navigation too); say which project.
watch(
  [name, () => route.query.tab],
  ([n]) => {
    if (n) document.title = `${n} · Project Go · VPanel`
  },
  { immediate: true, flush: 'post' },
)

// Same component, another project (the address was edited): start over.
watch(name, (next) => {
  if (!next) return
  epoch++
  project.value = null
  error.value = ''
  missing.value = false
  stale.value = false
  poll.refresh()
})

onMounted(ensureProjectDefaults)

function apply(p: Project): void {
  epoch++
  project.value = p
  stale.value = false
  poll.refresh()
}

function applyStatus(status: ProjectStatus): void {
  if (project.value) apply({ ...project.value, status })
}

/** The Redis card rewrote the environment (and restarted the project): ask again now. */
function reload(): void {
  epoch++
  poll.refresh()
}

// The directory the program runs in and owns: the configured one, else the program's own.
const runDir = computed(() => {
  const p = project.value
  return p ? p.dir || parentDir(p.exec) : ''
})

const fixing = ref(false)

/** Ports the app listens on instead of the one the panel gave it. */
const wrongPorts = computed(() => {
  const p = project.value
  const ports = p?.status.listen_ports ?? []
  return p && ports.length && !ports.includes(p.port) ? ports : []
})

const freeing = ref(false)

async function freePort(): Promise<void> {
  const p = project.value
  if (!p || freeing.value) return
  const ok = await confirmDialog({
    title: 'Giải phóng port?',
    message: `Dừng ${p.status.port_busy} rồi khởi động ${p.name}. Panel không bao giờ dừng dịch vụ hệ thống (SSH, nginx, MariaDB, Redis…).`,
    confirmText: 'Giải phóng port',
    danger: true,
  })
  if (!ok) return
  freeing.value = true
  try {
    applyStatus(await api.projectFreePort(p.name))
    toast.success(`Đã giải phóng port ${p.port} và khởi động ${p.name}`)
    reload()
  } catch (e) {
    toastError(e)
  } finally {
    freeing.value = false
  }
}

async function fixPermissions(): Promise<void> {
  const p = project.value
  if (!p || fixing.value) return
  fixing.value = true
  try {
    apply(await api.fixProjectPermissions(p.name))
    toast.success(`Đã giao thư mục cho ${p.user || 'user của project'} và đặt quyền chạy cho file chạy`)
  } catch (e) {
    toastError(e)
  } finally {
    fixing.value = false
  }
}

function onDeleted(): void {
  // a late answer must not flash "not found" on the way out
  epoch++
  gone = true
  toast.success(`Đã xóa project ${name.value}`)
  void router.replace({ name: 'projects' })
}

const loadLogs: LogLoader = (p, opts) => api.projectLogs(name.value, p, opts)

const status = computed(() => project.value?.status ?? null)
const memoryPct = computed(() => {
  const p = project.value
  return p && p.memory_max_mb > 0 ? (p.status.memory_mb / p.memory_max_mb) * 100 : null
})

/** "RAM 256 MB · CPU 100%": the limits set in Cấu hình */
const limits = computed(() => {
  const p = project.value
  if (!p) return ''
  if (p.memory_max_mb <= 0 && p.cpu_quota_pct <= 0) return 'Không giới hạn'
  const ram = p.memory_max_mb > 0 ? fromMB(p.memory_max_mb) : 'không giới hạn'
  const cpu = p.cpu_quota_pct > 0 ? `${p.cpu_quota_pct}%` : 'không giới hạn'
  return `RAM ${ram} · CPU ${cpu}`
})

/** something keeps the project from serving: said above the tabs, whichever is open */
const hasProblem = computed(() => {
  const s = status.value
  if (!s) return false
  return s.state === 'no_binary' || !!s.port_busy || (s.state === 'running' && (wrongPorts.value.length > 0 || !s.listening))
})

// ---- tabs ----

const tab = computed<TabId>(() => {
  const q = String(route.query.tab ?? '')
  return TABS.find((t) => t.id === q)?.id ?? 'overview'
})

async function select(id: TabId): Promise<void> {
  if (id === tab.value) return
  await router.replace({ query: { ...route.query, tab: id === 'overview' ? undefined : id } })
}

const tablist = ref<HTMLElement | null>(null)

// Arrow keys move between tabs (roving tabindex), as in the ARIA tabs pattern.
async function onKeydown(e: KeyboardEvent): Promise<void> {
  const i = TABS.findIndex((t) => t.id === tab.value)
  let next = i
  if (e.key === 'ArrowRight') next = (i + 1) % TABS.length
  else if (e.key === 'ArrowLeft') next = (i - 1 + TABS.length) % TABS.length
  else if (e.key === 'Home') next = 0
  else if (e.key === 'End') next = TABS.length - 1
  else return
  e.preventDefault()
  // the tab is only selected once the router has moved on: wait for it, then for the DOM
  await select(TABS[next].id)
  await nextTick()
  tablist.value?.querySelector<HTMLElement>('[aria-selected="true"]')?.focus()
}
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div class="page-heading">
        <RouterLink class="crumb" :to="{ name: 'projects', query: { tab: 'go' } }">
          <AppIcon name="arrow-left" :size="14" />
          Project · Go
        </RouterLink>
        <div class="title-row">
          <h1 class="page-title">{{ name }}</h1>
          <ProjectStateBadge v-if="status" :state="status.state" />
        </div>
      </div>
      <div v-if="project && status" class="page-actions">
        <span v-if="stale" class="stale" role="status">
          <span class="stale-dot" aria-hidden="true" />
          Mất kết nối, đang thử lại…
        </span>
        <ProjectActions :name="project.name" :state="status.state" @done="applyStatus" />
      </div>
    </header>

    <div v-if="missing" class="card">
      <EmptyState icon="box" title="Không tìm thấy project">
        Không có project nào tên “{{ name }}”. Có thể nó đã bị xóa.
        <template #actions>
          <RouterLink class="btn btn-secondary btn-md" :to="{ name: 'projects' }">Về danh sách project</RouterLink>
        </template>
      </EmptyState>
    </div>

    <div v-else-if="!project && error" class="card">
      <EmptyState icon="alert" title="Không tải được project">
        {{ error }}
        <template #actions>
          <BaseButton @click="poll.refresh()">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Thử lại
          </BaseButton>
        </template>
      </EmptyState>
    </div>

    <template v-else-if="project && status">
      <div v-if="hasProblem" class="page-alerts">
        <AlertBox v-if="status.state === 'no_binary'" tone="danger">
          <p class="problem-title">Chưa chạy được: file chạy không dùng được</p>
          <p class="problem-text">
            {{ status.exec_problem || 'File chạy không tồn tại, hoặc không phải chương trình Linux cho máy chủ này.' }}
          </p>
          <p class="problem-text">
            Đưa đúng file vào chỗ bằng trang File, hoặc sửa “File chạy” ở thẻ
            <button type="button" class="link" @click="select('config')">Cài đặt</button>.
            <RouterLink :to="{ name: 'files', query: { path: runDir } }">Mở thư mục</RouterLink>
          </p>
        </AlertBox>
        <AlertBox v-if="status.port_busy" tone="danger">
          <p class="problem-title">Port {{ project.port }} đang bị chương trình khác chiếm</p>
          <p class="problem-text">
            {{ status.port_busy }}. Project không khởi động được cho tới khi port được giải phóng (thường là bản chạy tay
            qua SSH còn sót lại).
          </p>
          <BaseButton class="problem-action" size="sm" variant="danger" :loading="freeing" @click="freePort">
            Giải phóng port
          </BaseButton>
        </AlertBox>
        <AlertBox v-else-if="status.state === 'running' && wrongPorts.length" tone="warn">
          <p class="problem-title">App đang nghe port {{ wrongPorts.join(', ') }} thay vì port {{ project.port }}</p>
          <p class="problem-text">
            Panel đặt biến <code>PORT={{ project.port }}</code>, nhưng app tự chọn port khác (thường do đọc từ file .env).
            Website gắn với project sẽ không tới được app, và đổi port trong panel không có tác dụng. Hãy sửa app để đọc
            <code>os.Getenv("PORT")</code>, xóa dòng port trong .env, hoặc đổi port của project thành
            {{ wrongPorts[0] }}.
          </p>
        </AlertBox>
        <AlertBox v-else-if="status.state === 'running' && !status.listening" tone="warn">
          Ứng dụng đang chạy nhưng chưa nghe port {{ project.port }}. Nó phải lắng nghe trên
          <code>127.0.0.1:$PORT</code> (panel đặt <code>PORT={{ project.port }}</code>).
        </AlertBox>
      </div>

      <div ref="tablist" class="tabs" role="tablist" :aria-label="`Quản lý project ${name}`" @keydown="onKeydown">
        <button
          v-for="t in TABS"
          :id="`projtab-${t.id}`"
          :key="t.id"
          type="button"
          class="tab"
          role="tab"
          :aria-selected="tab === t.id"
          :aria-controls="`projpanel-${t.id}`"
          :tabindex="tab === t.id ? 0 : -1"
          @click="select(t.id)"
        >
          {{ t.label }}
        </button>
      </div>

      <!-- kept mounted (v-show): the attached domains are not asked for again on every visit -->
      <div v-show="tab === 'overview'" id="projpanel-overview" role="tabpanel" aria-labelledby="projtab-overview">
        <div class="stack">
          <MonitorPanel v-if="tab === 'overview'" kind="project" :name="project.name" />
          <div class="grid overview">
            <BaseCard class="span-5" title="Trạng thái">
              <template #actions>
                <span class="listen" :class="{ 'is-on': status.listening }">
                  <span class="listen-dot" aria-hidden="true" />
                  {{ status.listening ? 'Đang nghe' : 'Chưa nghe' }} port {{ project.port }}
                </span>
              </template>
              <dl class="kv live">
                <div>
                  <dt>Thời gian chạy</dt>
                  <dd>{{ uptime(status, now) }}</dd>
                </div>
                <div>
                  <dt>RAM đang dùng</dt>
                  <dd>
                    <template v-if="isUp(status.state)">
                      {{ fromMB(status.memory_mb) }}
                      <span v-if="project.memory_max_mb > 0" class="muted">/ {{ fromMB(project.memory_max_mb) }}</span>
                      <BarMeter v-if="memoryPct !== null" class="ram-bar" :value="memoryPct" />
                    </template>
                    <template v-else>–</template>
                  </dd>
                </div>
                <div>
                  <dt>CPU đã dùng</dt>
                  <dd>{{ isUp(status.state) ? cpuTime(status.cpu_sec) : '–' }}</dd>
                </div>
                <div>
                  <dt>PID</dt>
                  <dd>{{ status.pid > 0 ? status.pid : '–' }}</dd>
                </div>
                <div>
                  <dt>Số lần khởi động lại</dt>
                  <dd>{{ status.restarts }}</dd>
                </div>
                <div v-if="status.last_exit">
                  <dt>Lần thoát gần nhất</dt>
                  <dd>{{ status.last_exit }}</dd>
                </div>
              </dl>
            </BaseCard>

            <BaseCard class="span-7" title="Thông tin">
              <dl class="kv info">
                <div>
                  <dt>Port</dt>
                  <dd>
                    <code>{{ project.port }}</code>
                  </dd>
                </div>
                <div>
                  <dt>File chạy</dt>
                  <dd>
                    <code>{{ project.exec || '–' }}</code>
                  </dd>
                </div>
                <div>
                  <dt>Thư mục chạy</dt>
                  <dd>
                    <code>{{ runDir || '–' }}</code>
                    <RouterLink v-if="runDir" class="side-link" :to="{ name: 'files', query: { path: runDir } }">
                      Mở trong File
                    </RouterLink>
                  </dd>
                </div>
                <div>
                  <dt>User hệ thống</dt>
                  <dd>
                    <code>{{ project.user || '–' }}</code>
                  </dd>
                </div>
                <div>
                  <dt>Giới hạn</dt>
                  <dd>
                    {{ limits }}
                    <button type="button" class="link side-link" @click="select('config')">Đổi trong Cài đặt</button>
                  </dd>
                </div>
                <div>
                  <dt>Tạo lúc</dt>
                  <dd>{{ dateTime(project.created_at) }}</dd>
                </div>
              </dl>
            </BaseCard>
          </div>

          <ProjectDomains :key="`domains-${project.name}`" :project="project.name" :port="project.port" />
        </div>
      </div>

      <!-- kept mounted (v-show) so an edited form survives a look at another tab -->
      <div v-show="tab === 'config'" id="projpanel-config" role="tabpanel" aria-labelledby="projtab-config">
        <div class="grid">
          <ProjectConfig
            :key="`config-${project.name}`"
            class="span-8"
            :project="project"
            :cores="projectDefaults?.cpu_cores ?? 0"
            @saved="apply"
          />
          <div class="stack span-4">
            <ProjectCopies :key="`copies-${project.name}`" :project="project" :cores="projectDefaults?.cpu_cores ?? 0" @saved="apply" />
            <BaseCard title="Quyền thư mục">
              <div class="perms">
                <BaseButton size="sm" :loading="fixing" @click="fixPermissions">
                  <template #icon><AppIcon name="permissions" :size="14" /></template>
                  Sửa quyền thư mục
                </BaseButton>
                <p class="perms-text">
                  Giao lại thư mục chạy cho user <code>{{ project.user || 'của project' }}</code> và đặt quyền chạy cho
                  file chạy. Dùng sau khi bạn tải lên hoặc chép vào các tệp thuộc user khác.
                </p>
              </div>
            </BaseCard>
            <ProjectDanger :name="project.name" :user="project.user" :dir="runDir" @deleted="onDeleted" />
          </div>
        </div>
      </div>

      <div v-if="tab === 'web'" id="projpanel-web" role="tabpanel" aria-labelledby="projtab-web">
        <ProjectWebsite :key="`web-${project.name}`" :project="project.name" :port="project.port" />
      </div>

      <div v-if="tab === 'redis'" id="projpanel-redis" role="tabpanel" aria-labelledby="projtab-redis">
        <ProjectRedis :key="`redis-${project.name}`" :project="project.name" :env="project.env" @env-changed="reload" />
      </div>

      <div v-if="tab === 'logs'" id="projpanel-logs" role="tabpanel" aria-labelledby="projtab-logs">
        <LogViewer
          :key="`logs-${project.name}`"
          :load="loadLogs"
          :label="`Nhật ký của ${project.name}`"
          subtitle="Đầu ra của ứng dụng và các sự kiện của dịch vụ"
        />
      </div>
    </template>

    <!-- first load -->
    <div v-else class="stack" aria-hidden="true">
      <div class="grid">
        <div class="card card-pad skeleton-stack span-5">
          <SkeletonBlock width="30%" />
          <SkeletonBlock v-for="i in 4" :key="i" :width="`${92 - i * 10}%`" />
        </div>
        <div class="card card-pad skeleton-stack span-7">
          <SkeletonBlock width="22%" />
          <SkeletonBlock v-for="i in 4" :key="i" :width="`${88 - i * 12}%`" />
        </div>
      </div>
      <div class="card card-pad skeleton-stack">
        <SkeletonBlock width="16%" />
        <SkeletonBlock height="72px" />
      </div>
    </div>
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
.title-row .page-title {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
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

/* what keeps the project from serving, above the tabs */
.page-alerts {
  display: grid;
  gap: 10px;
  margin-bottom: 14px;
}
.problem-title {
  font-weight: 600;
}
.problem-text {
  margin-top: 2px;
  overflow-wrap: anywhere;
}
.problem-action {
  margin-top: 8px;
}
.alert code {
  font-size: var(--fs-xs);
}

/* the two cards of the first row end on the same line */
.overview {
  align-items: stretch;
}

.listen {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--fs-sm);
  font-weight: 500;
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.listen.is-on {
  color: var(--ok);
}
/* hollow while nothing listens, so it differs by shape as well as colour */
.listen-dot {
  width: 9px;
  height: 9px;
  border: 1.5px solid var(--border-strong);
  border-radius: 50%;
}
.listen.is-on .listen-dot {
  border-color: var(--ok-solid);
  background: var(--ok-solid);
}

.kv > div {
  align-items: baseline;
}
.live > div {
  grid-template-columns: minmax(120px, 42%) minmax(0, 1fr);
}
.info > div {
  grid-template-columns: minmax(96px, 24%) minmax(0, 1fr);
}
.live dd {
  font-weight: 500;
}
.kv code {
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
.muted {
  font-weight: 400;
  color: var(--text-2);
}
.ram-bar {
  max-width: 200px;
  margin-top: 5px;
}
/* a value and the link beside it: the link drops under the value when there is no room */
.info dd {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 2px 10px;
}
.info dd > code {
  min-width: 0;
}
.side-link {
  font-size: var(--fs-sm);
  white-space: nowrap;
}

.perms {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 14px;
}
.perms-text {
  flex: 1 1 280px;
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.perms-text code {
  color: var(--text);
}
</style>
