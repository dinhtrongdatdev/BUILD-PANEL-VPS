<script setup lang="ts">
// The name, drawn in the round strokes of the mark beside it. `height` is
// that of a capital letter; the ink is the colour of the text around it.
withDefaults(defineProps<{ height?: number }>(), { height: 14 })
</script>

<template>
  <svg
    class="brand-word"
    :height="height"
    :width="(height * 102) / 23.4"
    viewBox="0 2.3 102 23.4"
    role="img"
    aria-label="VPanel"
    focusable="false"
  >
    <path
      d="M2 4l7.7 20L17.4 4M24.5 24V4h6.6a5.9 5.9 0 0 1 0 11.8h-6.6M54.5 10v14M40.5 17a7 7 0 1 0 14 0a7 7 0 1 0-14 0M61.5 24V10M61.5 16a6 6 0 0 1 12 0v8M80 17h14a7 7 0 1 0-2.2 5.1M100 4v20"
      fill="none"
      stroke="currentColor"
      stroke-width="3.6"
      stroke-linecap="round"
      stroke-linejoin="round"
    />
  </svg>
</template>
