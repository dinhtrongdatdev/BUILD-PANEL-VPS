<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Task, TaskRun, TaskRunLog } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { dateTime, duration } from '../../utils/format'
import { runState, triggerLabel } from './shared'

// The last runs of a task and the output of the one picked. While a run is
// going both refresh every two seconds.
const props = defineProps<{ open: boolean; task: Task | null; focusRun?: number }>()
const emit = defineEmits<{ close: [] }>()

const runs = shallowRef<TaskRun[] | null>(null)
const picked = ref(0)
const log = shallowRef<TaskRunLog | null>(null)
const error = ref('')
const logEl = ref<HTMLElement | null>(null)
let timer: ReturnType<typeof setTimeout> | undefined
let ctl: AbortController | null = null

const anyRunning = computed(() => runs.value?.some((r) => r.state === 'running') ?? false)

async function load(): Promise<void> {
  const t = props.task
  if (!t) return
  ctl?.abort()
  const mine = (ctl = new AbortController())
  try {
    const d = await api.task(t.id, { signal: mine.signal })
    if (mine.signal.aborted) return
    runs.value = d.runs
    if (!picked.value || !d.runs.some((r) => r.id === picked.value)) picked.value = d.runs[0]?.id ?? 0
    if (picked.value) {
      const stick = atBottom()
      log.value = await api.taskRunLog(t.id, picked.value, { signal: mine.signal })
      if (stick) {
        await nextTick()
        if (logEl.value) logEl.value.scrollTop = logEl.value.scrollHeight
      }
    } else log.value = null
    error.value = ''
  } catch (e) {
    if (mine.signal.aborted || isHandled(e)) return
    error.value = errorMessage(e)
  }
  clearTimeout(timer)
  if (props.open && (anyRunning.value || log.value?.run.state === 'running')) timer = setTimeout(() => void load(), 2000)
}

function atBottom(): boolean {
  const el = logEl.value
  return !el || el.scrollHeight - el.scrollTop - el.clientHeight < 24
}

watch(
  () => props.open,
  (open) => {
    clearTimeout(timer)
    if (!open) {
      ctl?.abort()
      return
    }
    runs.value = null
    log.value = null
    error.value = ''
    picked.value = props.focusRun ?? 0
    void load()
  },
)

function pick(id: number): void {
  if (picked.value === id) return
  picked.value = id
  log.value = null
  void load()
}

onBeforeUnmount(() => {
  clearTimeout(timer)
  ctl?.abort()
})

function took(r: TaskRun): string {
  return r.finished ? duration(r.finished - r.started) : '…'
}
</script>

<template>
  <BaseModal :open="open" :title="task ? `Lịch sử chạy: ${task.name}` : 'Lịch sử chạy'" size="lg" @close="emit('close')">
    <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
    <div v-if="runs && runs.length === 0">
      <EmptyState icon="clock" title="Chưa chạy lần nào">
        Tác vụ sẽ chạy theo lịch, hoặc bấm “Chạy ngay” để thử.
      </EmptyState>
    </div>
    <div v-else class="runs">
      <ul class="run-list" aria-label="Các lần chạy">
        <template v-if="runs">
          <li v-for="r in runs" :key="r.id">
            <button
              type="button"
              class="run"
              :class="{ 'is-on': picked === r.id }"
              :aria-current="picked === r.id || undefined"
              @click="pick(r.id)"
            >
              <span class="run-top">
                <BaseBadge :tone="runState(r.state).tone">{{ runState(r.state).label }}</BaseBadge>
                <span class="run-took">{{ took(r) }}</span>
              </span>
              <span class="run-when">{{ dateTime(r.started) }}</span>
              <span class="run-trigger">{{ triggerLabel(r.trigger) }}</span>
            </button>
          </li>
        </template>
        <li v-else><SkeletonBlock height="160px" /></li>
      </ul>

      <section class="out" aria-label="Kết quả">
        <template v-if="log">
          <p v-if="log.run.error" class="out-error">{{ log.run.error }}</p>
          <pre ref="logEl" class="out-log" tabindex="0">{{ log.log || (log.run.state === 'running' ? 'Đang chạy, chưa có gì in ra…' : '(không in ra gì)') }}</pre>
        </template>
        <SkeletonBlock v-else-if="picked" height="240px" />
      </section>
    </div>

    <template #footer>
      <span v-if="anyRunning" class="live" role="status">Đang chạy, tự cập nhật…</span>
      <BaseButton @click="emit('close')">Đóng</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.runs {
  display: grid;
  grid-template-columns: 220px minmax(0, 1fr);
  gap: 12px;
  min-height: 320px;
}
@media (max-width: 640px) {
  .runs {
    grid-template-columns: minmax(0, 1fr);
  }
  .run-list {
    max-height: 180px;
  }
}
.run-list {
  display: grid;
  align-content: start;
  gap: 4px;
  max-height: 60vh;
  margin: 0;
  padding: 0;
  overflow: auto;
  list-style: none;
}
.run {
  display: grid;
  gap: 2px;
  width: 100%;
  padding: 8px 10px;
  border: 1px solid transparent;
  border-radius: var(--radius);
  background: none;
  color: var(--text);
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.run:hover {
  background: var(--surface-2);
}
.run.is-on {
  border-color: var(--accent-border);
  background: var(--accent-soft);
}
.run:focus-visible {
  outline: 2px solid var(--focus);
  outline-offset: 1px;
}
.run-top {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 6px;
}
.run-took,
.run-trigger {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.run-when {
  font-size: var(--fs-sm);
  font-variant-numeric: tabular-nums;
}
.out {
  display: grid;
  align-content: start;
  gap: 8px;
  min-width: 0;
}
.out-error {
  font-size: var(--fs-sm);
  color: var(--danger);
}
.out-log {
  max-height: 60vh;
  min-height: 240px;
  margin: 0;
  padding: 10px 12px;
  overflow: auto;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--surface-2);
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  line-height: 1.5;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.live {
  margin-right: auto;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
</style>
