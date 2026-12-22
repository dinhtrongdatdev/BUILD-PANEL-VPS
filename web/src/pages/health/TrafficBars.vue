<script setup lang="ts">
import { computed } from 'vue'
import { clock, num } from '../../utils/format'

// Requests per minute as bars, the 5xx part of each in the danger colour.
// Small (a table cell) or large (the website's dialog, with times below and
// a tooltip on every minute).
const props = defineProps<{
  series: number[]
  err5: number[]
  /** Unix seconds of the last (current) minute */
  end: number
  large?: boolean
}>()

const W = computed(() => (props.large ? 640 : 120))
const H = computed(() => (props.large ? 150 : 26))
const top = computed(() => Math.max(1, ...props.series))
const step = computed(() => W.value / Math.max(1, props.series.length))
const gap = computed(() => (step.value >= 6 ? 2 : step.value >= 3 ? 1 : 0))

const bars = computed(() =>
  props.series.map((n, i) => {
    const h = n > 0 ? Math.max(1.5, (n / top.value) * (H.value - 2)) : 0
    const e = Math.min(n, props.err5[i] ?? 0)
    const eh = n > 0 ? (e / n) * h : 0
    const at = props.end - (props.series.length - 1 - i) * 60
    // wide bars read as blocks: at most 28 wide, centred in their minute
    const w = Math.min(28, Math.max(0.5, step.value - gap.value))
    return { x: i * step.value + (step.value - w) / 2, w, h, eh, n, e, at }
  }),
)
const ticks = computed(() => {
  if (!props.large) return []
  const every = props.series.length > 20 ? 10 : props.series.length > 5 ? 5 : 1
  return bars.value.filter((_, i) => (props.series.length - 1 - i) % every === 0)
})
const label = computed(() => {
  const total = props.series.reduce((a, b) => a + b, 0)
  return `${num(total)} request trong ${props.series.length} phút, nhiều nhất ${num(top.value)} trong một phút`
})
</script>

<template>
  <svg class="bars" :class="{ large }" :viewBox="`0 0 ${W} ${H + (large ? 18 : 0)}`" :width="large ? '100%' : W"
    :height="large ? undefined : H" role="img" :aria-label="label">
    <line v-if="large" class="base" x1="0" :x2="W" :y1="H" :y2="H" />
    <g v-for="b in bars" :key="b.at">
      <rect v-if="large" class="hit" :x="b.x + b.w / 2 - step / 2" y="0" :width="step" :height="H">
        <title>{{ clock(b.at) }} · {{ num(b.n) }} request{{ b.e ? `, ${num(b.e)} lỗi 5xx` : '' }}</title>
      </rect>
      <rect v-if="b.h" class="req" :x="b.x" :y="H - b.h" :width="b.w" :height="b.h - b.eh" :rx="large ? 2 : 0" />
      <rect v-if="b.eh" class="err" :x="b.x" :y="H - b.eh" :width="b.w" :height="b.eh" />
    </g>
    <text v-for="t in ticks" :key="`t${t.at}`" class="tick" :x="t.x + t.w / 2" :y="H + 13" text-anchor="middle">
      {{ clock(t.at) }}
    </text>
  </svg>
</template>

<style scoped>
.bars {
  display: block;
  overflow: visible;
}
.req {
  fill: var(--accent);
  opacity: 0.85;
}
.err {
  fill: var(--danger);
}
.base {
  stroke: var(--border-strong);
  stroke-width: 1;
}
.hit {
  fill: transparent;
}
.large g:hover .req {
  opacity: 1;
}
.large g:hover .hit {
  fill: var(--surface-2);
}
.tick {
  fill: var(--text-3);
  font-size: 10px;
}
</style>
