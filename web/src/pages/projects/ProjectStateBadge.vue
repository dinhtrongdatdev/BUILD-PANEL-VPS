<script setup lang="ts">
import { computed } from 'vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import { stateInfo } from './shared'

const props = defineProps<{ state: string }>()
const info = computed(() => stateInfo(props.state))
</script>

<template>
  <BaseBadge :tone="info.tone">
    <span class="state-dot" aria-hidden="true" />
    {{ info.label }}
  </BaseBadge>
</template>

<style scoped>
.state-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}
</style>
