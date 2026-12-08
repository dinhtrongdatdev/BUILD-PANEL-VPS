<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isAbort, isHandled } from '../../api/http'
import type { LogEntry } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import { dateTime } from '../../utils/format'

// The apt output of an operating system upgrade. While `live` it asks for the
// lines after the previous answer's cursor every 2 s and keeps the view at its
// end unless the user scrolled up. The upgrade runs outside the panel, and a
// library update may restart the panel itself: a failed request only flags
// the view and is tried again. When `live` turns off it reads once more for
// the last lines, then stops.
const props = defineProps<{ live: boolean }>()

const POLL_MS = 2000
const LINES = 500
/** a full page back means there is probably more: ask again at once, at most this often */
const CATCH_UP = 5
const MAX_LINES = 5000
const STICK_PX = 24
/** a restarting panel may accept the connection and never answer */
const REQUEST_MS = 10_000
/** terminal colour/cursor sequences (ESC [ … letter) */
const ANSI = /\u001b\[[0-9;?]*[ -/]*[@-~]/g

interface Line {
  id: number
  text: string
  when: string
  tone: '' | 'is-err' | 'is-warn'
}

const lines = shallowRef<Line[]>([])
const loaded = ref(false)
/** the first read failed (shown only when not live: live keeps trying) */
const error = ref('')
const stale = ref(false)
const pinned = ref(true)
const box = ref<HTMLElement | null>(null)

let seq = 0
let cursor = ''
let timer: number | undefined
let controller: AbortController | null = null
let alive = true
let busy = false
/** `live` changed while a request was out: read again right after it */
let again = false

function toLine(e: LogEntry): Line {
  return {
    id: ++seq,
    // apt draws progress with carriage returns: keep what the terminal would show last
    text: (e.message || '').replace(ANSI, '').split('\r').pop() ?? '',
    when: e.time > 0 ? dateTime(Math.floor(e.time / 1000)) : '',
    tone: e.priority <= 3 ? 'is-err' : e.priority === 4 ? 'is-warn' : '',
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

async function pull(): Promise<void> {
  window.clearTimeout(timer)
  if (busy) {
    again = true
    return
  }
  busy = true
  const ctl = new AbortController()
  controller = ctl
  const cut = window.setTimeout(() => ctl.abort(), REQUEST_MS)
  try {
    for (let round = 0; round < CATCH_UP; round++) {
      const after = cursor
      const r = await api.systemUpgradeLog({ lines: LINES, after: after || undefined }, { signal: ctl.signal })
      if (!alive) return
      // an empty cursor means "nothing new": keep the one we have
      if (r.cursor) cursor = r.cursor
      // without a cursor the answer is the whole tail, not an increment
      show(r.entries, !after)
      loaded.value = true
      error.value = ''
      stale.value = false
      if (!after || r.entries.length < LINES) break
    }
  } catch (e) {
    if (!alive) return
    // signed out, or the entrance gate closed: the app has taken over
    if (!isAbort(e) && isHandled(e)) return
    if (loaded.value || props.live) stale.value = true
    else error.value = isAbort(e) ? 'Panel không trả lời.' : errorMessage(e)
  } finally {
    window.clearTimeout(cut)
    busy = false
  }
  if (!alive) return
  if (again) {
    again = false
    void pull()
  } else if (props.live) {
    timer = window.setTimeout(() => void pull(), POLL_MS)
  }
}

function retry(): void {
  error.value = ''
  void pull()
}

function onScroll(): void {
  const el = box.value
  if (el) pinned.value = el.scrollHeight - el.scrollTop - el.clientHeight <= STICK_PX
}

// on → follow again; off → one last read for the final lines
watch(
  () => props.live,
  () => void pull(),
)

onMounted(() => void pull())
onBeforeUnmount(() => {
  alive = false
  window.clearTimeout(timer)
  controller?.abort()
})
</script>

<template>
  <div class="ulog">
    <div class="ulog-wrap">
      <div
        ref="box"
        class="ulog-box"
        tabindex="0"
        role="log"
        aria-live="off"
        aria-label="Nhật ký cập nhật hệ điều hành"
        :aria-busy="!loaded"
        @scroll.passive="onScroll"
      >
        <p v-if="!loaded && error" class="ulog-empty">
          Không tải được nhật ký: {{ error }}
          <button type="button" class="link" @click="retry">Thử lại</button>
        </p>
        <p v-else-if="!loaded || !lines.length" class="ulog-empty">
          {{ live || !loaded ? 'Đang chờ dòng nhật ký đầu tiên…' : 'Không có dòng nhật ký nào.' }}
        </p>
        <template v-else>
          <!-- prettier-ignore -->
          <div v-for="l in lines" :key="l.id" class="ulog-line" :class="l.tone" :title="l.when || undefined">{{ l.text }}</div>
        </template>
      </div>
      <button v-if="loaded && !pinned" type="button" class="ulog-jump" @click="scrollToEnd">
        <AppIcon name="arrow-down" :size="14" />
        Tới dòng mới nhất
      </button>
    </div>
    <p v-if="stale && live" class="ulog-stale" role="status">
      Mất kết nối với panel, đang thử lại… Việc cập nhật vẫn tiếp tục trên máy chủ.
    </p>
  </div>
</template>

<style scoped>
.ulog {
  display: grid;
  gap: 8px;
  min-width: 0;
}
.ulog-wrap {
  position: relative;
  min-width: 0;
}
.ulog-box {
  height: min(50vh, 380px);
  min-height: 200px;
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
.ulog-box:focus-visible {
  outline-offset: -2px;
}
.ulog-line {
  min-height: 1.55em;
  padding: 0 14px;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.ulog-line.is-err {
  color: var(--danger);
}
.ulog-line.is-warn {
  color: var(--warn);
}
.ulog-empty {
  padding: 24px 14px;
  font-family: var(--font-sans);
  font-size: var(--fs-sm);
  color: var(--text-2);
  text-align: center;
}
.ulog-empty .link {
  margin-left: 4px;
}
.ulog-jump {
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
.ulog-jump:hover {
  background: var(--surface-3);
}
.ulog-stale {
  font-size: var(--fs-sm);
  color: var(--warn);
}
</style>
