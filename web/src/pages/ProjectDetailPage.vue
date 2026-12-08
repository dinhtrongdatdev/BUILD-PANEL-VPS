<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, watch } from 'vue'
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
import ProjectDanger from './projects/ProjectDanger.vue'
import ProjectDomains from './projects/ProjectDomains.vue'
import ProjectRedis from './projects/ProjectRedis.vue'
import ProjectStateBadge from './projects/ProjectStateBadge.vue'
import { cpuTime, ensureProjectDefaults, isUp, projectDefaults, uptime } from './projects/shared'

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

// The router titles every page of the module "Go Project"; say which project.
watch(
  name,
  (n) => {
    if (n) document.title = `${n} · Go Project · VPanel`
  },
  { immediate: true },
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
  toast.success(`Đã xoá project ${name.value}`)
  void router.replace({ name: 'projects' })
}

const loadLogs: LogLoader = (p, opts) => api.projectLogs(name.value, p, opts)

const status = computed(() => project.value?.status ?? null)
const memoryPct = computed(() => {
  const p = project.value
  return p && p.memory_max_mb > 0 ? (p.status.memory_mb / p.memory_max_mb) * 100 : null
})
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div class="page-heading">
        <RouterLink class="crumb" :to="{ name: 'projects' }">
          <AppIcon name="arrow-left" :size="14" />
          Go Project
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
        Không có project nào tên “{{ name }}”. Có thể nó đã bị xoá.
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

    <div v-else-if="project && status" class="stack">
      <!-- Live status -->
      <BaseCard title="Trạng thái">
        <template #actions>
          <span class="listen" :class="{ 'is-on': status.listening }">
            <span class="listen-dot" aria-hidden="true" />
            {{ status.listening ? 'Đang nghe' : 'Chưa nghe' }} port {{ project.port }}
          </span>
        </template>

        <AlertBox v-if="status.state === 'no_binary'" tone="danger">
          <p class="problem-title">Chưa chạy được: file chạy không dùng được</p>
          <p class="problem-text">
            {{ status.exec_problem || 'File chạy không tồn tại, hoặc không phải chương trình Linux cho máy chủ này.' }}
          </p>
          <p class="problem-text">
            Đưa đúng file vào chỗ bằng trang File, hoặc sửa “File chạy” trong Cấu hình bên dưới.
            <RouterLink :to="{ name: 'files', query: { path: runDir } }">Mở thư mục</RouterLink>
          </p>
        </AlertBox>
        <AlertBox v-if="status.port_busy" tone="danger">
          <p class="problem-title">Port {{ project.port }} đang bị chương trình khác chiếm</p>
          <p class="problem-text">
            {{ status.port_busy }}. Project không khởi động được cho tới khi port được giải phóng (thường là bản chạy tay
            qua SSH còn sót lại).
          </p>
          <BaseButton size="sm" variant="danger" :loading="freeing" @click="freePort">Giải phóng port</BaseButton>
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

        <dl class="facts">
          <div>
            <dt>PID</dt>
            <dd>{{ status.pid > 0 ? status.pid : '–' }}</dd>
          </div>
          <div>
            <dt>Thời gian chạy</dt>
            <dd>{{ uptime(status, now) }}</dd>
          </div>
          <div>
            <dt>Số lần khởi động lại</dt>
            <dd>{{ status.restarts }}</dd>
          </div>
          <div>
            <dt>RAM đang dùng</dt>
            <dd>
              <template v-if="isUp(status.state)">
                {{ fromMB(status.memory_mb) }}
                <span v-if="project.memory_max_mb > 0" class="fact-sub">/ {{ fromMB(project.memory_max_mb) }}</span>
                <BarMeter v-if="memoryPct !== null" class="fact-bar" :value="memoryPct" />
              </template>
              <template v-else>–</template>
            </dd>
          </div>
          <div>
            <dt>CPU đã dùng</dt>
            <dd>{{ isUp(status.state) ? cpuTime(status.cpu_sec) : '–' }}</dd>
          </div>
          <div>
            <dt>User hệ thống</dt>
            <dd class="is-mono">{{ project.user || '–' }}</dd>
          </div>
          <div>
            <dt>Tạo lúc</dt>
            <dd>{{ dateTime(project.created_at) }}</dd>
          </div>
          <div class="is-wide">
            <dt>File chạy</dt>
            <dd class="is-mono">{{ project.exec || '–' }}</dd>
          </div>
          <div class="is-wide">
            <dt>Thư mục chạy</dt>
            <dd class="is-mono">
              {{ runDir || '–' }}
              <RouterLink v-if="runDir" class="open-dir" :to="{ name: 'files', query: { path: runDir } }">
                Mở trong File
              </RouterLink>
            </dd>
          </div>
        </dl>

        <div class="perms">
          <BaseButton :loading="fixing" @click="fixPermissions">
            <template #icon><AppIcon name="key" :size="14" /></template>
            Sửa quyền thư mục
          </BaseButton>
          <p class="perms-text">
            Giao lại thư mục chạy cho user <code>{{ project.user || 'của project' }}</code> và đặt quyền chạy cho file
            chạy. Dùng sau khi bạn tải lên hoặc chép vào các tệp thuộc user khác.
          </p>
        </div>

        <p v-if="status.last_exit" class="last-exit">
          <AppIcon name="info" :size="14" />
          <span>
            Lần thoát gần nhất: <strong>{{ status.last_exit }}</strong>
          </span>
        </p>
      </BaseCard>

      <ProjectDomains :key="`domains-${project.name}`" :project="project.name" :port="project.port" />

      <ProjectRedis :key="`redis-${project.name}`" :project="project.name" :env="project.env" @env-changed="reload" />

      <LogViewer
        :key="`logs-${project.name}`"
        :load="loadLogs"
        :label="`Nhật ký của ${project.name}`"
        subtitle="Đầu ra của ứng dụng và các sự kiện của dịch vụ"
      />

      <div class="grid">
        <ProjectConfig
          :key="`config-${project.name}`"
          class="span-8"
          :project="project"
          :cores="projectDefaults?.cpu_cores ?? 0"
          @saved="apply"
        />
        <ProjectDanger class="span-4" :name="project.name" :user="project.user" :dir="runDir" @deleted="onDeleted" />
      </div>
    </div>

    <!-- first load -->
    <div v-else class="stack" aria-hidden="true">
      <div class="card card-pad skeleton-stack">
        <SkeletonBlock width="18%" />
        <SkeletonBlock v-for="i in 3" :key="i" :width="`${88 - i * 12}%`" />
      </div>
      <div class="card card-pad skeleton-stack">
        <SkeletonBlock width="22%" />
        <SkeletonBlock height="96px" />
      </div>
      <div class="card card-pad skeleton-stack">
        <SkeletonBlock width="16%" />
        <SkeletonBlock height="220px" />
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

