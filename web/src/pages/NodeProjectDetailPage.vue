<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { ApiError, errorMessage, isHandled } from '../api/http'
import type { Job, Project, ProjectAction, ProjectDefaults, ProjectSettings } from '../api/types'
import LogViewer, { type LogLoader } from '../components/LogViewer.vue'
import AlertBox from '../components/ui/AlertBox.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseCard from '../components/ui/BaseCard.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import { useNow } from '../composables/useNow'
import { usePolling } from '../composables/usePolling'
import { confirmDialog } from '../state/confirm'
import { toast, toastError } from '../state/toast'
import { dateTime, fromMB } from '../utils/format'
import JobDialog from './database/JobDialog.vue'
import NodeBuildCommand from './node/NodeBuildCommand.vue'
import NodeProjectForm from './node/NodeProjectForm.vue'
import NodeSetupSteps from './node/NodeSetupSteps.vue'
import { installRunning, needsInstall, nodeMissing, projectBadge, runLine, setupSteps } from './node/shared'
import ProjectCopies from './projects/ProjectCopies.vue'
import ProjectDomains from './projects/ProjectDomains.vue'
import ProjectWebsite from './projects/ProjectWebsite.vue'
import ProjectRedis from './projects/ProjectRedis.vue'
import { cpuTime, isUp, uptime } from './projects/shared'

// One Node.js project (/projects/node/<name>): its state and actions, installing its
// packages, settings, its Redis user, and logs.
type TabId = 'overview' | 'web' | 'settings' | 'redis' | 'logs'
const TABS: { id: TabId; label: string }[] = [
  { id: 'overview', label: 'Tổng quan' },
  { id: 'web', label: 'Website' },
  { id: 'settings', label: 'Cài đặt' },
  { id: 'redis', label: 'Redis' },
  { id: 'logs', label: 'Nhật ký' },
]

const route = useRoute()
const router = useRouter()
const name = computed(() => String(route.params.name ?? ''))
const project = shallowRef<Project | null>(null)
const defaults = shallowRef<ProjectDefaults | null>(null)
const error = ref('')
const missing = ref(false)
const now = useNow()
let gone = false

const poll = usePolling(async (signal) => {
  if (!name.value || gone || missing.value) return
  try {
    project.value = await api.project(name.value, { signal })
    error.value = ''
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) missing.value = true
    else if (!isHandled(e) && !project.value) error.value = errorMessage(e)
  }
}, 4000)

void (async () => {
  try {
    defaults.value = (await api.projects(undefined, 'node')).defaults
  } catch {
    // hints only
  }
})()

const tab = computed<TabId>(() => TABS.find((t) => t.id === route.query.tab)?.id ?? 'overview')
function select(id: TabId): void {
  void router.replace({ query: { ...route.query, tab: id === 'overview' ? undefined : id } })
}

const status = computed(() => project.value?.status ?? null)
const state = computed(() => (project.value ? projectBadge(project.value) : { label: '', tone: 'neutral' as const }))
// Until the app first runs, the overview leads with the steps to get there.
const settingUp = computed(() => !!project.value && !setupSteps(project.value).complete)
const up = computed(() => isUp(status.value?.state ?? ''))
const lastJobFailed = computed(() => project.value?.job?.state === 'failed')

// ---- actions ----

const busy = ref<ProjectAction | 'install' | 'free' | ''>('')
const job = shallowRef<Job | null>(null)

async function act(a: ProjectAction): Promise<void> {
  const p = project.value
  if (!p || busy.value) return
  busy.value = a
  try {
    await api.projectAction(p.name, a)
    toast.success(a === 'stop' ? `Đã dừng ${p.name}` : a === 'start' ? `Đã khởi động ${p.name}` : `Đã khởi động lại ${p.name}`)
    poll.refresh()
  } catch (e) {
    if (e instanceof ApiError && e.code === 'port_busy') await freePort(e.message)
    else toastError(e)
  } finally {
    busy.value = ''
  }
}

