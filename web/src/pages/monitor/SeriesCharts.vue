<script setup lang="ts">
import { computed, defineAsyncComponent } from 'vue'
import type { WatchSeries } from '../../api/types'
import type { ChartKind, ChartLimit, ChartMark, ChartSeries } from '../../components/charts/types'
import { fromMB } from '../../utils/format'

// The charts of one website or project (or, on an incident of the server
// itself, of the VPS): requests, errors, response time, CPU, memory. One that
// never had a value is left out.

// uPlot is only needed once there is something to draw.
const TimeChart = defineAsyncComponent(() => import('../../components/charts/TimeChart.vue'))

const props = defineProps<{
  s: WatchSeries
  marks: ChartMark[]
  /** whose CPU and memory: "project shop"; "" = its own */
  usedBy?: string
  /** 0 = no limit */
  memMax?: number
  hostCpu?: (number | null)[]
  hostMem?: (number | null)[]
}>()

interface Def {
  id: string
  title: string
  sub: string
  kind: ChartKind
  unit?: string
  limit?: ChartLimit
  series: ChartSeries[]
}

const some = (l?: (number | null)[]): l is (number | null)[] => !!l?.some((v) => v !== null)

/** where the lines begin and end: empty minutes at the end, and a long empty start, are left out */
const bounds = computed(() => {
  const { s, hostCpu } = props
  const lines = [s.req, s.cpu, s.mem, hostCpu ?? []]
  const n = s.t.length
  const has = (i: number): boolean => lines.some((l) => l[i] !== null && l[i] !== undefined)
  let from = 0
  while (from < n && !has(from)) from++
  let to = n
  while (to > from && !has(to - 1)) to--
  return { from: from > (n * 2) / 3 ? from : 0, to }
})
const time = computed(() => props.s.t.slice(bounds.value.from, bounds.value.to))

const charts = computed<Def[]>(() => {
  const { s, usedBy, memMax, hostCpu, hostMem } = props
  const { from, to } = bounds.value
  const line = (label: string, data: (number | null)[], n = 1): ChartSeries => ({ label, color: `--chart-${n}`, data: data.slice(from, to), dash: n > 1 ? [5, 4] : undefined })
  const of = usedBy ? `Của ${usedBy}. ` : ''
  const out: Def[] = []
  if (some(hostCpu)) out.push({ id: 'hcpu', title: 'CPU của VPS', sub: 'Phần trăm của mọi nhân', kind: 'percent', series: [line('CPU', hostCpu)] })
  if (some(hostMem)) out.push({ id: 'hmem', title: 'RAM của VPS', sub: 'Phần trăm đã dùng', kind: 'percent', series: [line('RAM', hostMem)] })
  if (some(s.req)) {
    out.push({ id: 'req', title: 'Lượt truy cập', sub: 'Request mỗi phút', kind: 'number', series: [line('Request/phút', s.req)] })
    out.push({ id: 'err', title: 'Tỉ lệ lỗi', sub: '5xx là lỗi của website, 4xx thường do địa chỉ sai', kind: 'number', unit: '%', series: [line('Lỗi 5xx', s.err5), line('Lỗi 4xx', s.err4, 2)] })
  }
  if (some(s.ms)) out.push({ id: 'ms', title: 'Thời gian phản hồi', sub: 'Trung bình', kind: 'number', unit: ' ms', series: [line('Phản hồi', s.ms)] })
  if (some(s.cpu)) out.push({ id: 'cpu', title: 'CPU đã dùng', sub: `${of}100% là một nhân`, kind: 'number', unit: '%', series: [line('CPU', s.cpu)] })
  if (some(s.mem)) {
    out.push({
      id: 'mem',
      title: 'RAM đã dùng',
      sub: `${of}${memMax ? `Giới hạn ${fromMB(memMax)}` : 'Không đặt giới hạn'}`,
      kind: 'number',
      unit: ' MB',
      limit: memMax ? { value: memMax, label: `Giới hạn ${fromMB(memMax)}` } : undefined,
      series: [line('RAM', s.mem)],
    })
  }
  return out
})
</script>

<template>
  <div v-if="charts.length && time.length > 1" class="charts">
    <section v-for="c in charts" :key="c.id" class="chart-box">
      <h3 class="chart-title">{{ c.title }}</h3>
      <p class="chart-sub">{{ c.sub }}</p>
      <div class="chart-slot">
        <TimeChart :time="time" :series="c.series" :marks="marks" :kind="c.kind" :unit="c.unit" :limit="c.limit" :label="`Biểu đồ ${c.title}`" />
      </div>
    </section>
  </div>
  <p v-else class="none">Chưa có số liệu cho khoảng này. Panel ghi mỗi phút một điểm, vài phút nữa sẽ có.</p>
</template>

<style scoped>
.charts {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 380px), 1fr));
  gap: 22px 28px;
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
.none {
  color: var(--text-2);
}
</style>