.facts {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(168px, 1fr));
  gap: 14px 20px;
  margin: 0;
}
.facts > div {
  min-width: 0;
}
/* paths are long: two columns where there is room for them */
.facts > .is-wide {
  grid-column: span 2;
}
.facts dt {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.facts dd {
  margin: 2px 0 0;
  font-size: var(--fs-lg);
  font-weight: 600;
  line-height: 1.3;
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}
.facts dd.is-mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  font-weight: 500;
  line-height: 1.6;
}
.fact-sub {
  font-size: var(--fs-sm);
  font-weight: 400;
  color: var(--text-2);
}
.fact-bar {
  max-width: 180px;
  margin-top: 6px;
}

.open-dir {
  margin-left: 8px;
  font-family: var(--font-sans);
  white-space: nowrap;
}
.problem-title {
  font-weight: 600;
}
.problem-text {
  margin-top: 2px;
  overflow-wrap: anywhere;
}
.perms {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 14px;
  margin-top: 14px;
  padding-top: 14px;
  border-top: 1px solid var(--border);
}
.perms-text {
  flex: 1 1 280px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.perms-text code {
  font-size: var(--fs-xs);
  color: var(--text);
}

.last-exit {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  margin-top: 14px;
  padding-top: 12px;
  border-top: 1px solid var(--border);
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.last-exit .icon {
  margin-top: 3px;
}
.last-exit strong {
  color: var(--text);
  overflow-wrap: anywhere;
}
.alert code {
  font-size: var(--fs-xs);
}

@container page (max-width: 400px) {
  .facts > .is-wide {
    grid-column: auto;
  }
}
</style>
