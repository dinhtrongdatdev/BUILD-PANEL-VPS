<script setup lang="ts">
import { ref, shallowRef } from 'vue'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { Task } from '../api/types'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonRows from '../components/ui/SkeletonRows.vue'
import { useNow } from '../composables/useNow'
import { usePolling } from '../composables/usePolling'
import { confirmDialog } from '../state/confirm'
import { toast, toastError } from '../state/toast'
import { dateTime, timeAgo } from '../utils/format'
import TaskDialog from './tasks/TaskDialog.vue'
import TaskRunsDialog from './tasks/TaskRunsDialog.vue'
import { kindLabel, runState, taskWhat, withRunning } from './tasks/shared'

// "Tác vụ định kỳ": cron jobs run by the panel itself.
const tasks = shallowRef<Task[] | null>(null)
const timezone = ref('')
const error = ref('')
const stale = ref(false)
const now = useNow(30_000)

/** the dialog: null closed, 'new', or the task being edited */
const editing = shallowRef<Task | 'new' | null>(null)
const history = shallowRef<Task | null>(null)
const historyRun = ref(0)
/** ids with a request in flight (toggle, run, delete) */
const busy = ref(new Set<number>())

const poll = usePolling(async (signal) => {
  try {
    const r = await api.tasks({ signal })
    tasks.value = r.tasks
    timezone.value = r.timezone
    error.value = ''
    stale.value = false
  } catch (e) {
    if (isHandled(e)) return
    if (tasks.value) stale.value = true
    else error.value = errorMessage(e)
  }
}, 5000)

function replace(t: Task): void {
  if (!tasks.value) return
  const i = tasks.value.findIndex((x) => x.id === t.id)
  tasks.value = i < 0 ? [...tasks.value, t] : tasks.value.map((x) => (x.id === t.id ? t : x))
}

async function withBusy(id: number, fn: () => Promise<void>): Promise<void> {
  if (busy.value.has(id)) return
  busy.value = new Set(busy.value).add(id)
  try {
    await fn()
  } catch (e) {
    toastError(e)
  } finally {
    const s = new Set(busy.value)
    s.delete(id)
    busy.value = s
  }
}

function onSaved(t: Task): void {
  const isNew = editing.value === 'new'
  editing.value = null
  replace(t)
  toast.success(isNew ? `Đã thêm tác vụ ${t.name}` : `Đã lưu tác vụ ${t.name}`)
}

function toggle(t: Task, e: Event): void {
  const want = (e.target as HTMLInputElement).checked
  void withBusy(t.id, async () => {
    replace(await api.toggleTask(t.id, want))
    toast.success(want ? `Đã bật ${t.name}` : `Đã tắt ${t.name}: không chạy theo lịch nữa`)
  }).finally(() => {
    // a failed request leaves the switch where the server says it is
    ;(e.target as HTMLInputElement).checked = tasks.value?.find((x) => x.id === t.id)?.enabled ?? want
  })
}

function runNow(t: Task): void {
  void withBusy(t.id, async () => {
    const run = await api.runTask(t.id)
    replace(withRunning(t))
    historyRun.value = run.id
    history.value = t
  })
}

function showHistory(t: Task): void {
  historyRun.value = 0
  history.value = t
}

async function remove(t: Task): Promise<void> {
  const ok = await confirmDialog({
    title: `Xóa tác vụ ${t.name}?`,
    message: t.running
      ? 'Tác vụ đang chạy: lần chạy này sẽ bị dừng. Lịch sử chạy cũng bị xóa.'
      : 'Tác vụ và lịch sử chạy của nó sẽ bị xóa.',
    confirmText: 'Xóa',
    danger: true,
  })
  if (!ok) return
  await withBusy(t.id, async () => {
    await api.deleteTask(t.id)
    tasks.value = tasks.value?.filter((x) => x.id !== t.id) ?? null
    toast.success(`Đã xóa tác vụ ${t.name}`)
  })
}

