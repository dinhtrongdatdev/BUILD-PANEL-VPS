<script setup lang="ts">
import uPlot from 'uplot'
import 'uplot/dist/uPlot.min.css'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { theme } from '../../state/theme'
import { byteScale, clock, dateTime, num, rate, shortDate } from '../../utils/format'
import type { ChartKind, ChartLimit, ChartMark, ChartSeries } from './types'

// Time-series line chart on uPlot. One y axis per chart (series share a unit).
// Colours come from CSS custom properties, so the chart is rebuilt when the
// theme changes; it follows its container's width via ResizeObserver.
// The legend is rendered here (not by uPlot): it shows the latest sample, or
// the sample under the cursor. Arrow keys move the cursor when focused.
// `bars` draws the series as bars (counts per interval) instead of lines.
const props = defineProps<{
  time: number[]
  series: ChartSeries[]
  kind: ChartKind
  label: string
  bars?: boolean
  /** upright lines at moments something happened */
  marks?: ChartMark[]
  /** after each value of a "number" chart: " ms" */
  unit?: string
  limit?: ChartLimit
  /** a click, or Enter at the cursor, picks that moment */
  pickable?: boolean
}>()
const emit = defineEmits<{ pick: [t: number] }>()

const HEIGHT = 208
const host = ref<HTMLDivElement | null>(null)
const hoverIdx = ref<number | null>(null)
const focused = ref(false)
let plot: uPlot | null = null
let observer: ResizeObserver | null = null

const hasData = computed(() => props.time.length >= 2)
/** what happened within a step of the sample under the cursor */
const nearMarks = computed(() => {
  const i = hoverIdx.value
  if (i === null || !props.marks?.length || props.time.length < 2) return ''
  const near = (props.time[1] - props.time[0]) * Math.max(1, props.time.length / 120)
  return props.marks
    .filter((m) => Math.abs(m.t - props.time[Math.min(i, props.time.length - 1)]) <= near)
    .map((m) => m.label)
    .slice(0, 2)
    .join(' · ')
})
const shownIdx = computed(() => {
  const last = props.time.length - 1
  return hoverIdx.value !== null && hoverIdx.value <= last ? hoverIdx.value : last
})

function formatValue(v: number | null | undefined): string {
  if (v === null || v === undefined) return '–'
  switch (props.kind) {
    case 'percent':
      return `${num(v, 1, true)}%`
    case 'rate':
      return rate(v)
    case 'count':
      return num(v)
    default:
      return `${num(v, v >= 100 ? 0 : 2)}${props.unit ?? ''}`
  }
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

// Count axis: whole-number steps only (no "1,5 connections").
const COUNT_STEPS = [1, 2, 5, 10, 20, 25, 50, 100, 200, 250, 500, 1000, 2000, 2500, 5000, 10000, 20000, 50000, 100000]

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
  const kind = props.kind
  const percent = kind === 'percent'

  const yAxis: uPlot.Axis = {
    stroke: axisText,
    font,
    size: percent ? 44 : kind === 'rate' ? 72 : 48,
    gap: 6,
    grid: { stroke: grid, width: 1 },
    ticks: { show: false },
    values: (_u, splits) => splits.map((v) => `${v}%`),
  }
  if (kind === 'rate') {
    yAxis.incrs = (_u, _axis, _min, max) => {
      const { div } = byteScale(max)
      return NICE_STEPS.map((k) => k * div)
    }
    yAxis.values = (u, splits) => {
      const { div, unit } = byteScale(u.scales.y.max ?? 0)
      return splits.map((v) => `${num(v / div, 2)} ${unit}/s`)
    }
  } else if (!percent) {
    if (kind === 'count') yAxis.incrs = COUNT_STEPS
    yAxis.values = (_u, splits) => splits.map((v) => num(v, 2))
  }

  // Headroom above the largest value; a flat-zero series still gets an axis.
  // A limit is shown once the line comes near half of it: how far it is says enough before.
  const yRange = (floor: number): uPlot.Range.Function => (_u, _min, max) => {
    const limit = props.limit?.value ?? 0
    return [0, Math.max(max * 1.15, floor, max >= limit * 0.4 ? limit * 1.08 : 0)]
  }
  const barPaths = props.bars ? uPlot.paths.bars?.({ size: [0.7, 24], gap: 1 }) : undefined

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
      y: { range: percent ? [0, 100] : yRange(kind === 'rate' ? 1024 : kind === 'count' ? 4 : 1) },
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
        if (s.dash) line.dash = s.dash
        if (barPaths) {
          line.paths = barPaths
          line.width = 0
          line.fill = withAlpha(colors[i], 0.8)
        } else if (props.series.length === 1) {
          // An area wash only when it cannot overlap another series.
          line.fill = withAlpha(colors[i], 0.1)
        }
        return line
      }),
    ],
    hooks: {
      drawClear: [
        (u) => {
          const { ctx, bbox } = u
          for (const m of props.marks ?? []) {
            const x = Math.round(u.valToPos(m.t, 'x', true))
            if (x < bbox.left || x > bbox.left + bbox.width) continue
            ctx.save()
            ctx.strokeStyle = cssVar(m.color)
            ctx.lineWidth = Math.max(1, Math.round(uPlot.pxRatio))
            ctx.setLineDash([4 * uPlot.pxRatio, 3 * uPlot.pxRatio])
            ctx.beginPath()
            ctx.moveTo(x, bbox.top)
            ctx.lineTo(x, bbox.top + bbox.height)
            ctx.stroke()
            ctx.restore()
          }
          if (props.limit) {
            const y = Math.round(u.valToPos(props.limit.value, 'y', true))
            if (y >= bbox.top && y <= bbox.top + bbox.height) {
              ctx.save()
              ctx.strokeStyle = cssVar('--danger-solid')
              ctx.lineWidth = Math.max(1, Math.round(uPlot.pxRatio))
              ctx.beginPath()
              ctx.moveTo(bbox.left, y)
              ctx.lineTo(bbox.left + bbox.width, y)
              ctx.stroke()
              ctx.restore()
            }
          }
        },
      ],
      setCursor: [
        (u) => {
          const idx = u.cursor.idx
          hoverIdx.value = idx === undefined ? null : idx
        },
      ],
    },
  }

  plot = new uPlot(opts, aligned(), el)
  plot.over.addEventListener('click', pick)
}

