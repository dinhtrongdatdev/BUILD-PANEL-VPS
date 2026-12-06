<script setup lang="ts">
withDefaults(defineProps<{ tone?: 'neutral' | 'accent' | 'ok' | 'warn' | 'danger' }>(), { tone: 'neutral' })
</script>

<template>
  <span class="badge" :class="`badge-${tone}`"><slot /></span>
</template>
