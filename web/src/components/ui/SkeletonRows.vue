<script setup lang="ts">
import SkeletonBlock from './SkeletonBlock.vue'

// Placeholder <tr>s for a table that is loading for the first time.
withDefaults(defineProps<{ cols: number; rows?: number }>(), { rows: 6 })
</script>

<template>
  <tr v-for="r in rows" :key="r" class="skeleton-row" aria-hidden="true">
    <td v-for="c in cols" :key="c"><SkeletonBlock :width="`${45 + ((r * 7 + c * 13) % 45)}%`" /></td>
  </tr>
</template>
