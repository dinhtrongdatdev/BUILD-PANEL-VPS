<script setup lang="ts">
import { computed } from 'vue'

// A tiny line without axes: the shape of a figure over the chosen time. The
// figure itself stands beside it, so it is hidden from assistive tech.
const props = defineProps<{ data: (number | null)[]; /** top of the scale; omit to fit the data */ max?: number }>()

const W = 100
const H = 26

/** one path per unbroken run of samples, thinned to what the width can show */
const path = computed(() => {
  const n = props.data.length
  if (n < 2) return ''
  const size = Math.max(1, Math.ceil(n / 60))
  const pts: (number | null)[] = []
  for (let i = 0; i < n; i += size) {
    const part = props.data.slice(i, i + size).filter((v): v is number => v !== null)
    pts.push(part.length ? part.reduce((a, b) => a + b, 0) / part.length : null)
  }
  const top = props.max ?? Math.max(...pts.map((v) => v ?? 0), 0.001)
  let d = ''
  let pen = false
  pts.forEach((v, i) => {
    if (v === null) {
      pen = false
      return
    }
    const x = (i / (pts.length - 1)) * W
    const y = H - 1.5 - (Math.min(v, top) / top) * (H - 3)
    d += `${pen ? 'L' : 'M'}${x.toFixed(1)} ${y.toFixed(1)}`
    pen = true
  })
  return d
})
</script>

<template>
  <svg class="spark" :viewBox="`0 0 ${W} ${H}`" preserveAspectRatio="none" aria-hidden="true">
    <path :d="path" />
  </svg>
</template>

<style scoped>
.spark {
  display: block;
  width: 100%;
  height: 26px;
}
.spark path {
  fill: none;
  stroke: var(--chart-1);
  stroke-width: 1.75;
  stroke-linejoin: round;
  vector-effect: non-scaling-stroke;
}
</style>
