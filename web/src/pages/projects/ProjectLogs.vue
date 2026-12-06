<script setup lang="ts">
import { computed, nextTick, ref, shallowRef, useId } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { LogEntry } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { usePolling } from '../../composables/usePolling'
import { clockMs, dateTime, num } from '../../utils/format'

// "Nhật ký": the journal of the project's service. Loads the last lines, then
// follows with the cursor of the previous answer while "Theo dõi trực tiếp"
// is on (usePolling already pauses while the tab is hidden).
const props = defineProps<{ name: string }>()

const PAGE = 200
const MAX_LINES = 2000
const POLL_MS = 2000
/** when an answer is a full page there is probably more: ask again at once, at most this often */
const CATCH_UP = 5
/** how close to the end still counts as "at the bottom" */
const STICK_PX = 24

interface Line {
  id: number
  clock: string
  /** full date and time, as the tooltip of the clock */
  when: string
  tone: '' | 'is-err' | 'is-warn'
  system: boolean
  message: string
  /** lower-cased once, for the filter */
  haystack: string
}

/** terminal colour/cursor sequences (ESC [ … letter) */
const ANSI = /\u001b\[[0-9;?]*[ -/]*[@-~]/g

const lines = shallowRef<Line[]>([])
const loaded = ref(false)
const error = ref('')
const stale = ref(false)
const follow = ref(true)
const filter = ref('')
/** the view is at its end, so new lines keep it there */
const pinned = ref(true)
const box = ref<HTMLElement | null>(null)
const filterId = useId()

let seq = 0
let cursor = ''

function toLine(e: LogEntry): Line {
  // Colour codes meant for a terminal would only show up as noise here.
  const message = e.message.replace(ANSI, '')
  return {
    id: ++seq,
    clock: clockMs(e.time),
    when: dateTime(Math.floor(e.time / 1000)),
    tone: e.priority <= 3 ? 'is-err' : e.priority === 4 ? 'is-warn' : '',
    system: e.system,
    message,
    haystack: message.toLowerCase(),
  }
}

async function scrollToEnd(): Promise<void> {
  await nextTick()
  const el = box.value
  if (el) el.scrollTop = el.scrollHeight
  pinned.value = true
}

function show(entries: LogEntry[], replace: boolean): void {
  if (!entries.length && !replace) return
  let next = replace ? entries.map(toLine) : lines.value.concat(entries.map(toLine))
  if (next.length > MAX_LINES) next = next.slice(next.length - MAX_LINES)
  lines.value = next
  if (pinned.value) void scrollToEnd()
}

const poll = usePolling(async (signal) => {
  if (loaded.value && !follow.value) return
  try {
    for (let round = 0; round < CATCH_UP; round++) {
      const after = cursor
      const r = await api.projectLogs(props.name, { lines: PAGE, after: after || undefined }, { signal })
      // An empty cursor means "nothing new": keep the one we have.
      if (r.cursor) cursor = r.cursor
      // Without a cursor the answer is the whole tail again, not an increment.
      show(r.entries, !after)
      loaded.value = true
      error.value = ''
      stale.value = false
      if (!after || r.entries.length < PAGE) break
    }
  } catch (e) {
    if (isHandled(e)) return
    if (loaded.value) stale.value = true
    else error.value = errorMessage(e)
  }
}, POLL_MS)

function onFollowChange(): void {
  if (follow.value) poll.refresh()
}

function onScroll(): void {
  const el = box.value
  if (el) pinned.value = el.scrollHeight - el.scrollTop - el.clientHeight <= STICK_PX
}

/** Empties the view only: the cursor stays, so just newer lines arrive. */
function clear(): void {
  lines.value = []
  pinned.value = true
}

const needle = computed(() => filter.value.trim().toLowerCase())
const visible = computed(() => {
  const q = needle.value
  return q ? lines.value.filter((l) => l.haystack.includes(q)) : lines.value
})

const summary = computed(() => {
  const all = lines.value.length
  const base = needle.value ? `${num(visible.value.length)} / ${num(all)} dòng khớp` : `${num(all)} dòng`
  return all >= MAX_LINES ? `${base} (chỉ giữ ${num(MAX_LINES)} dòng mới nhất)` : base
})
</script>

<template>
  <BaseCard title="Nhật ký" subtitle="Đầu ra của ứng dụng và các sự kiện của dịch vụ" flush>
    <div class="toolbar">
      <div class="search" role="search">
        <AppIcon name="search" />
        <label class="sr-only" :for="filterId">Lọc các dòng nhật ký đang hiển thị</label>
        <input
          :id="filterId"
          v-model="filter"
          class="input"
          type="search"
          placeholder="Lọc theo nội dung…"
          autocomplete="off"
          spellcheck="false"
        />
      </div>
      <div class="log-tools">
        <label class="check">
          <input v-model="follow" type="checkbox" @change="onFollowChange" />
          <span>Theo dõi trực tiếp</span>
        </label>
        <BaseButton :disabled="lines.length === 0" @click="clear">
          <template #icon><AppIcon name="trash" :size="14" /></template>
          Xóa màn hình
        </BaseButton>
      </div>
    </div>

    <EmptyState v-if="!loaded && error" icon="alert" title="Không tải được nhật ký">
      {{ error }}
      <template #actions><BaseButton @click="poll.refresh()">Thử lại</BaseButton></template>
    </EmptyState>

    <div v-else class="log-wrap">
      <div
        ref="box"
        class="log"
        tabindex="0"
        role="log"
        aria-live="off"
        :aria-label="`Nhật ký của ${name}`"
        :aria-busy="!loaded"
        @scroll.passive="onScroll"
      >
        <div v-if="!loaded" class="log-skeleton" aria-hidden="true">
          <SkeletonBlock v-for="i in 8" :key="i" :width="`${88 - ((i * 23) % 50)}%`" height="12px" />
        </div>
        <p v-else-if="visible.length === 0" class="log-empty">
          {{
            needle
              ? `Không có dòng nào khớp “${filter.trim()}”.`
              : follow
                ? 'Chưa có dòng nhật ký nào. Dòng mới sẽ hiện ở đây ngay khi ứng dụng ghi ra.'
                : 'Chưa có dòng nhật ký nào. Bật “Theo dõi trực tiếp” để nhận dòng mới.'
          }}
        </p>
        <template v-else>
          <div v-for="l in visible" :key="l.id" class="log-line" :class="[l.tone, { 'is-system': l.system }]">
            <time class="log-time" :title="l.when">{{ l.clock }}</time>
            <span v-if="l.system" class="log-tag">systemd</span>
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
      <span>{{ loaded ? summary : 'Đang tải…' }}</span>
      <span v-if="stale" class="log-state is-stale" role="status">Mất kết nối, đang thử lại…</span>
      <span v-else-if="loaded" class="log-state">
        <span class="log-dot" :class="{ 'is-live': follow }" aria-hidden="true" />
        {{ follow ? 'Đang theo dõi' : 'Đã tạm dừng' }}
      </span>
    </div>
  </BaseCard>
</template>

<style scoped>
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
  height: min(60vh, 520px);
  min-height: 240px;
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
  padding: 0 16px;
}
.log-line:hover {
  background: var(--surface-3);
}
.log-time {
  flex: none;
  color: var(--text-3);
  font-variant-numeric: tabular-nums;
}
.log-msg {
  min-width: 0;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.log-line.is-err .log-msg {
  color: var(--danger);
}
.log-line.is-warn .log-msg {
  color: var(--warn);
}
/* lifecycle events written by systemd, not by the application */
.log-line.is-system .log-msg {
  font-style: italic;
}
.log-line.is-system:not(.is-err):not(.is-warn) .log-msg {
  color: var(--text-2);
}
.log-tag {
  flex: none;
  padding: 0 6px;
  border: 1px solid var(--border-strong);
  border-radius: 999px;
  font-family: var(--font-sans);
  font-size: 0.6875rem;
  font-weight: 600;
  line-height: 1.5;
  color: var(--text-2);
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

@container page (max-width: 520px) {
  .log-line {
    flex-wrap: wrap;
    gap: 0 8px;
    padding: 2px 12px;
  }
  .log-msg {
    flex-basis: 100%;
  }
}
</style>
