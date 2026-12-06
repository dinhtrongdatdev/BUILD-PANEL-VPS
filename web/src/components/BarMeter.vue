<script setup lang="ts">
import { computed } from 'vue'
import { level } from '../utils/format'

// Decorative bar: the value it shows is always printed as text next to it.
const props = defineProps<{ value: number }>()
const clamped = computed(() => (Number.isFinite(props.value) ? Math.min(100, Math.max(0, props.value)) : 0))
</script>

<template>
  <div class="bar meter" :class="`is-${level(clamped)}`" aria-hidden="true">
    <div class="bar-fill" :style="{ width: `${clamped}%` }" />
  </div>
</template>

<style scoped>
.bar {
  height: 6px;
  border-radius: 3px;
  background: var(--meter-track);
  overflow: hidden;
}
.bar-fill {
  height: 100%;
  min-width: 2px;
  border-radius: 3px;
  background: var(--meter-fill);
  transition: width 0.4s ease, background-color 0.2s ease;
}
</style>
