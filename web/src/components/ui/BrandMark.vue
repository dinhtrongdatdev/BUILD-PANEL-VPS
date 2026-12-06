<script setup lang="ts">
withDefaults(defineProps<{ size?: number }>(), { size: 24 })
</script>

<template>
  <svg class="brand-mark" :width="size" :height="size" viewBox="0 0 32 32" aria-hidden="true" focusable="false">
    <rect class="brand-mark-bg" width="32" height="32" rx="7" />
    <path
      class="brand-mark-fg"
      d="M9 10l7 13 7-13"
      fill="none"
      stroke-width="3.2"
      stroke-linecap="round"
      stroke-linejoin="round"
    />
  </svg>
</template>
