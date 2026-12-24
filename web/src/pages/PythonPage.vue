<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { Job, PythonInfo, PythonVersion } from '../api/types'
import AlertBox from '../components/ui/AlertBox.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseCard from '../components/ui/BaseCard.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import SkeletonRows from '../components/ui/SkeletonRows.vue'
import { usePolling } from '../composables/usePolling'
import { confirmDialog } from '../state/confirm'
import { toast, toastError } from '../state/toast'
import JobDialog from './database/JobDialog.vue'
import { MinorOf } from './python/versions'

// Ứng dụng → Python: the Python versions Python projects can use. They are
// CPython builds managed by uv, in their own folder, beside Ubuntu's own
// python3 (which apt needs untouched).
const router = useRouter()
const info = shallowRef<PythonInfo | null>(null)
const error = ref('')
const job = shallowRef<Job | null>(null)
const busy = ref('')
const choice = ref('')

const poll = usePolling(async (signal) => {
  try {
    info.value = await api.python({ signal })
    error.value = ''
    // A brand-new x.y.0 often lacks ready-made packages: suggest the newest
    // version that has had a bug-fix release.
    if (!choice.value) choice.value = installable.value.find((v) => Number(v.split('.')[2] ?? 0) >= 1) ?? installable.value[0] ?? ''
  } catch (e) {
    if (!isHandled(e) && !info.value) error.value = errorMessage(e)
  }
}, 5000)

const running = computed(() => info.value?.job?.state === 'running')
/** versions that can be added: the newest release of each, minus what is there */
const installable = computed(() => {
  const have = new Set((info.value?.installed ?? []).map((v) => v.minor))
  return (info.value?.available ?? []).filter((v) => !have.has(MinorOf(v)))
})

async function start(what: string, fn: () => Promise<{ job: Job }>): Promise<void> {
  if (busy.value) return
  busy.value = what
  try {
    job.value = (await fn()).job
    poll.refresh()
  } catch (e) {
    toastError(e)
  } finally {
    busy.value = ''
  }
}

function install(): void {
  const minor = MinorOf(choice.value)
  if (minor) void start('install', () => api.installPython(minor))
}

async function uninstall(v: PythonVersion): Promise<void> {
  const ok = await confirmDialog({
    title: `Gỡ Python ${v.minor}?`,
    message: `Python ${v.version} bị xóa khỏi ${info.value?.dir}. Project nào cũng không còn dùng được bản này.`,
    confirmText: 'Gỡ',
    danger: true,
  })
  if (ok) void start(`rm-${v.minor}`, () => api.uninstallPython(v.minor))
}

