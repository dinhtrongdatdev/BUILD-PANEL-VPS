<script setup lang="ts">
import uPlot from 'uplot'
import 'uplot/dist/uPlot.min.css'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { theme } from '../../state/theme'
import { byteScale, clock, dateTime, num, rate, shortDate } from '../../utils/format'
import type { ChartKind, ChartSeries } from './types'

// Time-series line chart on uPlot. One y axis per chart (series share a unit).
// Colours come from CSS custom properties, so the chart is rebuilt when the
// theme changes; it follows its container's width via ResizeObserver.
// The legend is rendered here (not by uPlot): it shows the latest sample, or
// the sample under the cursor. Arrow keys move the cursor when focused.
const props = defineProps<{
  time: number[]
  series: ChartSeries[]
  kind: ChartKind
  label: string
}>()

const HEIGHT = 208
const host = ref<HTMLDivElement | null>(null)
const hoverIdx = ref<number | null>(null)
const focused = ref(false)
let plot: uPlot | null = null
let observer: ResizeObserver | null = null

const hasData = computed(() => props.time.length >= 2)
const shownIdx = computed(() => {
  const last = props.time.length - 1
  return hoverIdx.value !== null && hoverIdx.value <= last ? hoverIdx.value : last
})

function formatValue(v: number | null | undefined): string {
  if (v === null || v === undefined) return '–'
  return props.kind === 'percent' ? `${num(v, 1, true)}%` : rate(v)
}

function cssVar(name: string): string {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim()
}

function withAlpha(hex: string, a: number): string {
  const m = /^#([0-9a-f]{6})$/i.exec(hex)
  if (!m) return hex
  const n = parseInt(m[1], 16)
  return `rgba(${n >> 16}, ${(n >> 8) & 255}, ${n & 255}, ${a})`
}

// Rate axis: every tick is labelled in the same unit (picked from the axis
// maximum) and steps are round numbers of that unit: 0,5 / 1 / 1,5 MB/s.
const NICE_STEPS = [0.1, 0.2, 0.25, 0.5, 1, 2, 2.5, 5, 10, 20, 25, 50, 100, 200, 250, 500]

function aligned(): uPlot.AlignedData {
  return [props.time, ...props.series.map((s) => s.data)]
}

function destroy(): void {
  plot?.destroy()
  plot = null
  hoverIdx.value = null
}

function build(): void {
  destroy()
  const el = host.value
  if (!el || !hasData.value) return

  const axisText = cssVar('--text-3')
  const grid = cssVar('--chart-grid')
  const surface = cssVar('--surface')
  const font = `11px ${cssVar('--font-sans')}`
  const colors = props.series.map((s) => cssVar(s.color))
  const percent = props.kind === 'percent'

  const yAxis: uPlot.Axis = {
    stroke: axisText,
    font,
    size: percent ? 44 : 72,
    gap: 6,
    grid: { stroke: grid, width: 1 },
    ticks: { show: false },
    values: (_u, splits) => splits.map((v) => `${v}%`),
  }
  if (!percent) {
    yAxis.incrs = (_u, _axis, _min, max) => {
      const { div } = byteScale(max)
      return NICE_STEPS.map((k) => k * div)
    }
    yAxis.values = (u, splits) => {
      const { div, unit } = byteScale(u.scales.y.max ?? 0)
      return splits.map((v) => `${num(v / div, 2)} ${unit}/s`)
    }
  }

  const opts: uPlot.Options = {
    width: Math.max(el.clientWidth, 160),
    height: HEIGHT,
    padding: [10, 10, 0, 0],
    legend: { show: false },
    cursor: {
      y: false,
      drag: { x: false, y: false },
      points: {
        size: 8,
        width: 2,
        stroke: () => surface,
        fill: (_u, i) => colors[i - 1] ?? axisText,
      },
    },
    scales: {
      x: { time: true },
      y: { range: percent ? [0, 100] : (_u, _min, max) => [0, Math.max(max * 1.15, 1024)] },
    },
    axes: [
      {
        stroke: axisText,
        font,
        size: 26,
        space: 64,
        grid: { show: false },
        ticks: { stroke: grid, width: 1, size: 4 },
        values: (_u, splits, _axis, _space, incr) =>
          splits.map((t) => (incr >= 86400 ? shortDate(t) : clock(t, incr < 60))),
      },
      yAxis,
    ],
    series: [
      {},
      ...props.series.map((s, i) => {
        const line: uPlot.Series = { label: s.label, stroke: colors[i], width: 2, points: { show: false } }
        // An area wash only when it cannot overlap another series.
        if (props.series.length === 1) line.fill = withAlpha(colors[i], 0.1)
        return line
      }),
    ],
    hooks: {
      setCursor: [
        (u) => {
          const idx = u.cursor.idx
          hoverIdx.value = idx === undefined ? null : idx
        },
      ],
    },
  }

  plot = new uPlot(opts, aligned(), el)
}

