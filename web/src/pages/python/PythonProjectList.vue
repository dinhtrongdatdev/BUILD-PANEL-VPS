<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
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
import PythonProjectForm from './PythonProjectForm.vue'
import { projectBadge, runLine } from './shared'

// The Python tab of "Project": Flask, Django, FastAPI… apps, each with its own Python
// environment, run by the panel like Go projects (own user, sandbox, start
// at boot, restart on crash). Python versions are installed in Ứng dụng →
// Python.
const router = useRouter()
const projects = shallowRef<Project[] | null>(null)
const defaults = shallowRef<ProjectDefaults | null>(null)
const error = ref('')

const poll = usePolling(async (signal) => {
  try {
    const r = await api.projects({ signal }, 'python')
    projects.value = r.projects
    defaults.value = r.defaults
    error.value = ''
  } catch (e) {
    if (!isHandled(e) && !projects.value) error.value = errorMessage(e)
  }
}, 5000)

const pythons = computed(() => defaults.value?.pythons ?? [])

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
  memory_max_mb: defaults.value?.memory_max_mb ?? 0,
  cpu_quota_pct: 0,
  allow_jit: false,
  runtime: 'python',
  python: pythons.value[0] ?? '',
  start: 'gunicorn',
  app: 'app:app',
  workers: 0,
  writable: ['data'],
  no_build: false,
}))

async function create(s: ProjectSettings): Promise<void> {
  creating.value = true
  createError.value = ''
  try {
    const p = await api.createProject(s)
    createOpen.value = false
    if (p.code && p.code.files === 0) {
      // An empty folder: the project page leads on (upload code, then .venv).
      toast.success(`Đã tạo project ${p.name} và thư mục ${p.dir}: giờ tải code vào thư mục đó`)
    } else {
      // The code is already there: make its .venv and install its packages now.
      toast.success(`Đã tạo project ${p.name}: đang tạo .venv và cài thư viện`)
      try {
        await api.projectPythonInstall(p.name)
      } catch (e) {
        if (!isHandled(e)) toast.error(errorMessage(e))
      }
    }
    void router.push({ name: 'python-project-detail', params: { name: p.name } })
  } catch (e) {
    if (!isHandled(e)) createError.value = errorMessage(e)
  } finally {
    creating.value = false
  }
}

function open(p: Project): void {
  void router.push({ name: 'python-project-detail', params: { name: p.name } })
}
// "Tạo project" on the "Tất cả" tab lands here with ?create=1.
const route = useRoute()
watch(
  () => [route.query.create, !!defaults.value] as const,
  ([want, ok]) => {
    if (want !== '1' || !ok) return
    createOpen.value = true
    const q = { ...route.query }
    delete q.create
    void router.replace({ query: q })
  },
  { immediate: true },
)

</script>

<template>
  <div>
    <div class="tab-head">
      <p class="tab-desc">
        Chạy app Flask, Django, FastAPI… mỗi project một môi trường Python riêng, user riêng, sandbox, tự chạy khi khởi
        động và tự hồi sinh khi lỗi.
      </p>
      <div class="tab-actions">
        <BaseButton @click="router.push({ name: 'app-python' })">
          <template #icon><AppIcon name="download" :size="14" /></template>
          Phiên bản Python
        </BaseButton>
        <BaseButton variant="primary" :disabled="!defaults" @click="createOpen = true">
          <template #icon><AppIcon name="plus" :size="14" /></template>
          Tạo project Python
        </BaseButton>
      </div>
    </div>

    <AlertBox v-if="defaults && !pythons.length" tone="info" class="block">
      Chưa cài Python nào cho project.
      <RouterLink :to="{ name: 'app-python' }">Cài Python</RouterLink>
      (chọn bản 3.11 → 3.14), rồi tạo project.
    </AlertBox>

    <div v-if="error && !projects" class="card">
      <EmptyState icon="alert" title="Không tải được danh sách project">
        {{ error }}
        <template #actions><BaseButton @click="poll.refresh()">Thử lại</BaseButton></template>
      </EmptyState>
    </div>

    <section v-else-if="projects && !projects.length" class="card intro" aria-labelledby="intro-title">
      <AppIcon name="code" :size="28" />
      <h2 id="intro-title" class="empty-title">Chưa có project Python</h2>
      <p class="empty-desc">Đưa một app Python lên VPS theo bốn bước, trang project kiểm tra từng bước cho bạn:</p>
      <ol class="steps">
        <li>
          <span class="step-num" aria-hidden="true">1</span>
          <span><strong>Tạo project</strong> — đặt tên, chọn Python và cách chạy. Panel tạo luôn thư mục
            <code>{{ defaults?.root ?? '/www/wwwroot' }}/&lt;tên&gt;</code>.</span>
        </li>
        <li>
          <span class="step-num" aria-hidden="true">2</span>
          <span><strong>Đưa code vào thư mục</strong> — nút “Mở thư mục” dẫn thẳng tới trình quản lý File: kéo thả code
            (app.py, requirements.txt hoặc pyproject.toml…) hoặc tải .zip lên rồi giải nén.</span>
        </li>
        <li>
          <span class="step-num" aria-hidden="true">3</span>
          <span><strong>Tạo .venv và cài thư viện</strong> — một nút bấm: panel tạo môi trường Python riêng trong
            <code>.venv</code> và cài các gói của project.</span>
        </li>
        <li>
          <span class="step-num" aria-hidden="true">4</span>
          <span><strong>Khởi động</strong> — app chạy bằng user riêng, trong sandbox, tự chạy lại khi lỗi; thêm tên miền ở
            Website.</span>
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
              <th scope="col">Python</th>
              <th scope="col">Chạy</th>
              <th scope="col" class="is-num">Port</th>
              <th scope="col" class="is-num">RAM</th>
            </tr>
          </thead>
          <tbody>
            <template v-if="projects">
              <tr v-for="p in projects" :key="p.name" class="row-link" @click="open(p)">
                <td>
                  <RouterLink class="name" :to="{ name: 'python-project-detail', params: { name: p.name } }" @click.stop>
                    {{ p.name }}
                  </RouterLink>
                  <span class="cell-sub mono">{{ p.dir }}</span>
                </td>
                <td>
                  <BaseBadge :tone="projectBadge(p).tone">{{ projectBadge(p).label }}</BaseBadge>
                </td>
                <td>{{ p.venv_python || p.python }}</td>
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

    <BaseModal :open="createOpen" title="Tạo project Python" size="lg" :dismissible="!creating" @close="createOpen = false">
      <AlertBox v-if="createError" tone="danger" class="block">{{ createError }}</AlertBox>
      <PythonProjectForm
        v-if="createOpen && defaults"
        create
        :initial="blank"
        :pythons="pythons"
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