function onFinished(j: Job): void {
  if (j.state === 'done') toast.success(`${j.title}: xong`)
  poll.refresh()
}
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div>
        <RouterLink class="crumb" :to="{ name: 'apps' }">
          <AppIcon name="arrow-left" :size="14" />
          Ứng dụng
        </RouterLink>
        <h1 class="page-title">Python</h1>
        <p class="page-desc">
          Các phiên bản Python cho project Python. Mỗi bản nằm riêng trong thư mục của panel, không đụng tới python3 của
          Ubuntu; mỗi project tạo môi trường riêng (.venv) từ bản nó chọn.
        </p>
      </div>
      <BaseButton @click="router.push({ name: 'projects', query: { tab: 'python' } })">
        <template #icon><AppIcon name="code" :size="14" /></template>
        Project Python
      </BaseButton>
    </header>

    <div v-if="error && !info" class="card">
      <EmptyState icon="alert" title="Không tải được thông tin Python">{{ error }}</EmptyState>
    </div>

    <div v-else class="stack">
      <AlertBox v-if="info?.job && info.job.state !== 'done'" :tone="info.job.state === 'failed' ? 'danger' : 'info'">
        {{ info.job.title }}: {{ info.job.state === 'running' ? 'đang chạy…' : `lỗi: ${info.job.error}` }}
        <button type="button" class="link" @click="job = info.job">Xem log</button>
      </AlertBox>

      <BaseCard title="Cài thêm phiên bản"
        subtitle="Bản dựng sẵn CPython (python-build-standalone) qua uv của Astral, có kiểm tra mã băm; cài mất khoảng nửa phút.">
        <div v-if="info" class="add">
          <label class="sr-only" for="py-version">Phiên bản Python</label>
          <select id="py-version" v-model="choice" class="input" :disabled="!installable.length">
            <option v-for="v in installable" :key="v" :value="v">Python {{ v }}</option>
          </select>
          <BaseButton variant="primary" :loading="busy === 'install'" :disabled="!choice || running || !!busy" @click="install">
            <template #icon><AppIcon name="download" :size="14" /></template>
            Cài
          </BaseButton>
        </div>
        <p class="muted small">
          Công cụ uv: {{ info?.uv ? `bản ${info.uv}` : `chưa có (panel tự cài bản ${info?.uv_wanted ?? ''} đã ghim mã SHA-256 khi cài Python lần đầu)` }}.
          Bản 3.10 trở về trước đã hết hạn hỗ trợ bảo mật nên không được đề xuất.
        </p>
      </BaseCard>

      <BaseCard title="Đã cài" flush>
        <div class="table-wrap">
          <table role="table" class="table folds">
            <thead role="rowgroup">
              <tr role="row">
                <th role="columnheader" scope="col">Phiên bản</th>
                <th role="columnheader" scope="col">Project đang dùng</th>
                <th role="columnheader" scope="col">Cập nhật</th>
                <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
              </tr>
            </thead>
            <tbody role="rowgroup">
              <template v-if="info">
                <tr role="row" v-for="v in info.installed" :key="v.minor">
                  <td role="cell" class="is-strong">Python {{ v.version }}</td>
                  <td role="cell" data-label="Project đang dùng">
                    <template v-if="v.projects.length">
                      <template v-for="(p, i) in v.projects" :key="p">
                        <RouterLink :to="{ name: 'python-project-detail', params: { name: p } }">{{ p }}</RouterLink>
                        <span v-if="i < v.projects.length - 1">, </span>
                      </template>
                    </template>
                    <span v-else class="muted">–</span>
                  </td>
                  <td role="cell" data-label="Cập nhật">
                    <BaseButton v-if="v.upgrade" size="sm" :loading="busy === `up-${v.minor}`" :disabled="running || !!busy"
                      @click="start(`up-${v.minor}`, () => api.upgradePython(v.minor))">
                      Lên {{ v.upgrade }}
                    </BaseButton>
                    <span v-else class="muted">Mới nhất</span>
                  </td>
                  <td role="cell" class="is-action">
                    <BaseButton size="sm" variant="ghost" :disabled="running || !!busy || v.projects.length > 0"
                      :title="v.projects.length ? 'Đang có project dùng bản này' : undefined" @click="uninstall(v)">
                      Gỡ<span class="sr-only"> Python {{ v.minor }}</span>
                    </BaseButton>
                  </td>
                </tr>
                <tr role="row" v-if="!info.installed.length">
                  <td role="cell" colspan="4" class="muted">Chưa cài bản nào.</td>
                </tr>
              </template>
              <SkeletonRows v-else :cols="4" :rows="2" />
            </tbody>
          </table>
        </div>
      </BaseCard>
      <p class="muted small">
        Cập nhật bản vá (ví dụ 3.13.1 → 3.13.2) là bản sửa lỗi bảo mật: project dùng bản đó được khởi động lại để chạy bản
        mới, môi trường của project tự theo, không phải cài lại thư viện.
      </p>
    </div>

    <JobDialog :job="job" @close="job = null" @finished="onFinished" />
  </div>
</template>

<style scoped>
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
.page-desc {
  margin: 4px 0 0;
  color: var(--text-2);
  max-width: 70ch;
}
.add {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 10px;
}
.add .input {
  width: auto;
  min-width: 200px;
}
.muted {
  color: var(--text-2);
}
.small {
  font-size: var(--fs-sm);
  margin: 0;
}
</style>
