<script setup lang="ts">
import AppIcon from './AppIcon.vue'
import type { IconName } from './icons'

withDefaults(defineProps<{ title: string; icon?: IconName }>(), { icon: 'info' })
</script>

<template>
  <div class="empty">
    <AppIcon :name="icon" :size="28" />
    <p class="empty-title">{{ title }}</p>
    <p v-if="$slots.default" class="empty-desc"><slot /></p>
    <div v-if="$slots.actions" class="empty-actions"><slot name="actions" /></div>
  </div>
</template>
