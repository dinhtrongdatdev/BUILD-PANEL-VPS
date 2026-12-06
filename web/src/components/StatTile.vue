<script setup lang="ts">
import RingMeter from './RingMeter.vue'
import AppIcon from './ui/AppIcon.vue'
import type { IconName } from './ui/icons'

defineProps<{
  label: string
  icon: IconName
  value: string
  unit?: string
  sub?: string
  /** 0-100, drives the ring; omit for "not applicable" */
  percent?: number
  ringLabel?: string
}>()
</script>

<template>
  <article class="tile">
    <div class="tile-text">
      <p class="tile-label"><AppIcon :name="icon" :size="14" />{{ label }}</p>
      <p class="tile-value">
        {{ value }}<span v-if="unit" class="tile-unit">{{ unit }}</span>
      </p>
      <p v-if="sub" class="tile-sub">{{ sub }}</p>
    </div>
    <RingMeter v-if="percent !== undefined" :value="percent" :label="ringLabel" />
  </article>
</template>

<style scoped>
.tile {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-width: 0;
  padding: 14px 16px;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: var(--radius-lg);
}
.tile-text {
  min-width: 0;
}
.tile-label {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 0;
  font-size: var(--fs-sm);
  font-weight: 500;
  color: var(--text-2);
}
.tile-value {
  margin: 4px 0 2px;
  font-size: var(--fs-2xl);
  font-weight: 600;
  line-height: 1.2;
  letter-spacing: -0.01em;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.tile-unit {
  margin-left: 3px;
  font-size: var(--fs-sm);
  font-weight: 500;
  letter-spacing: 0;
  color: var(--text-2);
}
.tile-sub {
  margin: 0;
  font-size: var(--fs-xs);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
