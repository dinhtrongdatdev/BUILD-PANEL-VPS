<script setup lang="ts">
import type { Task } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { dateTime, timeAgo } from '../../utils/format'
import { kindLabel, runState, taskWhat } from './shared'

// The list of tasks (cron or backups): schedule, last run, next run and the
// row's actions. The page owns the requests; this only shows and emits.
defineProps<{ tasks: Task[] | null; now: number; busy: Set<number>; label: string }>()
const emit = defineEmits<{
  toggle: [task: Task, e: Event]
  run: [task: Task]
  history: [task: Task]
  edit: [task: Task]
  remove: [task: Task]
}>()

function nextText(t: Task): string {
  if (!t.enabled) return 'Đã tắt'
  return t.next_run ? dateTime(t.next_run).slice(0, -3) : '–'
}
</script>

<template>
  <div class="table-wrap">
    <table class="table ttable" role="table" :aria-label="label">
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
                    @change="emit('toggle', t, $event)"
                  />
                  <span class="switch-track" aria-hidden="true"><span class="switch-thumb" /></span>
                </label>
                <BaseButton
                  size="sm"
                  :disabled="t.running"
                  :loading="busy.has(t.id)"
                  :aria-label="`Chạy ngay ${t.name}`"
                  @click="emit('run', t)"
                >
                  <template #icon><AppIcon name="play" :size="14" /></template>
                  <span class="btn-label">Chạy ngay</span>
                </BaseButton>
                <BaseButton
                  size="sm"
                  variant="ghost"
                  :aria-label="`Lịch sử chạy ${t.name}`"
                  title="Lịch sử chạy"
                  @click="emit('history', t)"
                >
                  <template #icon><AppIcon name="logs" :size="14" /></template>
                </BaseButton>
                <BaseButton size="sm" variant="ghost" :aria-label="`Sửa ${t.name}`" title="Sửa" @click="emit('edit', t)">
                  <template #icon><AppIcon name="edit" :size="14" /></template>
                </BaseButton>
                <BaseButton
                  size="sm"
                  variant="ghost"
                  :disabled="busy.has(t.id)"
                  :aria-label="`Xóa ${t.name}`"
                  title="Xóa"
                  @click="emit('remove', t)"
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
</template>

<style scoped>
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
