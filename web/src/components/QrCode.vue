<script setup lang="ts">
import qrcode from 'qrcode-generator'
import { onMounted, ref, watch } from 'vue'

// Draws the QR code on a <canvas> (no remote image, no innerHTML). Always
// black on white with a quiet zone, so it scans in the dark theme too.
const props = withDefaults(defineProps<{ value: string; size?: number; label?: string }>(), {
  size: 184,
  label: 'Mã QR',
})

const canvas = ref<HTMLCanvasElement | null>(null)
const QUIET = 4

function draw(): void {
  const el = canvas.value
  if (!el || !props.value) return
  const qr = qrcode(0, 'M')
  qr.addData(props.value)
  qr.make()
  const modules = qr.getModuleCount()
  const total = modules + QUIET * 2
  const dpr = Math.min(3, Math.max(1, window.devicePixelRatio || 1))
  const cell = Math.max(1, Math.floor((props.size * dpr) / total))
  el.width = total * cell
  el.height = total * cell
  const ctx = el.getContext('2d')
  if (!ctx) return
  ctx.fillStyle = '#ffffff'
  ctx.fillRect(0, 0, el.width, el.height)
  ctx.fillStyle = '#000000'
  for (let r = 0; r < modules; r++) {
    for (let c = 0; c < modules; c++) {
      if (qr.isDark(r, c)) ctx.fillRect((c + QUIET) * cell, (r + QUIET) * cell, cell, cell)
    }
  }
}

onMounted(draw)
watch(() => [props.value, props.size], draw)
</script>

<template>
  <canvas
    ref="canvas"
    class="qr"
    role="img"
    :aria-label="label"
    :style="{ width: `${size}px`, height: `${size}px` }"
  />
</template>

<style scoped>
.qr {
  display: block;
  background: #fff;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  image-rendering: pixelated;
}
</style>
