<script setup lang="ts">
import { ref, watch } from 'vue'
import type { Job } from '../../api/types'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import JobLog from './JobLog.vue'

// A background job (backup, restore, import) followed in a dialog. Closing it
// while the job runs only stops watching: the job carries on on the server.
const props = defineProps<{ job: Job | null }>()
const emit = defineEmits<{ close: []; finished: [job: Job] }>()

const state = ref('')

watch(
  () => props.job?.id,
  () => {
    state.value = props.job?.state ?? ''
  },
  { immediate: true },
)

function onFinished(j: Job): void {
  state.value = j.state
  emit('finished', j)
}
</script>

<template>
  <BaseModal :open="!!job" :title="job?.title || 'Tác vụ'" size="lg" :close-on-backdrop="false" @close="emit('close')">
    <JobLog v-if="job" :key="job.id" :job="job" :show-title="false" @finished="onFinished" />
    <p v-if="state === 'running'" class="modal-text job-note">
      Có thể đóng cửa sổ này: tác vụ vẫn tiếp tục chạy trên máy chủ.
    </p>
    <template #footer>
      <BaseButton v-if="state === 'running'" @click="emit('close')">Đóng</BaseButton>
      <BaseButton v-else variant="primary" data-autofocus @click="emit('close')">Xong</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.job-note {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
</style>
