<script setup lang="ts">
import { computed } from 'vue'
import { level } from '../utils/format'

// Decorative gauge: the value it shows is always printed as text next to it.
const props = withDefaults(defineProps<{ value: number; size?: number; label?: string }>(), { size: 52 })

const R = 15
const CIRC = 2 * Math.PI * R
const clamped = computed(() => (Number.isFinite(props.value) ? Math.min(100, Math.max(0, props.value)) : 0))
const dash = computed(() => `${(clamped.value / 100) * CIRC} ${CIRC}`)
</script>

<template>
  <div class="ring meter" :class="`is-${level(clamped)}`" :style="{ width: `${size}px`, height: `${size}px` }" aria-hidden="true">
    <svg viewBox="0 0 36 36">
      <circle class="ring-track" cx="18" cy="18" :r="R" />
      <circle
        v-if="clamped >= 0.5"
        class="ring-fill"
        cx="18"
        cy="18"
        :r="R"
        :stroke-dasharray="dash"
        transform="rotate(-90 18 18)"
      />
    </svg>
    <span v-if="label" class="ring-label">{{ label }}</span>
  </div>
</template>

<style scoped>
.ring {
  position: relative;
  flex: none;
}
.ring svg {
  display: block;
  width: 100%;
  height: 100%;
}
.ring circle {
  fill: none;
  stroke-width: 3.5;
}
.ring-track {
  stroke: var(--meter-track);
}
.ring-fill {
  stroke: var(--meter-fill);
  stroke-linecap: round;
  transition: stroke-dasharray 0.4s ease, stroke 0.2s ease;
}
.ring-label {
  position: absolute;
  inset: 0;
  display: grid;
  place-items: center;
  font-size: var(--fs-xs);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  color: var(--text);
}
</style>
