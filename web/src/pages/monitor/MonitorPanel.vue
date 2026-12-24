<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { BoardRange, WatchItem, WatchKind } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { usePolling } from '../../composables/usePolling'
import { dateTime, duration, num } from '../../utils/format'
import DayStrip from '../overview/DayStrip.vue'
import EventList from '../overview/EventList.vue'
import { eventMark, eventView } from '../overview/events'
import IncidentRows from './IncidentRows.vue'
import SeriesCharts from './SeriesCharts.vue'

// "Theo dõi" of one website or project: how it is now, how long it was up,
// its charts with what was done meanwhile, and its incidents.
const props = defineProps<{ kind: WatchKind; name: string }>()

const RANGES: { id: BoardRange; label: string }[] = [
  { id: '1h', label: '1 giờ' },
  { id: '24h', label: '24 giờ' },
  { id: '7d', label: '7 ngày' },
  { id: '30d', label: '30 ngày' },
]
const range = ref<BoardRange>('24h')
const shown = ref<BoardRange>('24h')
const data = shallowRef<WatchItem | null>(null)
const error = ref('')

let seq = 0
async function load(signal?: AbortSignal): Promise<void> {
  const mine = ++seq
  const want = range.value
  if (!props.name) return
  try {
    const w = await api.watchItem(props.kind, props.name, want, { signal })
    if (mine !== seq) return
    data.value = w
    shown.value = want
    error.value = ''
  } catch (e) {
    if (mine === seq && !isHandled(e) && !data.value) error.value = errorMessage(e)
  }
}
usePolling(load, 60_000)
watch(range, () => void load())
watch(
  () => props.name,
  () => {
    data.value = null
    void load()
  },
)

const rangeLabel = computed(() => RANGES.find((r) => r.id === shown.value)?.label ?? '')
const events = computed(() => (data.value?.events ?? []).map(eventView))
const marks = computed(() => events.value.map(eventMark))
const open = computed(() => data.value?.incidents.find((i) => !i.ended) ?? null)
const UP: Record<number, string> = { 1: 'Hôm nay', 7: '7 ngày qua', 30: '30 ngày qua' }
const uptime = computed(() =>
  (data.value?.uptime ?? []).map((u) => ({
    label: UP[u.days] ?? `${u.days} ngày qua`,
    value: u.up < 0 ? '–' : `${num(u.up, 2)}%`,
    sub: u.up < 0 ? 'chưa theo dõi' : u.down_min ? `gián đoạn ${duration(u.down_min * 60)}` : 'không gián đoạn',
    bad: u.up >= 0 && u.up < 99.9,
  })),
)
const note = computed(() => {
  const w = data.value
  if (!w) return undefined
  if (!w.since) return 'Panel vừa bắt đầu ghi, số liệu có sau vài phút'
  return w.t[0] < w.since ? `Ghi từ ${dateTime(w.since)}` : undefined
})
const target = computed(() => `${props.kind}:${props.name}`)
</script>

<template>
  <div class="stack">
    <AlertBox v-if="data?.item.maint" tone="info">
      Đang bảo trì đến {{ dateTime(data.item.maint) }}: panel không gửi cảnh báo và không tính là gián đoạn.
      <RouterLink :to="{ name: 'alerts', query: { tab: 'quiet' } }">Xem hoặc kết thúc bảo trì</RouterLink>
    </AlertBox>
    <AlertBox v-if="open" :tone="open.level === 'crit' ? 'danger' : 'warn'">
      <strong>{{ open.title }}</strong><template v-if="open.value"> ({{ open.value }})</template>, từ {{ dateTime(open.started) }}.
      <RouterLink :to="{ name: 'incident', params: { id: open.id } }">Xem diễn biến và cách xử lý</RouterLink>
    </AlertBox>

    <BaseCard title="Theo dõi" :subtitle="note" :aria-busy="shown !== range">
      <template #actions>
        <div class="seg" role="group" aria-label="Khoảng thời gian">
          <button v-for="r in RANGES" :key="r.id" type="button" class="seg-btn" :aria-pressed="range === r.id" @click="range = r.id">{{ r.label }}</button>
        </div>
      </template>
      <EmptyState v-if="!data && error" icon="alert" title="Không tải được số liệu theo dõi">
        {{ error }}
        <template #actions><BaseButton @click="load()">Thử lại</BaseButton></template>
      </EmptyState>
      <div v-else-if="!data" class="skeleton-stack" aria-hidden="true"><SkeletonBlock width="50%" height="44px" /><SkeletonBlock height="234px" /></div>
      <template v-else>
        <div class="ups">
          <dl class="up-list">
            <div v-for="u in uptime" :key="u.label">
              <dt>Hoạt động {{ u.label.toLowerCase() }}</dt>
              <dd :class="{ bad: u.bad }">{{ u.value }}</dd>
              <dd class="cell-sub">{{ u.sub }}</dd>
            </div>
          </dl>
          <DayStrip v-if="data.item.days?.length" :days="data.item.days" :up="data.item.up" />
        </div>
        <div class="body" :class="{ 'is-switching': shown !== range }">
          <SeriesCharts :s="data" :marks="marks" :used-by="data.used_by ? `project ${data.used_by}` : ''" :mem-max="data.mem_max_mb" />
        </div>
        <p v-if="kind === 'project' && !data.item.domains.length" class="note">Project chưa gắn tên miền nên không có số liệu truy cập.</p>
        <p v-else-if="kind === 'site' && !data.has_use" class="note">Website này do nginx trả lời trực tiếp nên không có CPU, RAM riêng.</p>
      </template>
    </BaseCard>

    <div v-if="data" class="grid two">
      <EventList class="span-6 is-fill" title="Việc liên quan" :none="`Không có thay đổi hay sự cố nào trong ${rangeLabel} qua.`" :events="events" :range="rangeLabel" />
      <IncidentRows class="span-6 is-fill" :items="data.incidents" />
    </div>
    <p class="acts">
      <RouterLink class="btn btn-secondary btn-sm" :to="{ name: 'alerts', query: { tab: 'rules', add: target } }">
        <AppIcon name="bell" :size="14" /><span class="btn-label">Đặt ngưỡng báo riêng</span>
      </RouterLink>
      <RouterLink class="btn btn-secondary btn-sm" :to="{ name: 'alerts', query: { tab: 'quiet', add: target } }">
        <AppIcon name="pause" :size="14" /><span class="btn-label">Báo trước là sắp bảo trì</span>
      </RouterLink>
    </p>
  </div>
</template>

<style scoped>
.ups {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  justify-content: space-between;
  gap: 12px 24px;
  margin-bottom: 18px;
}
.up-list {
  display: flex;
  flex-wrap: wrap;
  gap: 10px 32px;
  margin: 0;
}
.up-list dt {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.up-list dd {
  margin: 0;
  font-size: var(--fs-lg);
  font-weight: 650;
  font-variant-numeric: tabular-nums;
}
.up-list dd.cell-sub {
  font-size: var(--fs-xs);
  font-weight: 400;
}
.bad {
  color: var(--warn);
}
.body {
  transition: opacity 0.15s ease;
}
.is-switching {
  opacity: 0.5;
}
.two > .is-fill {
  align-self: stretch;
}
.note {
  margin-top: 14px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.acts {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
</style>
