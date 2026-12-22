<script setup lang="ts">
import { ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Project, ProjectStatus } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { useNow } from '../../composables/useNow'
import { usePolling } from '../../composables/usePolling'
import { toast } from '../../state/toast'
import { fromMB } from '../../utils/format'
import ProjectActions from './ProjectActions.vue'
import ProjectCreateDialog from './ProjectCreateDialog.vue'
import ProjectStateBadge from './ProjectStateBadge.vue'
import { isUp, projectDefaults, uptime } from './shared'

const router = useRouter()
const projects = shallowRef<Project[] | null>(null)
const error = ref('')
/** a refresh failed after data was already shown: keep it, flag it */
const stale = ref(false)
const creating = ref(false)
const now = useNow(5000)

// Bumped whenever an action answers, so that a poll that was already on its
// way (and carries the state from before the action) is dropped.
let epoch = 0

const poll = usePolling(async (signal) => {
  const mine = epoch
  try {
    const r = await api.projects({ signal })
    if (mine !== epoch) return
    projects.value = r.projects
    projectDefaults.value = r.defaults
    error.value = ''
    stale.value = false
  } catch (e) {
    if (isHandled(e)) return
    if (projects.value) stale.value = true
    else error.value = errorMessage(e)
  }
}, 5000)

function onStatus(name: string, status: ProjectStatus): void {
  epoch++
  projects.value = projects.value?.map((p) => (p.name === name ? { ...p, status } : p)) ?? null
  poll.refresh()
}

function memory(p: Project): string {
  if (!isUp(p.status.state)) return '–'
  const used = fromMB(p.status.memory_mb)
  return p.memory_max_mb > 0 ? `${used} / ${fromMB(p.memory_max_mb)}` : used
}

/** Under the state: why it failed, else how often the service was restarted ("" = nothing to add). */
function stateNote(p: Project): string {
  if (p.status.state === 'failed' && p.status.last_exit) return p.status.last_exit
  return p.status.restarts > 0 ? `khởi động lại ${p.status.restarts} lần` : ''
}

