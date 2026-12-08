<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { api } from '../../api'
import { ApiError, isAbort, isHandled } from '../../api/http'
import type { Job } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import { useNow } from '../../composables/useNow'
import { duration } from '../../utils/format'
import { jobInfo } from './shared'

// The log of a background job (install, backup, restore, import): asks for new
// lines every second while the job runs, keeps the view at its end unless the
// user scrolled up, and reports the final state once. `interrupted` tells
// the caller each time a poll fails (`lost`: the server no longer knows the
// job, e.g. it restarted); the panel update follows the restart from there.
const props = withDefaults(defineProps<{ job: Job; showTitle?: boolean }>(), { showTitle: true })
const emit = defineEmits<{ finished: [job: Job]; interrupted: [lost: boolean] }>()

const POLL_MS = 1000
const RETRY_MS = 2000
const MAX_LINES = 5000
const STICK_PX = 24
/** terminal colour/cursor sequences (ESC [ … letter) */
const ANSI = /\u001b\[[0-9;?]*[ -/]*[@-~]/g

interface Line {
  id: number
  text: string
}

const job = ref<Job>({ ...props.job })
const lines = shallowRef<Line[]>([])
const stale = ref(false)
/** the server no longer knows the job */
const lost = ref('')
const pinned = ref(true)
const box = ref<HTMLElement | null>(null)
const now = useNow(1000)

let seq = 0
let after = 0
let timer: number | undefined
let controller: AbortController | null = null
let alive = true
let reported = false

async function scrollToEnd(): Promise<void> {
  await nextTick()
  const el = box.value
  if (el) el.scrollTop = el.scrollHeight
  pinned.value = true
}

function append(texts: string[]): void {
  if (!texts.length) return
  let next = lines.value.concat(texts.map((t) => ({ id: ++seq, text: t.replace(ANSI, '') })))
  if (next.length > MAX_LINES) next = next.slice(next.length - MAX_LINES)
  lines.value = next
  if (pinned.value) void scrollToEnd()
}

function schedule(ms: number): void {
  window.clearTimeout(timer)
  if (alive) timer = window.setTimeout(tick, ms)
}

function finish(j: Job): void {
  if (reported) return
  reported = true
  emit('finished', j)
}

async function tick(): Promise<void> {
  controller = new AbortController()
  try {
    const r = await api.job(job.value.id, after, { signal: controller.signal })
    if (!alive) return
    after = r.next
    append(r.lines)
    if (r.job) job.value = r.job
    stale.value = false
    if (job.value.state === 'running') schedule(POLL_MS)
    else finish(job.value)
  } catch (e) {
    if (!alive || isAbort(e)) return
    if (isHandled(e)) return
    if (e instanceof ApiError && e.status === 404) {
      emit('interrupted', true)
      lost.value = 'Panel không còn thông tin về tác vụ này (có thể panel vừa khởi động lại).'
      job.value = { ...job.value, state: 'failed', error: job.value.error || lost.value }
      finish(job.value)
      return
    }
    emit('interrupted', false)
    stale.value = true
    schedule(RETRY_MS)
  }
}

function onScroll(): void {
  const el = box.value
  if (el) pinned.value = el.scrollHeight - el.scrollTop - el.clientHeight <= STICK_PX
}

onMounted(() => void tick())
onBeforeUnmount(() => {
  alive = false
  window.clearTimeout(timer)
  controller?.abort()
})

const info = computed(() => jobInfo(job.value))
const running = computed(() => job.value.state === 'running')
const elapsed = computed(() => {
  const j = job.value
  if (!j.started) return ''
  const end = j.finished || (running.value ? now.value : 0)
  return end ? duration(end - j.started) : ''
})
</script>

<template>
  <div class="job">
    <div class="job-head">
      <span v-if="showTitle" class="job-title">{{ job.title || 'Tác vụ' }}</span>
      <span class="job-meta" role="status">
        <BaseBadge :tone="info.tone">
          <span v-if="running" class="spinner job-spin" aria-hidden="true" />
          {{ info.label }}
        </BaseBadge>
        <span v-if="elapsed" class="job-time">{{ elapsed }}</span>
      </span>
    </div>

    <div class="job-wrap">
      <div
        ref="box"
        class="job-log"
        tabindex="0"
        role="log"
        aria-live="off"
        :aria-label="`Nhật ký: ${job.title || 'tác vụ'}`"
        @scroll.passive="onScroll"
      >
        <p v-if="lines.length === 0" class="job-empty">
          {{ running ? 'Đang chờ dòng nhật ký đầu tiên…' : 'Tác vụ không ghi dòng nhật ký nào.' }}
        </p>
        <div v-for="l in lines" v-else :key="l.id" class="job-line">{{ l.text }}</div>
      </div>
      <button v-if="!pinned" type="button" class="job-jump" @click="scrollToEnd">
        <AppIcon name="arrow-down" :size="14" />
        Tới dòng mới nhất
      </button>
    </div>

    <p v-if="stale && running" class="job-stale" role="status">Mất kết nối, đang thử lại…</p>
    <AlertBox v-if="job.state === 'failed'" tone="danger">
      {{ job.error || lost || 'Tác vụ không thành công. Xem nhật ký ở trên để biết lý do.' }}
    </AlertBox>
  </div>
</template>

<style scoped>
.job {
  display: grid;
  gap: 10px;
  min-width: 0;
}
.job-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 6px 12px;
}
.job-title {
  font-weight: 600;
  overflow-wrap: anywhere;
}
.job-meta {
  display: inline-flex;
  margin-left: auto;
  align-items: center;
  gap: 10px;
}
.job-spin {
  width: 10px;
  height: 10px;
  border-width: 1.5px;
}
.job-time {
  font-size: var(--fs-sm);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.job-wrap {
  position: relative;
  min-width: 0;
}
.job-log {
  height: min(46vh, 360px);
  min-height: 180px;
  padding: 10px 0;
  overflow: auto;
  overscroll-behavior: contain;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--surface-2);
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  line-height: 1.55;
  font-variant-ligatures: none;
  tab-size: 4;
}
.job-log:focus-visible {
  outline-offset: -2px;
}
.job-line {
  padding: 0 14px;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.job-empty {
  padding: 24px 14px;
  font-family: var(--font-sans);
  font-size: var(--fs-sm);
  color: var(--text-2);
  text-align: center;
}
.job-jump {
  position: absolute;
  right: 14px;
  bottom: 10px;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 5px 12px;
  border: 1px solid var(--border-strong);
  border-radius: 999px;
  background: var(--surface);
  box-shadow: var(--shadow-pop);
  font-size: var(--fs-sm);
  font-weight: 500;
}
.job-jump:hover {
  background: var(--surface-3);
}
.job-stale {
  font-size: var(--fs-sm);
  color: var(--warn);
}
</style>
