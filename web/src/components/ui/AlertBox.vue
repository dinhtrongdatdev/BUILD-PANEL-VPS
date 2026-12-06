<script setup lang="ts">
import { computed } from 'vue'
import AppIcon from './AppIcon.vue'
import type { IconName } from './icons'

const props = withDefaults(defineProps<{ tone?: 'info' | 'ok' | 'warn' | 'danger' }>(), { tone: 'info' })

const icon = computed<IconName>(
  () => (({ info: 'info', ok: 'check-circle', warn: 'alert', danger: 'x-circle' }) as const)[props.tone],
)
</script>

<template>
  <div class="alert" :class="`alert-${tone}`" :role="tone === 'danger' || tone === 'warn' ? 'alert' : 'status'">
    <AppIcon :name="icon" :size="16" />
    <div class="alert-body"><slot /></div>
  </div>
</template>