function clearCursor(): void {
  plot?.setCursor({ left: -10, top: -10 })
}

function onBlur(): void {
  focused.value = false
  clearCursor()
}

function onKeydown(e: KeyboardEvent): void {
  if (!plot) return
  if (e.key === 'Escape') {
    clearCursor()
    return
  }
  if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight' && e.key !== 'Home' && e.key !== 'End') return
  e.preventDefault()
  const last = props.time.length - 1
  let next: number
  if (e.key === 'Home') next = 0
  else if (e.key === 'End') next = last
  else if (hoverIdx.value === null) next = last
  else next = Math.min(last, Math.max(0, hoverIdx.value + (e.key === 'ArrowRight' ? 1 : -1)))
  plot.setCursor({ left: plot.valToPos(props.time[next], 'x'), top: HEIGHT / 2 })
}

onMounted(() => {
  build()
  observer = new ResizeObserver(() => {
    const el = host.value
    if (!el) return
    if (!plot) build()
    else if (el.clientWidth > 0 && el.clientWidth !== plot.width) plot.setSize({ width: el.clientWidth, height: HEIGHT })
  })
  if (host.value) observer.observe(host.value)
})

watch(
  () => [props.time, props.series] as const,
  () => {
    if (plot && hasData.value) plot.setData(aligned())
    else build()
  },
)

watch(theme, build)

onBeforeUnmount(() => {
  observer?.disconnect()
  destroy()
})
</script>

<template>
  <figure class="chart">
    <figcaption class="chart-legend" :aria-live="focused ? 'polite' : 'off'">
      <span class="chart-when">{{ hoverIdx === null || !hasData ? 'Hiện tại' : dateTime(time[shownIdx]) }}</span>
      <span v-for="s in series" :key="s.label" class="chart-key">
        <span class="chart-swatch" :style="{ background: `var(${s.color})` }" aria-hidden="true" />
        <span class="chart-key-label">{{ s.label }}</span>
        <span class="chart-key-value">{{ hasData ? formatValue(s.data[shownIdx]) : '–' }}</span>
      </span>
    </figcaption>
    <div
      class="chart-plot"
      role="group"
      tabindex="0"
      :aria-label="`${label}. Dùng phím mũi tên trái, phải để xem giá trị theo thời gian.`"
      @keydown="onKeydown"
      @focus="focused = true"
      @blur="onBlur"
    >
      <div ref="host" class="chart-host" />
      <p v-if="!hasData" class="chart-empty">Chưa đủ dữ liệu để vẽ biểu đồ</p>
    </div>
  </figure>
</template>

<style scoped>
.chart {
  margin: 0;
  min-width: 0;
}
.chart-legend {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 16px;
  min-height: 20px;
  margin-bottom: 6px;
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.chart-when {
  min-width: 9.5em;
  font-variant-numeric: tabular-nums;
}
.chart-key {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.chart-swatch {
  width: 12px;
  height: 3px;
  border-radius: 2px;
}
.chart-key-value {
  min-width: 5.5em;
  font-weight: 600;
  color: var(--text);
  font-variant-numeric: tabular-nums;
}
.chart-plot {
  position: relative;
  width: 100%;
  height: 208px;
  overflow: hidden;
  border-radius: var(--radius-sm);
}
.chart-host {
  width: 100%;
  height: 100%;
}
.chart-empty {
  position: absolute;
  inset: 0;
  display: grid;
  place-items: center;
  margin: 0;
  font-size: var(--fs-sm);
  color: var(--text-3);
}
</style>
