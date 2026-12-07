<script setup lang="ts">
import { computed } from 'vue'
import type { Job } from '../../api/types'
import BaseButton from '../../components/ui/BaseButton.vue'
import { useNow } from '../../composables/useNow'
import { duration } from '../../utils/format'
import { jobVerb } from './catalog'

// A job (install, upgrade, uninstall) running on an app: one line with its
// elapsed time and a button that opens its log.
const props = defineProps<{ job: Job }>()
const emit = defineEmits<{ open: [] }>()

const now = useNow(1000)
const elapsed = computed(() => (props.job.started ? duration(Math.max(0, now.value - props.job.started)) : ''))
</script>

<template>
  <div class="jobstrip">
    <span class="spinner jobstrip-spin" aria-hidden="true" />
    <span class="jobstrip-text">
      <span class="jobstrip-title">{{ job.title || jobVerb(job) }}</span>
      <span v-if="elapsed" class="jobstrip-time">{{ jobVerb(job) }} · {{ elapsed }}</span>
    </span>
    <BaseButton size="sm" @click="emit('open')">Xem tiến trình</BaseButton>
  </div>
</template>

<style scoped>
.jobstrip {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  padding: 10px 14px;
  border: 1px solid var(--accent-border);
  border-radius: var(--radius);
  background: var(--accent-soft);
}
.jobstrip-spin {
  flex: none;
  width: 14px;
  height: 14px;
  color: var(--accent);
}
.jobstrip-text {
  flex: 1 1 160px;
  display: grid;
  min-width: 0;
}
.jobstrip-title {
  font-size: var(--fs-sm);
  font-weight: 600;
  color: var(--accent);
  overflow-wrap: anywhere;
}
.jobstrip-time {
  font-size: var(--fs-xs);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
</style>