function nextText(t: Task): string {
  if (!t.enabled) return 'Đã tắt'
  return t.next_run ? dateTime(t.next_run).slice(0, -3) : '–'
}

function onHistoryClose(): void {
  history.value = null
  poll.refresh()
}
</script>

<template>
  <div class="page">
    <PageHeader
      title="Tác vụ định kỳ"
      description="Chạy lệnh, gọi URL hay việc có sẵn của panel theo lịch. Mỗi lần chạy được lưu lại kèm kết quả; tác vụ thất bại hiện trên trang Giám sát."
    >
      <span v-if="stale" class="stale" role="status">
        <span class="stale-dot" aria-hidden="true" />
        Mất kết nối, đang thử lại…
      </span>
      <BaseButton v-if="tasks" variant="primary" @click="editing = 'new'">
        <template #icon><AppIcon name="plus" :size="14" /></template>
        Thêm tác vụ
      </BaseButton>
    </PageHeader>

    <div v-if="!tasks && error" class="card">
      <EmptyState icon="alert" title="Không tải được danh sách tác vụ">
        {{ error }}
        <template #actions>
          <BaseButton @click="poll.refresh()">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Thử lại
          </BaseButton>
        </template>
      </EmptyState>
    </div>

    <section v-else-if="tasks && tasks.length === 0" class="card">
      <EmptyState icon="clock" title="Chưa có tác vụ định kỳ nào">
        Ví dụ: chạy <code>php artisan schedule:run</code> mỗi phút, gọi URL cron của WordPress mỗi 15 phút, khởi động lại
        một project lúc 4 giờ sáng hay xóa log cũ hơn 7 ngày.
        <template #actions>
          <BaseButton variant="primary" @click="editing = 'new'">
            <template #icon><AppIcon name="plus" :size="14" /></template>
            Thêm tác vụ
          </BaseButton>
        </template>
      </EmptyState>
    </section>

    <section v-else class="card" aria-label="Danh sách tác vụ">
      <div class="table-wrap">
        <table class="table ttable" role="table">
          <thead role="rowgroup">
            <tr role="row">
              <th role="columnheader" scope="col">Tác vụ</th>
              <th role="columnheader" scope="col">Lịch</th>
              <th role="columnheader" scope="col">Lần chạy gần nhất</th>
              <th role="columnheader" scope="col">Lần tới</th>
              <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
            </tr>
          </thead>
          <tbody role="rowgroup">
            <template v-if="tasks">
              <tr v-for="t in tasks" :key="t.id" role="row" :class="{ 'is-off': !t.enabled }">
                <td role="cell" class="is-name">
                  <span class="tname">{{ t.name }}</span>
                  <span class="cell-sub"
                    >{{ kindLabel(t.kind) }} · <span class="what" :title="taskWhat(t)">{{ taskWhat(t) }}</span></span
                  >
                </td>
                <td role="cell" class="is-sched" data-label="Lịch">{{ t.describe }}</td>
                <td role="cell" data-label="Lần chạy gần nhất">
                  <span class="last">
                    <BaseBadge :tone="runState(t.running ? 'running' : t.last_state).tone">
                      {{ runState(t.running ? 'running' : t.last_state).label }}
                    </BaseBadge>
                    <span v-if="t.last_run" class="cell-sub">{{ timeAgo(t.last_run, now) }}</span>
                  </span>
                  <span v-if="t.last_state === 'failed' && t.last_error" class="err" :title="t.last_error">{{
                    t.last_error
                  }}</span>
                </td>
                <td role="cell" class="is-nowrap" data-label="Lần tới">{{ nextText(t) }}</td>
                <td role="cell" class="is-action">
                  <div class="actions">
                    <label class="switch" :title="t.enabled ? 'Đang bật: bấm để tắt' : 'Đang tắt: bấm để bật'">
                      <input
                        type="checkbox"
                        role="switch"
                        :checked="t.enabled"
                        :disabled="busy.has(t.id)"
                        :aria-label="`Bật tác vụ ${t.name}`"
                        @change="toggle(t, $event)"
                      />
                      <span class="switch-track" aria-hidden="true"><span class="switch-thumb" /></span>
                    </label>
                    <BaseButton
                      size="sm"
                      :disabled="t.running"
                      :loading="busy.has(t.id)"
                      :aria-label="`Chạy ngay ${t.name}`"
                      @click="runNow(t)"
                    >
                      <template #icon><AppIcon name="play" :size="14" /></template>
                      <span class="btn-label">Chạy ngay</span>
                    </BaseButton>
                    <BaseButton
                      size="sm"
                      variant="ghost"
                      :aria-label="`Lịch sử chạy ${t.name}`"
                      title="Lịch sử chạy"
                      @click="showHistory(t)"
                    >
                      <template #icon><AppIcon name="logs" :size="14" /></template>
                    </BaseButton>
                    <BaseButton size="sm" variant="ghost" :aria-label="`Sửa ${t.name}`" title="Sửa" @click="editing = t">
                      <template #icon><AppIcon name="edit" :size="14" /></template>
                    </BaseButton>
                    <BaseButton
                      size="sm"
                      variant="ghost"
                      :disabled="busy.has(t.id)"
                      :aria-label="`Xóa ${t.name}`"
                      title="Xóa"
                      @click="remove(t)"
                    >
                      <template #icon><AppIcon name="trash" :size="14" /></template>
                    </BaseButton>
                  </div>
                </td>
              </tr>
            </template>
            <SkeletonRows v-else :cols="5" :rows="3" />
          </tbody>
        </table>
      </div>
      <p v-if="timezone" class="tz">Lịch đọc theo giờ máy chủ: {{ timezone }}.</p>
    </section>

    <TaskDialog
      :open="editing !== null"
      :task="editing === 'new' ? null : editing"
      @close="editing = null"
      @saved="onSaved"
    />
    <TaskRunsDialog :open="history !== null" :task="history" :focus-run="historyRun" @close="onHistoryClose" />
  </div>