function pick(e?: MouseEvent): void {
  // where the click is, also when no move came before it (a tap)
  const i = e && plot ? plot.posToIdx(e.clientX - plot.over.getBoundingClientRect().left) : hoverIdx.value
  if (props.pickable && i !== null && props.time[i] !== undefined) emit('pick', props.time[i])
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
  if (props.pickable && e.key === 'Enter' && hoverIdx.value !== null) {
    e.preventDefault()
    pick()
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
  () => [props.time, props.series, props.marks] as const,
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
        <span
          class="chart-swatch"
          :class="{ 'is-dashed': s.dash, 'is-bar': bars }"
          :style="{ '--swatch': `var(${s.color})` }"
          aria-hidden="true"
        />
        <span class="chart-key-label">{{ s.label }}</span>
        <span class="chart-key-value">{{ hasData ? formatValue(s.data[shownIdx]) : '–' }}</span>
      </span>
      <span v-if="limit" class="chart-key">
        <span class="chart-swatch" :style="{ '--swatch': 'var(--danger-solid)' }" aria-hidden="true" />
        <span class="chart-key-label">{{ limit.label }}</span>
      </span>
      <span v-if="nearMarks" class="chart-mark">{{ nearMarks }}</span>
    </figcaption>
    <div
      class="chart-plot"
      :class="{ 'is-pickable': pickable }"
      role="group"
      tabindex="0"
      :aria-label="`${label}. Dùng phím mũi tên trái, phải để xem giá trị theo thời gian${pickable ? ', phím Enter để chọn thời điểm đó' : ''}.`"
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
  background: var(--swatch);
}
.chart-swatch.is-dashed {
  border-radius: 0;
  background: repeating-linear-gradient(90deg, var(--swatch) 0 4px, transparent 4px 6px);
}
.chart-swatch.is-bar {
  width: 9px;
  height: 9px;
}
.chart-key-value {
  min-width: 5.5em;
  font-weight: 600;
  color: var(--text);
  font-variant-numeric: tabular-nums;
}
/* takes what is left of the line, so nothing moves under the cursor */
.chart-mark {
  flex: 1 1 0;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  text-align: right;
  color: var(--text);
}
.chart-plot {
  position: relative;
  width: 100%;
  height: 208px;
  overflow: hidden;
  border-radius: var(--radius-sm);
}
.chart-plot.is-pickable :deep(.u-over) {
  cursor: pointer;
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
