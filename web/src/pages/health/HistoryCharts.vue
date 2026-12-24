<script setup lang="ts">
import { computed, defineAsyncComponent, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { HealthHistory, HealthRange } from '../../api/types'
import type { ChartKind, ChartSeries } from '../../components/charts/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { usePolling } from '../../composables/usePolling'
import { duration } from '../../utils/format'

// "Lịch sử": what the server recorded once a minute, over the range picked.
// A chart whose series never had a value (MariaDB or Redis not installed) is
// left out; a gap in the recording breaks the lines instead of bridging it.

// uPlot is only needed here, and only once there is something to draw.
const TimeChart = defineAsyncComponent(() => import('../../components/charts/TimeChart.vue'))

const RANGES: { id: HealthRange; label: string }[] = [
  { id: '6h', label: '6 giờ' },
  { id: '24h', label: '24 giờ' },
  { id: '7d', label: '7 ngày' },
  { id: '30d', label: '30 ngày' },
]

const range = ref<HealthRange>('24h')
const history = shallowRef<HealthHistory | null>(null)
/** the range `history` belongs to (differs from `range` while switching) */
const shownRange = ref<HealthRange | null>(null)
const error = ref('')
const loading = ref(false)

// Bumped by every load, so an answer for a range no longer selected is dropped.
let seq = 0
let manual: AbortController | null = null

async function load(signal?: AbortSignal): Promise<void> {
  const mine = ++seq
  const r = range.value
  loading.value = true
  try {
    const h = await api.healthHistory(r, { signal })
    if (mine !== seq) return
    history.value = h
    shownRange.value = r
    error.value = ''
  } catch (e) {
    if (mine !== seq || isHandled(e)) return
    error.value = errorMessage(e)
  } finally {
    if (mine === seq) loading.value = false
  }
}

// One new point a minute.
usePolling(load, 60_000)

function reload(): void {
  manual?.abort()
  manual = new AbortController()
  void load(manual.signal)
}

watch(range, reload)
onBeforeUnmount(() => manual?.abort())

// ---- series ----

const COLUMNS = [
  'cpu',
  'mem',
  'swap',
  'load',
  'disk',
  'rx',
  'tx',
  'disk_read',
  'disk_write',
  'db_conns',
  'redis_mem',
  'fails',
] as const
type Column = (typeof COLUMNS)[number]
type Columns = Record<Column, (number | null)[]>

/** Negative = no data (-1 while a service is not installed); a missing stretch gets one null point. */
const prepared = computed<{ t: number[]; cols: Columns } | null>(() => {
  const h = history.value
  if (!h) return null
  const t: number[] = []
  const cols = Object.fromEntries(COLUMNS.map((c) => [c, []])) as unknown as Columns
  const gap = h.step_sec * 2.5
  for (let i = 0; i < h.t.length; i++) {
    if (i > 0 && h.t[i] - h.t[i - 1] > gap) {
      t.push(h.t[i - 1] + h.step_sec)
      for (const c of COLUMNS) cols[c].push(null)
    }
    t.push(h.t[i])
    for (const c of COLUMNS) {
      const v = h[c][i]
      cols[c].push(typeof v === 'number' && Number.isFinite(v) && v >= 0 ? v : null)
    }
  }
  return { t, cols }
})

/** fewer than two points: nothing to draw yet */
const tooShort = computed(() => (prepared.value?.t.length ?? 0) < 2)

const stepText = computed(() => (history.value ? duration(history.value.step_sec) : ''))

interface ChartDef {
  id: string
  title: string
  sub: string
  kind: ChartKind
  label: string
  series: ChartSeries[]
  bars?: boolean
}

const charts = computed<ChartDef[]>(() => {
  const p = prepared.value
  if (!p) return []
  const d = p.cols
  const has = (c: Column): boolean => d[c].some((v) => v !== null)
  const avg = `Trung bình mỗi ${stepText.value}`
  const list: ChartDef[] = [
    {
      id: 'usage',
      title: 'CPU, RAM và swap',
      sub: avg,
      kind: 'percent',
      label: 'Biểu đồ phần trăm CPU, RAM và swap đã dùng theo thời gian',
      series: [
        { label: 'CPU', color: '--chart-1', data: d.cpu },
        { label: 'RAM', color: '--chart-2', data: d.mem },
        { label: 'Swap', color: '--chart-3', data: d.swap, dash: [5, 4] },
      ],
    },
    {
      id: 'load',
      title: 'Tải trung bình',
      sub: 'Cao hơn số nhân CPU trong thời gian dài là máy chủ quá tải',
      kind: 'number',
      label: 'Biểu đồ tải trung bình của máy chủ theo thời gian',
      series: [{ label: 'Tải', color: '--chart-1', data: d.load }],
    },
    {
      id: 'net',
      title: 'Lưu lượng mạng',
      sub: avg,
      kind: 'rate',
      label: 'Biểu đồ tốc độ nhận và gửi dữ liệu mạng theo thời gian',
      series: [
        { label: 'Nhận', color: '--chart-1', data: d.rx },
        { label: 'Gửi', color: '--chart-2', data: d.tx },
      ],
    },
    {
      id: 'io',
      title: 'Đọc ghi ổ đĩa',
      sub: avg,
      kind: 'rate',
      label: 'Biểu đồ tốc độ đọc và ghi ổ đĩa theo thời gian',
      series: [
        { label: 'Đọc', color: '--chart-1', data: d.disk_read },
        { label: 'Ghi', color: '--chart-2', data: d.disk_write },
      ],
    },
    {
      id: 'disk',
      title: 'Dung lượng ổ đĩa',
      sub: 'Phân vùng gốc (/), phần trăm đã dùng',
      kind: 'percent',
      label: 'Biểu đồ phần trăm dung lượng phân vùng gốc đã dùng theo thời gian',
      series: [{ label: 'Đã dùng', color: '--chart-1', data: d.disk }],
    },
    {
      id: 'fails',
      title: 'Đăng nhập thất bại',
      sub: `Panel và SSH, tổng mỗi ${stepText.value}`,
      kind: 'count',
      bars: true,
      label: 'Biểu đồ số lần đăng nhập panel và SSH thất bại theo thời gian',
      series: [{ label: 'Thất bại', color: '--chart-2', data: d.fails }],
    },
  ]
  if (has('db_conns')) {
    list.push({
      id: 'db',
      title: 'Kết nối MariaDB',
      sub: `Số kết nối đang mở, cao nhất mỗi ${stepText.value}`,
      kind: 'count',
      label: 'Biểu đồ số kết nối MariaDB theo thời gian',
      series: [{ label: 'Kết nối', color: '--chart-1', data: d.db_conns }],
    })
  }
  if (has('redis_mem')) {
    list.push({
      id: 'redis',
      title: 'Bộ nhớ Redis',
      sub: 'Phần trăm so với giới hạn bộ nhớ của Redis',
      kind: 'percent',
      label: 'Biểu đồ phần trăm bộ nhớ Redis đã dùng so với giới hạn theo thời gian',
      series: [{ label: 'Đã dùng', color: '--chart-1', data: d.redis_mem }],
    })
  }
  return list
})

const switching = computed(() => loading.value && !!history.value && shownRange.value !== range.value)
</script>

<template>
  <BaseCard title="Biểu đồ máy chủ" :subtitle="history ? `Mỗi điểm là ${stepText}` : undefined">
    <template #actions>
      <div class="seg" role="group" aria-label="Khoảng thời gian">
        <button
          v-for="r in RANGES"
          :key="r.id"
          type="button"
          class="seg-btn"
          :aria-pressed="range === r.id"
          @click="range = r.id"
        >
          {{ r.label }}
        </button>
      </div>
    </template>

    <EmptyState v-if="!history && error" icon="alert" title="Không tải được lịch sử">
      {{ error }}
      <template #actions>
        <BaseButton @click="reload">
          <template #icon><AppIcon name="refresh" :size="14" /></template>
          Thử lại
        </BaseButton>
      </template>
    </EmptyState>

    <div v-else-if="!history" class="charts" aria-hidden="true">
      <div v-for="i in 4" :key="i" class="chart-box skeleton-stack">
        <SkeletonBlock width="40%" />
        <SkeletonBlock height="208px" />
      </div>
    </div>

    <EmptyState v-else-if="tooShort" icon="clock" title="Chưa đủ dữ liệu lịch sử">
      Panel ghi lại một điểm mỗi phút; biểu đồ sẽ có sau vài phút.
    </EmptyState>

    <div v-else class="charts" :class="{ 'is-switching': switching }" :aria-busy="switching">
      <section v-for="c in charts" :key="c.id" class="chart-box">
        <h3 class="chart-title">{{ c.title }}</h3>
        <p class="chart-sub">{{ c.sub }}</p>
        <div class="chart-slot">
          <TimeChart :time="prepared!.t" :series="c.series" :kind="c.kind" :bars="c.bars" :label="c.label" />
        </div>
      </section>
    </div>
  </BaseCard>
</template>

<style scoped>
.charts {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 420px), 1fr));
  gap: 24px 28px;
  transition: opacity 0.15s ease;
}
.charts.is-switching {
  opacity: 0.55;
}
.chart-box {
  min-width: 0;
}
.chart-title {
  font-size: var(--fs-sm);
  font-weight: 600;
}
.chart-sub {
  margin-bottom: 8px;
  font-size: var(--fs-xs);
  color: var(--text-2);
}
/* keeps the box from jumping while the chart chunk (uPlot) is still loading */
.chart-slot {
  min-height: 234px;
}
</style>
