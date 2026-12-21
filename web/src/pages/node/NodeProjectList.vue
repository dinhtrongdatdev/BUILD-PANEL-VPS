<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Project, ProjectDefaults, ProjectSettings } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { usePolling } from '../../composables/usePolling'
import { toast } from '../../state/toast'
import { fromMB } from '../../utils/format'
import NodeProjectForm from './NodeProjectForm.vue'
import { needsInstall, projectBadge, runLine } from './shared'

// The Node.js tab of "Project": Next.js, NestJS, Express… apps, built
// elsewhere and uploaded, run by the panel like Go projects (own user,
// sandbox, start at boot, restart on crash). Node.js versions are installed
// in Ứng dụng → Node.js.
const router = useRouter()
const projects = shallowRef<Project[] | null>(null)
const defaults = shallowRef<ProjectDefaults | null>(null)
const error = ref('')

const poll = usePolling(async (signal) => {
  try {
    const r = await api.projects({ signal }, 'node')
    projects.value = r.projects
    defaults.value = r.defaults
    error.value = ''
  } catch (e) {
    if (!isHandled(e) && !projects.value) error.value = errorMessage(e)
  }
}, 5000)

const nodes = computed(() => defaults.value?.nodes ?? [])

// ---- create ----

const createOpen = ref(false)
const creating = ref(false)
const createError = ref('')

const blank = computed<ProjectSettings>(() => ({
  name: '',
  exec: '',
  dir: '',
  port: defaults.value?.next_port ?? 8081,
  args: [],
  env: [],
  sandbox: 'strict',
  // Node.js takes tens of MB before the app itself: less than this is not worth trying
  memory_max_mb: defaults.value ? Math.max(defaults.value.memory_max_mb, 512) : 0,
  cpu_quota_pct: 0,
  allow_jit: true,
  runtime: 'node',
  node: nodes.value[0] ?? '',
  start: 'script',
  app: 'start',
  writable: ['data'],
  no_build: false,
}))

async function create(s: ProjectSettings): Promise<void> {
  creating.value = true
  createError.value = ''
  try {
    const p = await api.createProject(s)
    createOpen.value = false
    if (p.node_code?.files === 0) {
      // An empty folder: the project page leads on (upload the code, then its packages).
      toast.success(`Đã tạo project ${p.name} và thư mục ${p.dir}: giờ tải code đã build vào thư mục đó`)
    } else if (p.node_version && needsInstall(p)) {
      // The code is already there: install its packages now.
      toast.success(`Đã tạo project ${p.name}: đang cài thư viện`)
      try {
        await api.projectNodeInstall(p.name)
      } catch (e) {
        if (!isHandled(e)) toast.error(errorMessage(e))
      }
    } else {
      toast.success(`Đã tạo project ${p.name}`)
    }
    void router.push({ name: 'node-project-detail', params: { name: p.name } })
  } catch (e) {
    if (!isHandled(e)) createError.value = errorMessage(e)
  } finally {
    creating.value = false
  }
}

function open(p: Project): void {
  void router.push({ name: 'node-project-detail', params: { name: p.name } })
}
</script>

