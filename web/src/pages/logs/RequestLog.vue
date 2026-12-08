<script setup lang="ts">
import { computed, onBeforeUnmount, ref, useId, watch } from 'vue'
import { api } from '../../api'
import type { RequestLogEntry } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { dateTime, num } from '../../utils/format'
import { useLogTail } from './useLogTail'

// "Request panel": the requests that reached the panel's API and changed
// something, or failed. Newest first; followed live.

const LINE_CHOICES = [100, 200, 500, 1000, 2000]
const MAX_LINES = 2000
const DEBOUNCE_MS = 400
const Q_MAX = 100

type Tone = 'neutral' | 'accent' | 'ok' | 'warn' | 'danger'

interface Row extends RequestLogEntry {
  id: number
  when: string
  tone: Tone
}

function statusTone(s: number): Tone {
  if (s >= 500) return 'danger'
  if (s >= 400) return 'warn'
  if (s >= 300) return 'accent'
  if (s >= 200) return 'ok'
  return 'neutral'
}

const lineCount = ref(200)
const query = ref('')
const applied = ref('')
const ids = { q: useId(), lines: useId() }

const tail = useLogTail<RequestLogEntry, Row>({
  load: ({ lines, after }, signal) => api.requestLogs({ q: applied.value, lines, after }, { signal }),
  initial: () => lineCount.value,
  toLine: (e, id) => ({
    ...e,
    id,
    when: e.time > 0 ? `${dateTime(Math.floor(e.time / 1000))}` : '–',
    tone: statusTone(e.status),
  }),
  max: MAX_LINES,
})
const { lines, loaded, error, stale, follow } = tail

/** newest first */
const rows = computed(() => lines.value.slice().reverse())

watch([applied, lineCount], () => tail.restart())

let debounce: number | undefined

function search(): void {
  window.clearTimeout(debounce)
  applied.value = query.value.trim()
}

watch(query, () => {
  window.clearTimeout(debounce)
  debounce = window.setTimeout(search, DEBOUNCE_MS)
})

onBeforeUnmount(() => window.clearTimeout(debounce))

function onFollowChange(): void {
  if (follow.value) tail.refresh()
}

const summary = computed(() => {
  const n = lines.value.length
  return n >= MAX_LINES ? `${num(n)} request (chỉ giữ ${num(MAX_LINES)} request mới nhất)` : `${num(n)} request`
})
</script>

<template>
  <section class="card" aria-label="Nhật ký request tới panel">
    <div class="toolbar">
      <form class="search" role="search" @submit.prevent="search">
        <AppIcon name="search" />
        <label class="sr-only" :for="ids.q">Tìm trong nhật ký request</label>
        <input
          :id="ids.q"
          v-model="query"
          class="input"
          type="search"
          :maxlength="Q_MAX"
          placeholder="Tìm theo đường dẫn, IP, mã…"
          title="Tìm theo đường dẫn, địa chỉ IP hoặc mã trạng thái (ví dụ 500)"
          autocomplete="off"
          spellcheck="false"
        />
      </form>
      <div class="req-tools">
        <label class="sr-only" :for="ids.lines">Số request gần nhất</label>
        <select :id="ids.lines" v-model.number="lineCount" class="input req-lines">
          <option v-for="n in LINE_CHOICES" :key="n" :value="n">{{ num(n) }} gần nhất</option>
        </select>
        <label class="check">
          <input v-model="follow" type="checkbox" @change="onFollowChange" />
          <span>Theo dõi trực tiếp</span>
        </label>
        <BaseButton :disabled="lines.length === 0" @click="tail.clear()">
          <template #icon><AppIcon name="trash" :size="14" /></template>
          Xóa màn hình
        </BaseButton>
      </div>
    </div>

    <AlertBox class="toolbar-note">
      Chỉ ghi các thao tác thay đổi (POST, PUT, DELETE…) và các request bị lỗi, không ghi mỗi lần tải trang hay tải dữ
      liệu. Request tới website và project của bạn không nằm ở đây: xem nhật ký trong trang của từng project; nhật ký
      truy cập theo tên miền sẽ có cùng tính năng tên miền (nginx).
    </AlertBox>

    <EmptyState v-if="!loaded && error" icon="alert" title="Không tải được nhật ký request">
      {{ error }}
      <template #actions><BaseButton @click="tail.restart()">Thử lại</BaseButton></template>
    </EmptyState>

    <EmptyState
      v-else-if="loaded && rows.length === 0"
      icon="logs"
      :title="applied ? 'Không có request nào khớp' : 'Chưa có request nào'"
    >
      {{
        applied
          ? `Không tìm thấy request nào cho “${applied}”.`
          : follow
            ? 'Request mới sẽ hiện ở đây ngay khi có.'
            : 'Bật “Theo dõi trực tiếp” để nhận request mới.'
      }}
    </EmptyState>

    <div v-else class="table-wrap" :aria-busy="!loaded">
      <table class="table">
        <thead>
          <tr>
            <th scope="col">Thời gian</th>
            <th scope="col">Phương thức</th>
            <th scope="col">Đường dẫn</th>
            <th scope="col">Trạng thái</th>
            <th scope="col">IP</th>
            <th scope="col" class="is-num">Xử lý</th>
          </tr>
        </thead>
        <tbody>
          <template v-if="loaded">
            <tr v-for="r in rows" :key="r.id">
              <td class="is-nowrap is-num-left">{{ r.when }}</td>
              <td class="is-mono is-strong">{{ r.method || '–' }}</td>
              <td class="is-mono req-path">{{ r.path || '–' }}</td>
              <td>
                <BaseBadge :tone="r.tone">{{ r.status || '–' }}</BaseBadge>
              </td>
              <td class="is-mono">{{ r.ip || '–' }}</td>
              <td class="is-num">{{ num(r.ms) }} ms</td>
            </tr>
          </template>
          <SkeletonRows v-else :cols="6" :rows="8" />
        </tbody>
      </table>
    </div>

    <div class="table-foot">
      <span>{{ loaded ? summary : 'Đang tải…' }}</span>
      <span v-if="stale" class="log-state is-stale" role="status">Mất kết nối, đang thử lại…</span>
      <span v-else-if="loaded" class="log-state">
        <span class="log-dot" :class="{ 'is-live': follow }" aria-hidden="true" />
        {{ follow ? 'Đang theo dõi' : 'Đã tạm dừng' }}
      </span>
    </div>
  </section>
</template>

<style scoped>
.req-tools {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 14px;
}
.req-lines {
  width: auto;
}
.check {
  font-size: var(--fs-sm);
}
.req-path {
  min-width: 180px;
  max-width: 520px;
  overflow-wrap: anywhere;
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
</style>