function onCreated(p: Project): void {
  creating.value = false
  toast.success(`Đã tạo project ${p.name}`)
  void router.push({ name: 'project-detail', params: { name: p.name } })
}
// "Tạo project" on the "Tất cả" tab lands here with ?create=1.
const route = useRoute()
watch(
  () => [route.query.create, !!projectDefaults.value] as const,
  ([want, ok]) => {
    if (want !== '1' || !ok) return
    creating.value = true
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
        Chạy ứng dụng Go như một dịch vụ: mỗi project trỏ tới một chương trình trong /www/wwwroot, có user hệ thống,
        port và giới hạn tài nguyên riêng.
      </p>
      <div class="tab-actions">
        <span v-if="stale" class="stale" role="status">
          <span class="stale-dot" aria-hidden="true" />
          Mất kết nối, đang thử lại…
        </span>
        <BaseButton v-if="projectDefaults" variant="primary" @click="creating = true">
          <template #icon><AppIcon name="plus" :size="14" /></template>
          Tạo project Go
        </BaseButton>
      </div>
    </div>

    <div v-if="!projects && error" class="card">
      <EmptyState icon="alert" title="Không tải được danh sách project">
        {{ error }}
        <template #actions>
          <BaseButton @click="poll.refresh()">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Thử lại
          </BaseButton>
        </template>
      </EmptyState>
    </div>

    <!-- No project yet: explain the flow -->
    <section v-else-if="projects && projects.length === 0" class="card intro" aria-labelledby="intro-title">
      <AppIcon name="box" :size="28" />
      <h2 id="intro-title" class="empty-title">Chưa có project Go</h2>
      <p class="empty-desc">Đưa một ứng dụng Go lên VPS chỉ với ba bước:</p>
      <ol class="steps">
        <li>
          <span class="step-num" aria-hidden="true">1</span>
          <span>
            <strong>Đưa file lên máy chủ</strong> — mở trang <RouterLink :to="{ name: 'files' }">File</RouterLink>, tạo
            thư mục <code>/www/wwwroot/&lt;tên&gt;</code> rồi tải lên chương trình (build bằng
            <code>GOOS=linux go build</code>) cùng các tệp đi kèm.
          </span>
        </li>
        <li>
          <span class="step-num" aria-hidden="true">2</span>
          <span><strong>Tạo project và chọn file chạy</strong> — đặt tên, chọn chương trình vừa tải lên và port.</span>
        </li>
        <li>
          <span class="step-num" aria-hidden="true">3</span>
          <span>
            <strong>Panel lo phần còn lại</strong> — chương trình chạy bằng user hệ thống riêng và tự khởi động lại khi
            gặp lỗi hoặc khi VPS khởi động lại.
          </span>
        </li>
      </ol>
      <div class="empty-actions">
        <BaseButton variant="primary" @click="creating = true">
          <template #icon><AppIcon name="plus" :size="14" /></template>
          Tạo project
        </BaseButton>
      </div>
    </section>

    <section v-else class="card" aria-label="Danh sách project">
      <div class="table-wrap">
        <!-- explicit roles: below 760px the rows are laid out as cards (display: grid) -->
        <table class="table ptable" role="table">
          <thead role="rowgroup">
            <tr role="row">
              <th role="columnheader" scope="col">Project</th>
              <th role="columnheader" scope="col">Trạng thái</th>
              <th role="columnheader" scope="col">Port</th>
              <th role="columnheader" scope="col">RAM</th>
              <th role="columnheader" scope="col">Thời gian chạy</th>
              <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
            </tr>
          </thead>
          <tbody role="rowgroup">
            <template v-if="projects">
              <tr v-for="p in projects" :key="p.name" role="row">
                <td role="cell" class="is-name">
                  <RouterLink class="plink" :to="{ name: 'project-detail', params: { name: p.name } }">
                    {{ p.name }}
                  </RouterLink>
                  <span v-if="p.exec" class="cell-sub exec">{{ p.exec }}</span>
                </td>
                <td role="cell" class="is-state" data-label="Trạng thái">
                  <span class="state">
                    <ProjectStateBadge :state="p.status.state" />
                    <span v-if="stateNote(p)" class="state-sub" :class="{ 'is-danger': p.status.state === 'failed' }">
                      {{ stateNote(p) }}
                    </span>
                  </span>
                </td>
                <td role="cell" class="is-mono" data-label="Port">{{ p.port }}</td>
                <td role="cell" class="is-nowrap is-num-left" data-label="RAM">{{ memory(p) }}</td>
                <td role="cell" class="is-nowrap is-num-left" data-label="Thời gian chạy">{{ uptime(p.status, now) }}</td>
                <td role="cell" class="is-action">
                  <div class="row-actions">
                    <ProjectActions :name="p.name" :state="p.status.state" compact @done="onStatus(p.name, $event)" />
                    <RouterLink
                      class="btn btn-secondary btn-sm"
                      :to="{ name: 'project-detail', params: { name: p.name } }"
                      :aria-label="`Quản lý ${p.name}`"
                    >
                      <AppIcon name="settings" :size="14" />
                      <span class="btn-label">Quản lý</span>
                    </RouterLink>
                  </div>
                </td>
              </tr>
            </template>
            <SkeletonRows v-else :cols="6" :rows="3" />
          </tbody>
        </table>
      </div>
    </section>

    <ProjectCreateDialog
      v-if="projectDefaults"
      :open="creating"
      :defaults="projectDefaults"
      @close="creating = false"
      @created="onCreated"
    />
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

/* empty state with the three steps */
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

.plink {
  font-weight: 600;
  color: var(--text);
  text-decoration: none;
  border-radius: 2px;
}
.plink:hover {
  color: var(--accent);
}
.exec {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}
/* the state with a line under it, like a website's certificate */
.state {
  display: inline-grid;
  justify-items: start;
  gap: 3px;
  min-width: 0;
}
.state-sub {
  max-width: 36ch;
  font-size: var(--fs-xs);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}
.state-sub.is-danger {
  color: var(--danger);
}
.row-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
}
/* the start/stop/restart icons as tall as the "Quản lý" button next to them */
.ptable :deep(.act) {
  width: 28px;
  height: 28px;
}

/* Narrow content column: every project becomes a card instead of a wide row.
   :deep() so the skeleton rows (a child component) fold the same way. */
@container page (max-width: 760px) {
  .ptable,
  .ptable tbody,
  .ptable :deep(td) {
    display: block;
  }
  .ptable thead {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
  }
  .ptable tbody :deep(tr) {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 10px 12px;
    padding: 14px 16px;
    border-bottom: 1px solid var(--border);
  }
  .ptable tbody :deep(tr:last-child) {
    border-bottom: 0;
  }
  .ptable tbody tr:not(.skeleton-row):hover td {
    background: transparent;
  }
  .ptable :deep(td),
  .ptable :deep(td:first-child),
  .ptable :deep(td:last-child) {
    width: auto;
    padding: 0;
    border: 0;
    text-align: left;
  }
  .ptable td[data-label]::before {
    content: attr(data-label);
    display: block;
    font-family: var(--font-sans);
    font-size: var(--fs-xs);
    color: var(--text-2);
  }
  .ptable .is-name {
    grid-column: 1 / -1;
    font-size: var(--fs-md);
  }
  .ptable td[data-label].is-state::before {
    margin-bottom: 3px;
  }
  .ptable .is-action {
    grid-column: 1 / -1;
  }
  .row-actions {
    flex-wrap: wrap;
    justify-content: flex-start;
  }
}
</style>