<template>
  <div>
    <div class="tab-head">
      <p class="tab-desc">
        Chạy app Next.js, NestJS, Express… đã build sẵn ở máy bạn: mỗi project một user riêng, sandbox, tự chạy khi khởi
        động và tự hồi sinh khi lỗi.
      </p>
      <div class="tab-actions">
        <BaseButton @click="router.push({ name: 'app-node' })">
          <template #icon><AppIcon name="settings" :size="14" /></template>
          Phiên bản Node.js
        </BaseButton>
        <BaseButton variant="primary" :disabled="!defaults" @click="createOpen = true">
          <template #icon><AppIcon name="plus" :size="14" /></template>
          Tạo project Node.js
        </BaseButton>
      </div>
    </div>

    <AlertBox v-if="defaults && !nodes.length" tone="info" class="block">
      Chưa cài Node.js nào cho project.
      <RouterLink :to="{ name: 'app-node' }">Cài Node.js</RouterLink>
      (cùng phiên bản lớn với máy bạn dùng để build), rồi tạo project.
    </AlertBox>

    <div v-if="error && !projects" class="card">
      <EmptyState icon="alert" title="Không tải được danh sách project">
        {{ error }}
        <template #actions><BaseButton @click="poll.refresh()">Thử lại</BaseButton></template>
      </EmptyState>
    </div>

    <section v-else-if="projects && !projects.length" class="card intro" aria-labelledby="intro-title">
      <AppIcon name="code" :size="28" />
      <h2 id="intro-title" class="empty-title">Chưa có project Node.js</h2>
      <p class="empty-desc">Đưa một app Node.js lên VPS theo bốn bước, trang project kiểm tra từng bước cho bạn:</p>
      <ol class="steps">
        <li>
          <span class="step-num" aria-hidden="true">1</span>
          <span><strong>Tạo project</strong> — đặt tên, chọn Node.js và cách chạy. Panel tạo luôn thư mục
            <code>{{ defaults?.root ?? '/www/wwwroot' }}/&lt;tên&gt;</code>.</span>
        </li>
        <li>
          <span class="step-num" aria-hidden="true">2</span>
          <span><strong>Build ở máy bạn rồi tải lên</strong> — chạy <code>npm run build</code>, nén code đã build kèm
            package.json và file lock (bỏ node_modules), tải .zip lên bằng trình quản lý File rồi giải nén.</span>
        </li>
        <li>
          <span class="step-num" aria-hidden="true">3</span>
          <span><strong>Cài thư viện</strong> — một nút bấm: panel cài các gói cần khi chạy (npm, pnpm hoặc yarn theo file
            lock) cho đúng Linux của VPS.</span>
        </li>
        <li>
          <span class="step-num" aria-hidden="true">4</span>
          <span><strong>Khởi động</strong> — app chạy bằng user riêng, trong sandbox, tự chạy lại khi lỗi; gắn tên miền và
            SSL ngay trong trang project.</span>
        </li>
      </ol>
      <div class="empty-actions">
        <BaseButton variant="primary" :disabled="!defaults" @click="createOpen = true">
          <template #icon><AppIcon name="plus" :size="14" /></template>
          Tạo project
        </BaseButton>
      </div>
    </section>

    <div v-else class="card">
      <div class="table-wrap">
        <table class="table">
          <thead>
            <tr>
              <th scope="col">Project</th>
              <th scope="col">Trạng thái</th>
              <th scope="col">Node.js</th>
              <th scope="col">Chạy</th>
              <th scope="col" class="is-num">Port</th>
              <th scope="col" class="is-num">RAM</th>
            </tr>
          </thead>
          <tbody>
            <template v-if="projects">
              <tr v-for="p in projects" :key="p.name" class="row-link" @click="open(p)">
                <td>
                  <RouterLink class="name" :to="{ name: 'node-project-detail', params: { name: p.name } }" @click.stop>
                    {{ p.name }}
                  </RouterLink>
                  <span class="cell-sub mono">{{ p.dir }}</span>
                </td>
                <td>
                  <BaseBadge :tone="projectBadge(p).tone">{{ projectBadge(p).label }}</BaseBadge>
                </td>
                <td>{{ p.node_version || `${p.node} (chưa cài)` }}</td>
                <td class="mono">{{ runLine(p) }}</td>
                <td class="is-num">{{ p.port }}</td>
                <td class="is-num">{{ p.status.memory_mb ? fromMB(p.status.memory_mb) : '–' }}</td>
              </tr>
            </template>
            <SkeletonRows v-else :cols="6" :rows="3" />
          </tbody>
        </table>
      </div>
    </div>

    <BaseModal :open="createOpen" title="Tạo project Node.js" size="lg" :dismissible="!creating" @close="createOpen = false">
      <AlertBox v-if="createError" tone="danger" class="block">{{ createError }}</AlertBox>
      <NodeProjectForm
        v-if="createOpen && defaults"
        create
        :initial="blank"
        :nodes="nodes"
        :root="defaults.root"
        :cores="defaults.cpu_cores"
        :busy="creating"
        submit-label="Tạo project"
        @submit="create"
        @cancel="createOpen = false"
      />
    </BaseModal>
  </div>
</template>

<style scoped>
/* what the tab is for, and its buttons (the page header belongs to "Project") */
.tab-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px 16px;
  margin-bottom: 14px;
}
.tab-desc {
  flex: 1 1 360px;
  max-width: 72ch;
  margin: 0;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.tab-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
/* empty state with the steps (as on the Go project page) */
.intro {
  display: grid;
  justify-items: center;
  gap: 6px;
  padding: 32px 20px;
  color: var(--text-3);
  text-align: center;
}
.steps {
  display: grid;
  gap: 10px;
  max-width: 560px;
  margin: 10px 0 6px;
  padding: 0;
  list-style: none;
  text-align: left;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.steps li {
  display: flex;
  align-items: flex-start;
  gap: 10px;
}
.steps strong {
  color: var(--text);
}
.steps code {
  padding: 1px 5px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--surface-2);
  font-size: var(--fs-xs);
  color: var(--text);
  white-space: nowrap;
}
.step-num {
  flex: none;
  display: grid;
  place-items: center;
  width: 22px;
  height: 22px;
  border-radius: 50%;
  background: var(--accent-soft);
  color: var(--accent);
  font-size: var(--fs-xs);
  font-weight: 700;
}

.block {
  margin-bottom: 14px;
}
.name {
  font-weight: 600;
}
.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.row-link {
  cursor: pointer;
}
</style>
