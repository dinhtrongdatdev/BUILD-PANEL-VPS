<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { Project, ProjectDefaults, ProjectSettings } from '../api/types'
import AlertBox from '../components/ui/AlertBox.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseModal from '../components/ui/BaseModal.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonRows from '../components/ui/SkeletonRows.vue'
import { usePolling } from '../composables/usePolling'
import { toast } from '../state/toast'
import { fromMB } from '../utils/format'
import PythonProjectForm from './python/PythonProjectForm.vue'
import { runLine, stateInfo } from './python/shared'

// "Python Project": Flask, Django, FastAPI… apps, each with its own Python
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
    toast.success(`Đã tạo project ${p.name}`)
    // Its environment and packages come next: start that right away.
    try {
      await api.projectPythonInstall(p.name)
    } catch (e) {
      if (!isHandled(e)) toast.error(errorMessage(e))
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
</script>

<template>
  <div class="page">
    <PageHeader
      title="Python Project"
      description="Chạy app Flask, Django, FastAPI… mỗi project một môi trường Python riêng, user riêng, sandbox, tự chạy khi khởi động và tự hồi sinh khi lỗi."
    >
      <BaseButton @click="router.push({ name: 'app-python' })">
        <template #icon><AppIcon name="settings" :size="14" /></template>
        Phiên bản Python
      </BaseButton>
      <BaseButton variant="primary" :disabled="!defaults" @click="createOpen = true">
        <template #icon><AppIcon name="plus" :size="14" /></template>
        Tạo project
      </BaseButton>
    </PageHeader>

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

    <div v-else-if="projects && !projects.length" class="card">
      <EmptyState icon="code" title="Chưa có project Python">
        Tải code lên một thư mục trong /www/wwwroot bằng trình quản lý File (kèm requirements.txt), rồi tạo project trỏ
        tới thư mục đó.
        <template #actions>
          <BaseButton variant="primary" :disabled="!defaults" @click="createOpen = true">Tạo project</BaseButton>
        </template>
      </EmptyState>
    </div>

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
                  <BaseBadge :tone="p.job?.state === 'running' ? 'accent' : stateInfo(p.status.state).tone">
                    {{ p.job?.state === 'running' ? 'Đang cài thư viện' : stateInfo(p.status.state).label }}
                  </BaseBadge>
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
        submit-label="Tạo và cài thư viện"
        @submit="create"
        @cancel="createOpen = false"
      />
    </BaseModal>
  </div>
</template>

<style scoped>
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
