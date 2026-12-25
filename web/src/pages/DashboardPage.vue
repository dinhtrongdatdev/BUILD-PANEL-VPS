<script setup lang="ts">
import { computed, defineAsyncComponent, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { Board, BoardFigures, BoardRange, Overview, WatchUsage } from '../api/types'
import BarMeter from '../components/BarMeter.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseCard from '../components/ui/BaseCard.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import { usePolling } from '../composables/usePolling'
import { clock, dateTime, duration, fromGB, fromMB, pct } from '../utils/format'
import UsageCard from './monitor/UsageCard.vue'
import BoardTable from './overview/BoardTable.vue'
import EventList from './overview/EventList.vue'
import KpiRow from './overview/KpiRow.vue'
import VerdictCard from './overview/VerdictCard.vue'
import { eventMark, eventView } from './overview/events'
import { METRICS, type MetricId } from './overview/metrics'
import SwapDialog from './system/SwapDialog.vue'

// "Tổng quan", read from the top: is anything wrong, the six figures, how one
// of them went with what happened meanwhile, then every website and project.
// The server's hardware and its own charts are under "Hệ thống".

// uPlot is only needed once there is something to draw.
const TimeChart = defineAsyncComponent(() => import('../components/charts/TimeChart.vue'))

const RANGES: { id: BoardRange; label: string }[] = [
  { id: '1h', label: '1 giờ' },
  { id: '24h', label: '24 giờ' },
  { id: '7d', label: '7 ngày' },
  { id: '30d', label: '30 ngày' },
]
const route = useRoute()
const router = useRouter()
const range = computed<BoardRange>(() => RANGES.find((r) => r.id === route.query.range)?.id ?? '24h')
const rangeLabel = computed(() => RANGES.find((r) => r.id === range.value)?.label ?? '')
const setRange = (id: BoardRange): void => void router.replace({ query: { ...route.query, range: id === '24h' ? undefined : id } })

const overview = shallowRef<Overview | null>(null)
const board = shallowRef<Board | null>(null)
/** the range the board on screen is of */
const shown = ref<BoardRange>('24h')
const boardError = ref('')
/** a refresh failed after data was already shown: keep it, flag it */
const stale = ref(false)

const swapOpen = ref(false)
const overviewPoll = usePolling(async (signal) => {
  try {
    overview.value = await api.overview({ signal })
    stale.value = false
  } catch (e) {
    if (!isHandled(e)) stale.value = true
  }
}, 5000)

let seq = 0
async function loadBoard(signal?: AbortSignal): Promise<void> {
  const mine = ++seq
  const want = range.value
  try {
    const b = await api.board(want, { signal })
    if (mine !== seq) return
    board.value = b
    shown.value = want
    boardError.value = ''
  } catch (e) {
    if (mine === seq && !isHandled(e) && !board.value) boardError.value = errorMessage(e)
  }
}
usePolling(loadBoard, 30_000)
watch(range, () => void loadBoard())

const rootDisk = computed(() => {
  const d = overview.value?.disks ?? []
  return d.find((x) => x.mount === '/') ?? d[0]
})
const figures = computed<BoardFigures>(() => ({
  req: board.value?.now.req ?? null,
  err: board.value?.now.err ?? null,
  ms: board.value?.now.ms ?? null,
  cpu: overview.value?.cpu.usage_pct ?? null,
  mem: overview.value?.mem.used_pct ?? null,
  disk: rootDisk.value?.used_pct ?? null,
}))
const swapPct = computed(() => {
  const m = overview.value?.mem
  return m && m.swap_total_mb > 0 ? (m.swap_used_mb / m.swap_total_mb) * 100 : 0
})

// ---- the chart ----

const picked = ref<MetricId>('req')
const metric = computed(() => METRICS.find((m) => m.id === picked.value) ?? METRICS[0])
/** the last minutes are not kept yet: the line ends at the last known value */
const chart = computed(() => {
  const b = board.value
  if (!b) return null
  const data = b[metric.value.id]
  const first = data.findIndex((v) => v !== null)
  let end = data.length
  while (end > 0 && data[end - 1] === null) end--
  if (first < 0) return { time: [], series: [] }
  // an empty stretch before the panel began to keep figures is left out when it is most of the chart
  const from = first > (data.length * 2) / 3 ? first : 0
  return {
    time: b.t.slice(from, end),
    series: [{ label: metric.value.label, color: '--chart-1', data: data.slice(from, end) }],
  }
})
// ---- who used the server the most: over the range, or around the moment picked on the chart ----

const SPAN: Record<BoardRange, number> = { '1h': 3600, '24h': 86400, '7d': 7 * 86400, '30d': 30 * 86400 }
const usage = shallowRef<WatchUsage | null>(null)
const usageError = ref('')
/** Unix seconds; 0 = the whole range */
const moment = ref(0)
const window_ = computed(() => {
  const now = Math.floor(Date.now() / 1000)
  if (!moment.value) return { from: now - SPAN[range.value], to: now }
  // a point covers step_sec from its time on; a single minute says little
  const step = Math.max(300, board.value?.step_sec ?? 300)
  return { from: moment.value - (step === 300 ? 120 : 0), to: moment.value + step }
})
let useSeq = 0
async function loadUsage(signal?: AbortSignal): Promise<void> {
  const mine = ++useSeq
  const w = window_.value
  try {
    const u = await api.watchUsage(w.from, w.to, { signal })
    if (mine !== useSeq) return
    usage.value = u
    usageError.value = ''
  } catch (e) {
    if (mine === useSeq && !isHandled(e) && !usage.value) usageError.value = errorMessage(e)
  }
}
usePolling(async (signal) => {
  if (!moment.value || !usage.value) await loadUsage(signal)
}, 60_000)
watch(range, () => {
  moment.value = 0
  void loadUsage()
})
function pickMoment(t: number): void {
  moment.value = t
  void loadUsage()
}
function wholeRange(): void {
  moment.value = 0
  void loadUsage()
}
const usageSub = computed(() => {
  if (!moment.value || !usage.value) return `Trong ${rangeLabel.value} qua. Bấm vào một thời điểm trên biểu đồ để xem riêng lúc đó.`
  return `Từ ${dateTime(usage.value.from)} đến ${clock(usage.value.to)}`
})

const events = computed(() => (board.value?.events ?? []).map(eventView))
const marks = computed(() => [
  ...events.value.map(eventMark),
  ...(moment.value ? [{ t: moment.value, color: '--chart-1', label: 'Thời điểm đang xem' }] : []),
])
/** websites are kept from the update on; say so while the chart is still short */
const chartNote = computed(() => {
  const b = board.value
  if (!b || metric.value.percent) return undefined
  if (!b.since) return 'Panel vừa bắt đầu ghi, số liệu có sau vài phút'
  return b.t[0] < b.since ? `Ghi từ ${dateTime(b.since)}` : undefined
})

// ---- services ----

const SERVICE_STATES: Record<string, { label: string; tone: string }> = {
  active: { label: 'Đang chạy', tone: 'ok' },
  inactive: { label: 'Đã dừng', tone: 'off' },
  failed: { label: 'Lỗi', tone: 'danger' },
  absent: { label: 'Chưa cài', tone: 'absent' },
}

function serviceState(state: string): { label: string; tone: string } {
  return SERVICE_STATES[state] ?? { label: state, tone: 'off' }
}

/** "3/5 đang chạy", counting only the services that are installed */
const serviceSummary = computed(() => {
  const list = (overview.value?.services ?? []).filter((s) => s.state !== 'absent')
  if (!list.length) return undefined
  return `${list.filter((s) => s.state === 'active').length}/${list.length} đang chạy`
})
</script>

<template>
  <div class="page">
    <PageHeader title="Tổng quan">
      <span v-if="overview" class="live" :class="{ 'is-stale': stale }">
        <span class="live-dot" aria-hidden="true" />
        {{ stale ? 'Mất kết nối, đang thử lại…' : `Cập nhật ${clock(overview.time, true)} · VPS chạy ${duration(overview.uptime_sec)}` }}
      </span>
      <div class="seg" role="group" aria-label="Khoảng thời gian">
        <button v-for="r in RANGES" :key="r.id" type="button" class="seg-btn" :aria-pressed="range === r.id" @click="setRange(r.id)">
          {{ r.label }}
        </button>
      </div>
    </PageHeader>

    <div class="stack">
      <VerdictCard :items="board?.items ?? []" :overview="overview" />

      <div v-if="!board && boardError" class="card">
        <EmptyState icon="alert" title="Không tải được số liệu theo dõi">
          {{ boardError }}
          <template #actions>
            <BaseButton @click="loadBoard()">
              <template #icon><AppIcon name="refresh" :size="14" /></template>
              Thử lại
            </BaseButton>
          </template>
        </EmptyState>
      </div>
      <template v-else>
        <KpiRow :board="board" :now="figures" :picked="picked" @pick="picked = $event" />

        <div class="grid dash">
          <BaseCard class="span-8 is-fill" :title="metric.title" :subtitle="chartNote" :aria-busy="shown !== range">
            <div class="chart-slot" :class="{ 'is-switching': board && shown !== range }">
              <TimeChart
                v-if="chart"
                :key="metric.id"
                :time="chart.time"
                :series="chart.series"
                :marks="marks"
                :kind="metric.percent ? 'percent' : 'number'"
                :unit="metric.unit"
                pickable
                :label="`Biểu đồ ${metric.title} trong ${rangeLabel} qua`"
                @pick="pickMoment"
              />
              <SkeletonBlock v-else height="234px" />
            </div>
          </BaseCard>
          <EventList class="span-4 is-fill" :events="events" :range="rangeLabel" />
        </div>

        <UsageCard :title="moment ? 'Dùng nhiều nhất lúc đó' : 'Dùng nhiều nhất'" :subtitle="usageSub" :usage="usage" :error="usageError">
          <template #actions>
            <BaseButton v-if="moment" size="sm" @click="wholeRange">Xem lại cả {{ rangeLabel }}</BaseButton>
          </template>
        </UsageCard>

        <BoardTable :items="board?.items ?? null" />
      </template>

      <div v-if="overview" class="grid dash">
        <!-- Disks -->
        <BaseCard class="span-7 is-fill" title="Ổ đĩa và bộ nhớ">
          <ul class="disks">
            <li class="disk">
              <div class="disk-head">
                <span class="disk-name">RAM</span>
                <span class="disk-usage">
                  {{ fromMB(overview.mem.used_mb) }} / {{ fromMB(overview.mem.total_mb) }}
                  <strong>{{ pct(overview.mem.used_pct) }}</strong>
                </span>
              </div>
              <BarMeter :value="overview.mem.used_pct" />
              <p class="disk-foot">Còn dùng được {{ fromMB(overview.mem.available_mb) }} · cache {{ fromMB(overview.mem.cached_mb) }}</p>
            </li>
            <li v-if="overview.mem.swap_total_mb > 0" class="disk">
              <div class="disk-head">
                <span class="disk-name">Swap</span>
                <span class="disk-usage">
                  {{ fromMB(overview.mem.swap_used_mb) }} / {{ fromMB(overview.mem.swap_total_mb) }}
                  <strong>{{ pct(swapPct) }}</strong>
                </span>
              </div>
              <BarMeter :value="swapPct" />
            </li>
            <li v-else class="disk">
              <div class="disk-head swap-off">
                <span class="disk-name">Swap</span>
                <span class="disk-dev">Chưa bật: khi RAM đầy, tiến trình dễ bị kernel giết</span>
                <BaseButton class="swap-on" size="sm" @click="swapOpen = true">Bật swap</BaseButton>
              </div>
            </li>
            <li v-for="d in overview.disks" :key="d.mount" class="disk">
              <div class="disk-head">
                <span class="disk-name">Ổ đĩa <code>{{ d.mount }}</code></span>
                <span class="disk-dev">{{ d.device }} · {{ d.fs }}</span>
                <span class="disk-usage">
                  {{ fromGB(d.used_gb) }} / {{ fromGB(d.total_gb) }}
                  <strong>{{ pct(d.used_pct) }}</strong>
                </span>
              </div>
              <BarMeter :value="d.used_pct" />
              <p class="disk-foot">Còn trống {{ fromGB(d.free_gb) }} · inode đã dùng {{ pct(d.inodes_used_pct) }}</p>
            </li>
          </ul>
        </BaseCard>

        <!-- Services -->
        <BaseCard class="span-5 is-fill" title="Dịch vụ hệ thống" :subtitle="serviceSummary" flush>
          <ul v-if="overview.services.length" class="services">
            <li v-for="s in overview.services" :key="s.unit || s.name" class="service">
              <span class="dot" :class="`dot-${serviceState(s.state).tone}`" aria-hidden="true" />
              <span class="service-name">{{ s.name }}</span>
              <span class="service-unit">{{ s.unit }}</span>
              <span class="service-state" :class="`is-${serviceState(s.state).tone}`">
                {{ serviceState(s.state).label }}
              </span>
            </li>
          </ul>
          <EmptyState v-else icon="server" title="Chưa có dịch vụ nào được theo dõi" />
        </BaseCard>
      </div>
    </div>
    <SwapDialog :open="swapOpen" @close="swapOpen = false" @done="overviewPoll.refresh()" />
  </div>
</template>

<style scoped>
.live {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--fs-sm);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.live-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--ok-solid);
}
.live.is-stale {
  color: var(--warn);
}
.live.is-stale .live-dot {
  background: var(--meter-warn);
}

