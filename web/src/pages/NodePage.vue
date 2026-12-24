<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { Job, NodeInfo, NodeVersion } from '../api/types'
import AlertBox from '../components/ui/AlertBox.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseCard from '../components/ui/BaseCard.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import SkeletonRows from '../components/ui/SkeletonRows.vue'
import { usePolling } from '../composables/usePolling'
import { confirmDialog } from '../state/confirm'
import { toast, toastError } from '../state/toast'
import JobDialog from './database/JobDialog.vue'
import { majorOf } from './node/shared'

// Ứng dụng → Node.js: the Node.js versions Node.js projects can use, the
// official builds of nodejs.org in the panel's own folder.
const router = useRouter()
const info = shallowRef<NodeInfo | null>(null)
const error = ref('')
const job = shallowRef<Job | null>(null)
const busy = ref('')
const choice = ref('')

const poll = usePolling(async (signal) => {
  try {
    info.value = await api.node({ signal })
    error.value = ''
    // The list may turn from bare versions ("24") into releases ("24.24.0").
    if (!installable.value.includes(choice.value))
      choice.value = installable.value.find((v) => majorOf(v) === majorOf(choice.value)) ?? installable.value[0] ?? ''
  } catch (e) {
    if (!isHandled(e) && !info.value) error.value = errorMessage(e)
  }
}, 5000)

