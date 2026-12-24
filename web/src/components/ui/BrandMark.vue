<script setup lang="ts">
withDefaults(defineProps<{ size?: number }>(), { size: 24 })
</script>

<template>
  <svg class="brand-mark" :width="size" :height="size" viewBox="0 0 32 32" aria-hidden="true" focusable="false">
    <rect class="brand-mark-bg" width="32" height="32" rx="8" />
    <path
      class="brand-mark-fg"
      d="M4.5 13.5h4.3L15 24.5L21 7.5l2.3 6h4.2"
      fill="none"
      stroke-width="3"
      stroke-linecap="round"
      stroke-linejoin="round"
    />
  </svg>
</template>
