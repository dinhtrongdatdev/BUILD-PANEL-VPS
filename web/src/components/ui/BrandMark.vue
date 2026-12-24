<script setup lang="ts">
withDefaults(defineProps<{ size?: number }>(), { size: 24 })
</script>

<template>
  <svg class="brand-mark" :width="size" :height="size" viewBox="0 0 32 32" aria-hidden="true" focusable="false">
    <rect class="brand-mark-bg" width="32" height="32" rx="8" />
    <path
      class="brand-mark-fg"
      d="M7.6 9l7.6 14.2l4.6-8.4"
      fill="none"
      stroke-width="3.8"
      stroke-linecap="round"
      stroke-linejoin="round"
    />
    <circle class="brand-mark-dot" cx="23.7" cy="8.9" r="3.6" />
  </svg>
</template>