const running = computed(() => info.value?.job?.state === 'running')
/** versions that can be added: the newest release of each, minus what is there */
const installable = computed(() => {
  const have = new Set((info.value?.installed ?? []).map((v) => v.major))
  return (info.value?.available ?? []).filter((v) => !have.has(majorOf(v)))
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
  const major = majorOf(choice.value)
  if (major) void start('install', () => api.installNode(major))
}

async function uninstall(v: NodeVersion): Promise<void> {
  const ok = await confirmDialog({
    title: `Gỡ Node.js ${v.major}?`,
    message: `Node.js ${v.version} bị xóa khỏi ${info.value?.dir}. Project nào cũng không còn dùng được bản này.`,
    confirmText: 'Gỡ',
    danger: true,
  })
  if (ok) void start(`rm-${v.major}`, () => api.uninstallNode(v.major))
}

async function useInShell(major: string): Promise<void> {
  if (busy.value) return
  busy.value = `def-${major}`
  try {
    info.value = await api.setNodeDefault(major)
    toast.success(major ? `Terminal dùng Node.js ${major}: gõ node, npm, npx được ngay` : 'Đã bỏ node khỏi Terminal')
  } catch (e) {
    toastError(e)
  } finally {
    busy.value = ''
  }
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
        <h1 class="page-title">Node.js</h1>
        <p class="page-desc">
          Các phiên bản Node.js cho project Node.js. Mỗi bản nằm riêng trong thư mục của panel, không đụng tới Node.js cài
          bằng cách khác trên VPS; mỗi project chọn bản nó chạy.
        </p>
      </div>
      <BaseButton @click="router.push({ name: 'projects', query: { tab: 'node' } })">
        <template #icon><AppIcon name="code" :size="14" /></template>
        Project Node.js
      </BaseButton>
    </header>

    <div v-if="error && !info" class="card">
      <EmptyState icon="alert" title="Không tải được thông tin Node.js">{{ error }}</EmptyState>
    </div>

    <div v-else class="stack">
      <AlertBox v-if="info?.job && info.job.state !== 'done'" :tone="info.job.state === 'failed' ? 'danger' : 'info'">
        {{ info.job.title }}: {{ info.job.state === 'running' ? 'đang chạy…' : `lỗi: ${info.job.error}` }}
        <button type="button" class="link" @click="job = info.job">Xem log</button>
      </AlertBox>

      <BaseCard title="Cài thêm phiên bản"
        subtitle="Bản LTS chính thức từ nodejs.org, có kiểm tra mã SHA-256 trước khi cài.">
        <div v-if="info" class="add">
          <label class="sr-only" for="node-version">Phiên bản Node.js</label>
          <select id="node-version" v-model="choice" class="input" :disabled="!installable.length">
            <option v-for="v in installable" :key="v" :value="v">Node.js {{ v }}</option>
          </select>
          <BaseButton variant="primary" :loading="busy === 'install'" :disabled="!choice || running || !!busy" @click="install">
            <template #icon><AppIcon name="download" :size="14" /></template>
            Cài
          </BaseButton>
        </div>
        <p class="muted small">
          Chọn cùng phiên bản lớn với Node.js bạn dùng để build. Bản 20 trở về trước đã hết hạn hỗ trợ bảo mật nên không
          được đề xuất.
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
                <th role="columnheader" scope="col">Terminal</th>
                <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
              </tr>
            </thead>
            <tbody role="rowgroup">
              <template v-if="info">
                <tr role="row" v-for="v in info.installed" :key="v.major">
                  <td role="cell" class="is-strong">Node.js {{ v.version }}</td>
                  <td role="cell" data-label="Project đang dùng">
                    <template v-if="v.projects.length">
                      <template v-for="(p, i) in v.projects" :key="p">
                        <RouterLink :to="{ name: 'node-project-detail', params: { name: p } }">{{ p }}</RouterLink>
                        <span v-if="i < v.projects.length - 1">, </span>
                      </template>
                    </template>
                    <span v-else class="muted">–</span>
                  </td>
                  <td role="cell" data-label="Cập nhật">
                    <BaseButton v-if="v.upgrade" size="sm" :loading="busy === `up-${v.major}`" :disabled="running || !!busy"
                      @click="start(`up-${v.major}`, () => api.upgradeNode(v.major))">
                      Lên {{ v.upgrade }}
                    </BaseButton>
                    <span v-else class="muted">Mới nhất</span>
                  </td>
                  <td role="cell" data-label="Terminal">
                    <BaseBadge v-if="info.default === v.major" tone="ok">Đang dùng</BaseBadge>
                    <BaseButton v-else size="sm" :loading="busy === `def-${v.major}`" :disabled="!!busy || info.foreign"
                      :title="info.foreign ? 'Máy đã có node cài theo cách khác' : 'node, npm, npx trong Terminal và SSH chạy bản này'"
                      @click="useInShell(v.major)">
                      Dùng trong Terminal
                    </BaseButton>
                  </td>
                  <td role="cell" class="is-action">
                    <BaseButton size="sm" variant="ghost" :disabled="running || !!busy || v.projects.length > 0"
                      :title="v.projects.length ? 'Đang có project dùng bản này' : undefined" @click="uninstall(v)">
                      Gỡ<span class="sr-only"> Node.js {{ v.major }}</span>
                    </BaseButton>
                  </td>
                </tr>
                <tr role="row" v-if="!info.installed.length">
                  <td role="cell" colspan="5" class="muted">Chưa cài bản nào.</td>
                </tr>
              </template>
              <SkeletonRows v-else :cols="5" :rows="2" />
            </tbody>
          </table>
        </div>
      </BaseCard>
      <p class="muted small">
        <template v-if="info?.foreign">
          Máy đã có <code>node</code> cài theo cách khác trong /usr/local/bin, nên panel không đặt node cho Terminal.
        </template>
        <template v-else>
          Bản “Đang dùng” chạy khi gõ <code>node</code>, <code>npm</code>, <code>npx</code> trong Terminal hoặc SSH. Gói cài
          bằng <code>npm install -g</code> nằm theo bản đó và mất khi cập nhật bản vá: nên cài gói vào từng project.
        </template>
        Cập nhật trong cùng phiên bản lớn (ví dụ 24.23.0 → 24.24.0) là bản sửa lỗi và bảo mật: project dùng bản đó được khởi
        động lại để chạy bản mới, không phải cài lại thư viện.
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