async function install(): Promise<void> {
  const p = project.value
  if (!p || busy.value) return
  busy.value = 'install'
  try {
    job.value = (await api.projectNodeInstall(p.name)).job
    poll.refresh()
  } catch (e) {
    toastError(e)
  } finally {
    busy.value = ''
  }
}

function onJobFinished(j: Job): void {
  if (j.state === 'done') toast.success('Đã cài xong thư viện')
  poll.refresh()
}

async function freePort(why?: string): Promise<void> {
  const p = project.value
  if (!p) return
  const ok = await confirmDialog({
    title: 'Port của project đang bị chiếm',
    message: (why || `Port ${p.port} đang bị chiếm bởi ${p.status.port_busy}.`) + ' Panel không bao giờ dừng dịch vụ hệ thống.',
    confirmText: 'Giải phóng port',
    danger: true,
  })
  if (!ok) return
  busy.value = 'free'
  try {
    await api.projectFreePort(p.name)
    toast.success(`Đã giải phóng port ${p.port} và khởi động ${p.name}`)
    poll.refresh()
  } catch (e) {
    toastError(e)
  } finally {
    busy.value = ''
  }
}

// ---- settings ----

const saving = ref(false)
const saveError = ref('')

async function save(s: ProjectSettings): Promise<void> {
  saving.value = true
  saveError.value = ''
  try {
    const before = project.value
    project.value = await api.updateProject(name.value, s)
    toast.success('Đã lưu cài đặt')
    if (before && before.node !== s.node && before.node_code?.modules) {
      toast.success(`Đổi sang Node.js ${s.node}: nên bấm “Cài lại thư viện” nếu app dùng gói có phần biên dịch`)
    }
  } catch (e) {
    if (!isHandled(e)) saveError.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

async function remove(): Promise<void> {
  const p = project.value
  if (!p) return
  const ok = await confirmDialog({
    title: `Xóa project ${p.name}?`,
    message: `Dịch vụ, user ${p.user} và biến môi trường bị xóa. Thư mục ${p.dir} (cả code và node_modules) được giữ lại.`,
    confirmText: 'Xóa project',
    danger: true,
  })
  if (!ok) return
  try {
    await api.deleteProject(p.name)
    gone = true
    toast.success(`Đã xóa project ${p.name}`)
    void router.push({ name: 'projects', query: { tab: 'node' } })
  } catch (e) {
    toastError(e)
  }
}

const loadLogs: LogLoader = (p, opts) => api.projectLogs(name.value, p, opts)
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div>
        <RouterLink class="crumb" :to="{ name: 'projects', query: { tab: 'node' } }">
          <AppIcon name="arrow-left" :size="14" />
          Project · Node.js
        </RouterLink>
        <h1 class="page-title">
          {{ name }}
          <BaseBadge v-if="project" :tone="state.tone">{{ state.label }}</BaseBadge>
        </h1>
      </div>
    </header>

    <div v-if="missing" class="card">
      <EmptyState icon="alert" title="Không có project này">
        <template #actions><BaseButton @click="router.push({ name: 'projects', query: { tab: 'node' } })">Về danh sách</BaseButton></template>
      </EmptyState>
    </div>
    <div v-else-if="error && !project" class="card">
      <EmptyState icon="alert" title="Không tải được project">{{ error }}</EmptyState>
    </div>

    <template v-else-if="project && status">
      <AlertBox v-if="nodeMissing(project)" tone="warn" class="block">
        Chưa cài Node.js {{ project.node }}.
        <RouterLink :to="{ name: 'app-node' }">Cài trong Ứng dụng → Node.js</RouterLink>, rồi quay lại đây.
      </AlertBox>
      <template v-if="!settingUp">
        <AlertBox v-if="installRunning(project)" tone="info" class="block">
          Đang cài thư viện…
          <button type="button" class="link" @click="job = project.job ?? null">Xem tiến trình</button>
        </AlertBox>
        <AlertBox v-else-if="lastJobFailed" tone="danger" class="block">
          Lần cài thư viện gần nhất lỗi: {{ project.job?.error }}
          <button type="button" class="link" @click="job = project.job ?? null">Xem log cài đặt</button>
        </AlertBox>
        <AlertBox v-else-if="needsInstall(project) && !status.listening" tone="warn" class="block">
          package.json cần {{ project.node_code?.deps }} thư viện nhưng chưa có node_modules.
          <BaseButton size="sm" variant="primary" :loading="busy === 'install'" @click="install">Cài thư viện</BaseButton>
        </AlertBox>
        <AlertBox v-if="status.state === 'failed' || (status.state === 'starting' && status.restarts > 2)" tone="danger" class="block">
          App dừng ngay sau khi chạy{{ status.last_exit ? ` (${status.last_exit})` : '' }}.
          <button type="button" class="link" @click="select('logs')">Xem nhật ký</button>
        </AlertBox>
      </template>
      <AlertBox v-if="status.port_busy" tone="danger" class="block">
        Port {{ project.port }} đang bị chiếm bởi {{ status.port_busy }}.
        <BaseButton size="sm" variant="danger" :loading="busy === 'free'" @click="freePort()">Giải phóng port</BaseButton>
      </AlertBox>
      <AlertBox v-else-if="status.state === 'running' && !status.listening" tone="warn" class="block">
        App đang chạy nhưng chưa nghe ở port {{ project.port }}
        <template v-if="status.listen_ports?.length"> (đang nghe {{ status.listen_ports.join(', ') }})</template>.
        App phải đọc biến môi trường <code>PORT</code>, hoặc bạn truyền <code>$PORT</code> trong lệnh chạy, ví dụ
        <code>npx next start -p $PORT</code>.
      </AlertBox>

      <div class="tabs" role="tablist" :aria-label="`Quản lý project ${name}`">
        <button v-for="t in TABS" :key="t.id" type="button" class="tab" role="tab" :aria-selected="tab === t.id"
          @click="select(t.id)">
          {{ t.label }}
        </button>
      </div>

      <div v-if="tab === 'overview'" class="stack">
        <NodeSetupSteps v-if="settingUp" :project="project" :installing="busy === 'install'"
          :starting="busy === 'start'" @install="install" @start="act('start')" @show-job="job = project.job ?? null"
          @settings="select('settings')" />
        <BaseCard title="Trạng thái">
          <template v-if="!settingUp" #actions>
            <div class="actions">
              <BaseButton v-if="project.node && project.node_code?.manifest" size="sm" :loading="busy === 'install'"
                :disabled="!!busy || installRunning(project) || !project.node_version" @click="install">
                <template #icon><AppIcon name="download" :size="14" /></template>
                {{ project.node_code?.modules ? 'Cài lại thư viện' : 'Cài thư viện' }}
              </BaseButton>
              <BaseButton v-if="!up" size="sm" variant="primary" :loading="busy === 'start'" :disabled="!!busy" @click="act('start')">
                <template #icon><AppIcon name="play" :size="14" /></template>
                Khởi động
              </BaseButton>
              <template v-else>
                <BaseButton size="sm" :loading="busy === 'restart'" :disabled="!!busy" @click="act('restart')">
                  <template #icon><AppIcon name="refresh" :size="14" /></template>
                  Khởi động lại
                </BaseButton>
                <BaseButton size="sm" :loading="busy === 'stop'" :disabled="!!busy" @click="act('stop')">
                  <template #icon><AppIcon name="stop" :size="14" /></template>
                  Dừng
                </BaseButton>
              </template>
            </div>
          </template>
          <dl class="kv">
            <div><dt>Node.js</dt><dd>{{ project.node ? project.node_version || `${project.node} (chưa cài)` : 'Không dùng' }}</dd></div>
            <div><dt>Lệnh chạy</dt><dd class="mono">{{ runLine(project) }}</dd></div>
            <div><dt>Port</dt><dd>127.0.0.1:{{ project.port }} {{ status.listening ? '· đang nghe' : '' }}</dd></div>
            <div><dt>Đã chạy</dt><dd>{{ uptime(status, now) }}</dd></div>
            <div><dt>RAM</dt><dd>{{ up ? fromMB(status.memory_mb) : '–' }}</dd></div>
            <div><dt>CPU đã dùng</dt><dd>{{ up ? cpuTime(status.cpu_sec) : '–' }}</dd></div>
            <div><dt>Tự khởi động lại</dt><dd>{{ status.restarts }} lần</dd></div>
            <div><dt>Thư mục code</dt><dd class="mono">
              <RouterLink :to="{ name: 'files', query: { path: project.dir } }">{{ project.dir }}</RouterLink>
            </dd></div>
            <div v-if="project.node"><dt>Thư viện</dt><dd>{{ !project.node_code?.manifest ? '–' : project.node_code.modules ? 'Đã có node_modules (chỉ đọc khi chạy)' : project.node_code.deps ? 'Chưa cài' : 'Không cần' }}</dd></div>
            <div><dt>Được ghi</dt><dd class="mono">{{ project.writable?.length ? project.writable.join(', ') : 'không thư mục nào' }}</dd></div>
            <div><dt>User</dt><dd class="mono">{{ project.user }}</dd></div>
            <div v-if="project.job"><dt>Cài thư viện lần cuối</dt><dd>
              {{ dateTime(project.job.started) }} ·
              <button type="button" class="link" @click="job = project.job ?? null">xem log</button>
            </dd></div>
          </dl>
        </BaseCard>

        <BaseCard v-if="!settingUp && (project.node || project.build_cmd)" title="Cập nhật code"
          subtitle="Tải code mới lên, chạy lệnh dưới đây nếu cần build trên VPS, rồi bấm Khởi động lại. App có thể lỗi trong lúc đang build.">
          <NodeBuildCommand :project="project" />
        </BaseCard>

        <ProjectCopies v-if="!settingUp" :project="project" :cores="defaults?.cpu_cores ?? 0" @saved="poll.refresh()" />

        <ProjectDomains :project="project.name" :port="project.port" />

        <BaseCard title="Xóa project">
          <p class="muted">Dịch vụ, user và biến môi trường bị xóa; thư mục code được giữ lại.</p>
          <BaseButton variant="danger" @click="remove">
            <template #icon><AppIcon name="trash" :size="14" /></template>
            Xóa project
          </BaseButton>
        </BaseCard>
      </div>

      <div v-if="tab === 'web'">
        <ProjectWebsite :project="project.name" :port="project.port" />
      </div>

      <div v-if="tab === 'settings'">
        <BaseCard title="Cài đặt" subtitle="Lưu cần nhập lại mã 2FA; project đang chạy được khởi động lại với cài đặt mới.">
          <AlertBox v-if="saveError" tone="danger" class="block">{{ saveError }}</AlertBox>
          <NodeProjectForm
            :key="`${project.name}-${project.created_at}`"
            :initial="project"
            :nodes="defaults?.nodes ?? (project.node ? [project.node] : [])"
            :root="defaults?.root ?? '/www/wwwroot'"
            :cores="defaults?.cpu_cores ?? 1"
            :busy="saving"
            submit-label="Lưu cài đặt"
            @submit="save"
          />
        </BaseCard>
      </div>

      <div v-if="tab === 'redis'">
        <ProjectRedis :project="project.name" :env="project.env" @env-changed="poll.refresh()" />
      </div>

      <div v-if="tab === 'logs'">
        <LogViewer :key="`logs-${project.name}`" :load="loadLogs" :label="`Nhật ký của ${project.name}`"
          subtitle="Đầu ra của app (console.log, lỗi) và các sự kiện của dịch vụ" />
      </div>
    </template>

    <div v-else class="card card-pad skeleton-stack" aria-hidden="true">
      <SkeletonBlock width="20%" />
      <SkeletonBlock v-for="i in 4" :key="i" :width="`${88 - i * 12}%`" />
    </div>

    <JobDialog :job="job" @close="job = null" @finished="onJobFinished" />
  </div>
</template>

<style scoped>
.page-title {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.crumb {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.crumb:hover {
  color: var(--accent);
}
.block {
  margin-bottom: 14px;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
.muted {
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.tabs {
  margin-bottom: 14px;
}
</style>
