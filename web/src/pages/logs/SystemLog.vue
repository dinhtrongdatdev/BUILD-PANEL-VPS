<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { LogUnit, SystemLogEntry, SystemLogSource } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { downloadText } from '../../utils/clipboard'
import { clock, dateTime, num, shortDate } from '../../utils/format'
import { useLogTail } from './useLogTail'

// "Hệ thống": the system journal of the VPS, filtered on the server (source,
// service, level, text), newest at the bottom, followed live like the logs of
// a project.

const SOURCES: { id: SystemLogSource; label: string }[] = [
  { id: 'all', label: 'Toàn hệ thống' },
  { id: 'kernel', label: 'Kernel' },
  { id: 'auth', label: 'Đăng nhập & quyền (SSH, sudo, su)' },
  { id: 'unit', label: 'Theo dịch vụ' },
]

const PRIORITIES: { value: string; label: string }[] = [
  { value: '', label: 'Tất cả' },
  { value: '3', label: 'Lỗi trở lên' },
  { value: '4', label: 'Cảnh báo trở lên' },
  { value: '5', label: 'Thông báo trở lên' },
]

const LINE_CHOICES = [100, 200, 500, 1000, 2000]
const GROUP_ORDER = ['Panel', 'Ứng dụng', 'Project', 'Hệ thống']
const MAX_LINES = 2000
const DEBOUNCE_MS = 400
const Q_MAX = 100
/** how close to the end still counts as "at the bottom" */
const STICK_PX = 24
/** terminal colour/cursor sequences (ESC [ … letter) */
const ANSI = /\u001b\[[0-9;?]*[ -/]*[@-~]/g

type Tone = 'crit' | 'err' | 'warn' | 'info' | 'debug'

interface Line {
  id: number
  /** "08/12 14:03:07" */
  stamp: string
  /** full date and time with milliseconds, as the tooltip */
  when: string
  tone: Tone
  level: string
  /** "sshd[812]" */
  who: string
  unit: string
  message: string
}

function levelOf(p: number): { tone: Tone; label: string } {
  if (p <= 2) return { tone: 'crit', label: 'Nghiêm trọng' }
  if (p === 3) return { tone: 'err', label: 'Lỗi' }
  if (p === 4) return { tone: 'warn', label: 'Cảnh báo' }
  if (p <= 6) return { tone: 'info', label: 'Thông tin' }
  return { tone: 'debug', label: 'Debug' }
}

function toLine(e: SystemLogEntry, id: number): Line {
  const sec = Math.floor(e.time / 1000)
  const ms = String(e.time % 1000).padStart(3, '0')
  const { tone, label } = levelOf(e.priority)
  const name = e.ident || e.unit || '?'
  return {
    id,
    stamp: e.time > 0 ? `${shortDate(sec)} ${clock(sec, true)}` : '',
    when: e.time > 0 ? `${dateTime(sec)}.${ms}` : '',
    tone,
    level: label,
    who: e.pid > 0 ? `${name}[${e.pid}]` : name,
    unit: e.unit,
    message: (e.message || '').replace(ANSI, ''),
  }
}

// ---- filters ----

const source = ref<SystemLogSource>('all')
const unit = ref('')
const priority = ref('')
const lineCount = ref(200)
const query = ref('')
/** the text the lines on screen were searched with */
const applied = ref('')
const ids = { source: useId(), unit: useId(), priority: useId(), lines: useId(), q: useId() }

const units = shallowRef<LogUnit[]>([])
const unitsLoaded = ref(false)
const unitsError = ref('')

const groups = computed(() => {
  const by = new Map<string, LogUnit[]>()
  for (const u of units.value) {
    const g = u.group || 'Khác'
    if (!by.has(g)) by.set(g, [])
    by.get(g)!.push(u)
  }
  const rank = (g: string): number => {
    const i = GROUP_ORDER.indexOf(g)
    return i < 0 ? GROUP_ORDER.length : i
  }
  return [...by.entries()].sort((a, b) => rank(a[0]) - rank(b[0])).map(([name, list]) => ({ name, units: list }))
})

/** a service is picked when the source asks for one */
const ready = computed(() => source.value !== 'unit' || !!unit.value)

async function loadUnits(): Promise<void> {
  try {
    units.value = await api.logUnits()
    unitsError.value = ''
    if (unit.value && !units.value.some((u) => u.name === unit.value)) unit.value = ''
    if (!unit.value && source.value === 'unit') unit.value = units.value[0]?.name ?? ''
  } catch (e) {
    if (!isHandled(e)) unitsError.value = errorMessage(e)
  } finally {
    unitsLoaded.value = true
  }
}

watch(source, (s) => {
  if (s === 'unit' && !unit.value) unit.value = units.value[0]?.name ?? ''
})

// ---- the log ----

const tail = useLogTail<SystemLogEntry, Line>({
  load: async ({ lines, after }, signal) => {
    if (!ready.value) return { entries: [], cursor: '' }
    return api.systemLogs(
      { source: source.value, unit: unit.value, priority: priority.value, q: applied.value, lines, after },
      { signal },
    )
  },
  initial: () => lineCount.value,
  toLine,
  max: MAX_LINES,
})
const { lines, loaded, error, stale, follow } = tail

const filterKey = computed(() =>
  [source.value, source.value === 'unit' ? unit.value : '', priority.value, lineCount.value, applied.value].join('\u0000'),
)
watch(filterKey, () => tail.restart())

let debounce: number | undefined

function search(): void {
  window.clearTimeout(debounce)
  applied.value = query.value.trim()
}

watch(query, () => {
  window.clearTimeout(debounce)
  debounce = window.setTimeout(search, DEBOUNCE_MS)
})

onMounted(loadUnits)
onBeforeUnmount(() => window.clearTimeout(debounce))

function onFollowChange(): void {
  if (follow.value) tail.refresh()
}

// ---- scrolling: new lines keep the view at its end while it is there ----

const box = ref<HTMLElement | null>(null)
const pinned = ref(true)

async function scrollToEnd(): Promise<void> {
  await nextTick()
  const el = box.value
  if (el) el.scrollTop = el.scrollHeight
  pinned.value = true
}

tail.onAppend(() => {
  if (pinned.value) void scrollToEnd()
})

watch(filterKey, () => {
  pinned.value = true
})

function onScroll(): void {
  const el = box.value
  if (el) pinned.value = el.scrollHeight - el.scrollTop - el.clientHeight <= STICK_PX
}

function clear(): void {
  tail.clear()
  pinned.value = true
}

const summary = computed(() => {
  const n = lines.value.length
  const base = `${num(n)} dòng`
  return n >= MAX_LINES ? `${base} (chỉ giữ ${num(MAX_LINES)} dòng mới nhất)` : base
})

const emptyText = computed(() => {
  if (applied.value) return `Không có dòng nào khớp “${applied.value}”.`
  return follow.value
    ? 'Không có dòng nhật ký nào. Dòng mới sẽ hiện ở đây ngay khi được ghi ra.'
    : 'Không có dòng nhật ký nào. Bật “Theo dõi trực tiếp” để nhận dòng mới.'
})

function download(): void {
  const text = lines.value
    .map((l) => `${l.when || '-'}  ${l.level.padEnd(12)}  ${l.who}${l.unit ? ` (${l.unit})` : ''}: ${l.message}`)
    .join('\n')
  const d = new Date()
  const p2 = (n: number): string => String(n).padStart(2, '0')
  const stamp = `${d.getFullYear()}${p2(d.getMonth() + 1)}${p2(d.getDate())}-${p2(d.getHours())}${p2(d.getMinutes())}${p2(d.getSeconds())}`
  const what = source.value === 'unit' ? unit.value.replace(/[^A-Za-z0-9@._-]/g, '_') : source.value
  downloadText(`nhat-ky-he-thong-${what}-${stamp}.txt`, `${text}\n`)
}
</script>

<template>
  <section class="card" aria-label="Nhật ký hệ thống">
    <div class="toolbar filters">
      <div class="field f-source">
        <label class="field-label" :for="ids.source">Nguồn</label>
        <select :id="ids.source" v-model="source" class="input">
          <option v-for="s in SOURCES" :key="s.id" :value="s.id">{{ s.label }}</option>
        </select>
      </div>
      <div v-if="source === 'unit'" class="field f-unit">
        <label class="field-label" :for="ids.unit">Dịch vụ</label>
        <select :id="ids.unit" v-model="unit" class="input" :disabled="units.length === 0">
          <option v-if="units.length === 0" value="" disabled>
            {{ unitsError ? 'Không tải được danh sách' : unitsLoaded ? 'Không có dịch vụ nào' : 'Đang tải…' }}
          </option>
          <optgroup v-for="g in groups" :key="g.name" :label="g.name">
            <option v-for="u in g.units" :key="u.name" :value="u.name">{{ u.label }} · {{ u.name }}</option>
          </optgroup>
        </select>
      </div>
      <div class="field f-small">
        <label class="field-label" :for="ids.priority">Mức độ</label>
        <select :id="ids.priority" v-model="priority" class="input">
          <option v-for="p in PRIORITIES" :key="p.value" :value="p.value">{{ p.label }}</option>
        </select>
      </div>
      <div class="field f-small">
        <label class="field-label" :for="ids.lines">Số dòng gần nhất</label>
        <select :id="ids.lines" v-model.number="lineCount" class="input">
          <option v-for="n in LINE_CHOICES" :key="n" :value="n">{{ num(n) }} dòng</option>
        </select>
      </div>
    </div>

    <div class="toolbar">
      <form class="search" role="search" @submit.prevent="search">
        <AppIcon name="search" />
        <label class="sr-only" :for="ids.q">Tìm trong nhật ký hệ thống</label>
        <input
          :id="ids.q"
          v-model="query"
          class="input"
          type="search"
          :maxlength="Q_MAX"
          placeholder="Tìm theo nội dung…"
          title="Tìm chính xác cụm chữ, không phân biệt hoa thường"
          autocomplete="off"
          spellcheck="false"
        />
      </form>
      <div class="log-tools">
        <label class="check">
          <input v-model="follow" type="checkbox" @change="onFollowChange" />
          <span>Theo dõi trực tiếp</span>
        </label>
        <BaseButton :disabled="lines.length === 0" @click="download">
          <template #icon><AppIcon name="download" :size="14" /></template>
          Tải về .txt
        </BaseButton>
        <BaseButton :disabled="lines.length === 0" @click="clear">
          <template #icon><AppIcon name="trash" :size="14" /></template>
          Xóa màn hình
        </BaseButton>
      </div>
    </div>

    <p v-if="source === 'unit' && unitsError" class="toolbar-note units-error" role="alert">
      Không tải được danh sách dịch vụ: {{ unitsError }}
      <button type="button" class="link" @click="loadUnits">Thử lại</button>
    </p>

    <EmptyState v-if="!ready" icon="logs" title="Chọn một dịch vụ">
      Chọn dịch vụ ở ô “Dịch vụ” để xem nhật ký của nó.
    </EmptyState>

    <EmptyState v-else-if="!loaded && error" icon="alert" title="Không tải được nhật ký hệ thống">
      {{ error }}
      <template #actions><BaseButton @click="tail.restart()">Thử lại</BaseButton></template>
    </EmptyState>

    <div v-else class="log-wrap">
      <div
        ref="box"
        class="log"
        tabindex="0"
        role="log"
        aria-live="off"
        aria-label="Nhật ký hệ thống"
        :aria-busy="!loaded"
        @scroll.passive="onScroll"
      >
        <div v-if="!loaded" class="log-skeleton" aria-hidden="true">
          <SkeletonBlock v-for="i in 10" :key="i" :width="`${88 - ((i * 23) % 50)}%`" height="12px" />
        </div>
        <p v-else-if="lines.length === 0" class="log-empty">{{ emptyText }}</p>
        <template v-else>
          <div v-for="l in lines" :key="l.id" class="log-line" :class="`is-${l.tone}`">
            <time v-if="l.stamp" class="log-time" :title="l.when">{{ l.stamp }}</time>
            <span class="log-level">{{ l.level }}</span>
            <span class="log-who" :title="l.unit || undefined">{{ l.who }}</span>
            <span class="log-msg">{{ l.message }}</span>
          </div>
        </template>
      </div>
      <button v-if="loaded && !pinned" type="button" class="log-jump" @click="scrollToEnd">
        <AppIcon name="arrow-down" :size="14" />
        Tới dòng mới nhất
      </button>
    </div>

    <div class="table-foot">
      <span>{{ loaded && ready ? summary : !ready || error ? '–' : 'Đang tải…' }}</span>
      <span v-if="stale" class="log-state is-stale" role="status">Mất kết nối, đang thử lại…</span>
      <span v-else-if="loaded" class="log-state">
        <span class="log-dot" :class="{ 'is-live': follow }" aria-hidden="true" />
        {{ follow ? 'Đang theo dõi' : 'Đã tạm dừng' }}
      </span>
    </div>
  </section>
</template>

<style scoped>
.filters {
  justify-content: flex-start;
  align-items: flex-end;
}
.filters .field {
  flex: 1 1 170px;
  max-width: 240px;
}
.filters .f-source {
  flex-basis: 220px;
  max-width: 280px;
}
.filters .f-unit {
  flex: 2 1 240px;
  max-width: 380px;
}
/* level and line count fit side by side on a phone */
.filters .f-small {
  flex-basis: 130px;
}
.units-error {
  font-size: var(--fs-sm);
  color: var(--danger);
}
.log-tools {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 14px;
}
.check {
  font-size: var(--fs-sm);
}

.log-wrap {
  position: relative;
}
.log {
  height: min(64vh, 600px);
  min-height: 260px;
  padding: 10px 0;
  overflow: auto;
  overscroll-behavior: contain;
  background: var(--surface-2);
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  line-height: 1.55;
  font-variant-ligatures: none;
  tab-size: 4;
}
.log:focus-visible {
  outline-offset: -2px;
}
.log-skeleton {
  display: grid;
  gap: 9px;
  padding: 4px 16px;
}
.log-empty {
  padding: 28px 16px;
  font-family: var(--font-sans);
  font-size: var(--fs-sm);
  color: var(--text-2);
  text-align: center;
}

.log-line {
  display: flex;
  align-items: baseline;
  gap: 10px;
  padding: 1px 16px;
}
.log-line:hover {
  background: var(--surface-3);
}
.log-time {
  flex: none;
  color: var(--text-3);
  font-variant-numeric: tabular-nums;
}
/* the level as a small pill of fixed width, so the columns line up */
.log-level {
  flex: none;
  min-width: 7.6em;
  padding: 0 6px;
  border: 1px solid var(--border-strong);
  border-radius: 999px;
  font-family: var(--font-sans);
  font-size: 0.6875rem;
  font-weight: 600;
  line-height: 1.5;
  text-align: center;
  color: var(--text-2);
}
.log-who {
  flex: none;
  max-width: 22ch;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--accent);
}
.log-msg {
  min-width: 0;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.is-crit .log-level {
  border-color: var(--danger-solid);
  background: var(--danger-solid);
  color: #fff;
}
.is-crit .log-msg {
  color: var(--danger);
  font-weight: 600;
}
.is-err .log-level {
  border-color: var(--danger-border);
  background: var(--danger-soft);
  color: var(--danger);
}
.is-err .log-msg {
  color: var(--danger);
}
.is-warn .log-level {
  border-color: var(--warn-border);
  background: var(--warn-soft);
  color: var(--warn);
}
.is-warn .log-msg {
  color: var(--warn);
}
.is-debug .log-level,
.is-debug .log-msg {
  color: var(--text-3);
}

.log-jump {
  position: absolute;
  right: 18px;
  bottom: 12px;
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
.log-jump:hover {
  background: var(--surface-3);
}

.log-state {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.log-state.is-stale {
  color: var(--warn);
}
.log-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--border-strong);
}
.log-dot.is-live {
  background: var(--ok-solid);
}

@container page (max-width: 640px) {
  .log-line {
    flex-wrap: wrap;
    gap: 0 8px;
    padding: 3px 12px;
  }
  .log-msg {
    flex-basis: 100%;
  }
  .filters .field {
    max-width: none;
  }
}
</style>
