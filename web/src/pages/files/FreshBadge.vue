<script setup lang="ts">
import { computed } from 'vue'
import { FRESH_LABEL, FRESH_TITLE, freshKind } from './fresh'

// "Mới", "Đã ghi đè", "Có file mới": what just happened to an entry.
const props = defineProps<{ path: string }>()
const kind = computed(() => freshKind(props.path))
</script>

<template>
  <span v-if="kind" class="badge fresh" :class="kind === 'replaced' ? 'badge-warn' : 'badge-ok'" :title="FRESH_TITLE[kind]">
    {{ FRESH_LABEL[kind] }}
  </span>
</template>

<style scoped>
.fresh {
  flex: none;
  padding: 1px 7px;
}
</style>