</template>

<style scoped>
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
.tname {
  display: block;
  font-weight: 600;
}
.ttable .is-name {
  min-width: 200px;
  max-width: 420px;
}
.ttable .is-sched {
  min-width: 130px;
}
.what {
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
.ttable .cell-sub {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.is-off .tname,
.is-off td:not(.is-action) {
  color: var(--text-3);
}
.last {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
.last .cell-sub {
  display: inline;
}
.err {
  display: block;
  max-width: 260px;
  margin-top: 2px;
  overflow: hidden;
  font-size: var(--fs-xs);
  color: var(--danger);
  text-overflow: ellipsis;
  white-space: nowrap;
}
.actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 6px;
}
.tz {
  padding: 10px 16px;
  border-top: 1px solid var(--border);
  font-size: var(--fs-xs);
  color: var(--text-2);
}
code {
  font-size: var(--fs-xs);
}

@container page (max-width: 760px) {
  .ttable,
  .ttable tbody,
  .ttable :deep(td) {
    display: block;
  }
  .ttable thead {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
  }
  .ttable tbody :deep(tr) {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 10px 12px;
    padding: 14px 16px;
    border-bottom: 1px solid var(--border);
  }
  .ttable :deep(td),
  .ttable :deep(td:first-child),
  .ttable :deep(td:last-child) {
    width: auto;
    max-width: none;
    padding: 0;
    border: 0;
    text-align: left;
  }
  .ttable td[data-label]::before {
    content: attr(data-label);
    display: block;
    font-size: var(--fs-xs);
    color: var(--text-2);
  }
  .ttable .is-name,
  .ttable .is-action {
    grid-column: 1 / -1;
  }
  .actions {
    flex-wrap: wrap;
    justify-content: flex-start;
  }
}
</style>