.dash > .is-fill {
  align-self: stretch;
}

/* keeps the card from jumping while the chart chunk (uPlot) is still loading */
.chart-slot {
  min-height: 234px;
  transition: opacity 0.15s ease;
}
.chart-slot.is-switching {
  opacity: 0.5;
}

/* memory and disks */
.disks {
  display: grid;
  gap: 14px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.disk-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 2px 10px;
  margin-bottom: 6px;
}
.disk-head.swap-off {
  align-items: center;
  margin-bottom: 0;
}
.swap-on {
  margin-left: auto;
}
.disk-name {
  font-size: var(--fs-sm);
  font-weight: 600;
}
.disk-dev {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.disk-usage {
  margin-left: auto;
  font-size: var(--fs-sm);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.disk-usage strong {
  margin-left: 6px;
  font-weight: 600;
  color: var(--text);
}
.disk-foot {
  margin: 5px 0 0;
  font-size: var(--fs-xs);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}

/* services */
.services {
  margin: 0;
  padding: 0;
  list-style: none;
}
.service {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 16px;
  border-top: 1px solid var(--border);
}
.service:first-child {
  border-top: 0;
}
.service-name {
  font-weight: 500;
}
.service-unit {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  color: var(--text-3);
}
.service-state {
  margin-left: auto;
  flex: none;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.service-state.is-ok {
  color: var(--ok);
}
.service-state.is-danger {
  font-weight: 600;
  color: var(--danger);
}
</style>
