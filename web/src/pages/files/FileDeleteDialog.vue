<script setup lang="ts">
import { ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { FileEntry } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import { TRASH_DAYS } from './paths'

// "Xóa": to the recycle bin by default, for good when the box is ticked
// (the page ticks it when the delete button was shift-clicked).
const props = defineProps<{ open: boolean; entries: FileEntry[]; permanent?: boolean }>()
const emit = defineEmits<{ close: []; done: [permanent: boolean] }>()

const SHOWN = 6
const forGood = ref(false)
const busy = ref(false)
const error = ref('')

watch(
  () => props.open,
  (open) => {
    if (!open) return
    forGood.value = !!props.permanent
    busy.value = false
    error.value = ''
  },
)

async function submit(): Promise<void> {
  if (busy.value || props.entries.length === 0) return
  busy.value = true
  error.value = ''
  try {
    await api.fileDelete(
      props.entries.map((e) => e.path),
      forGood.value,
    )
    emit('done', forGood.value)
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

function close(): void {
  if (!busy.value) emit('close')
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="entries.length === 1 ? `Xóa “${entries[0].name}”?` : `Xóa ${entries.length} mục?`"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="close"
  >
    <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
    <ul v-if="entries.length > 1" class="del-list">
      <li v-for="e in entries.slice(0, SHOWN)" :key="e.path">{{ e.name }}{{ e.type === 'dir' ? '/' : '' }}</li>
      <li v-if="entries.length > SHOWN" class="del-more">… và {{ entries.length - SHOWN }} mục khác</li>
    </ul>
    <p class="modal-text">
      {{
        forGood
          ? 'Các mục này sẽ bị xóa hẳn, không vào thùng rác và không khôi phục được.'
          : `Các mục được chuyển vào thùng rác và giữ ${TRASH_DAYS} ngày; trong thời gian đó bạn khôi phục lại được.`
      }}
    </p>
    <label class="check">
      <input v-model="forGood" type="checkbox" :disabled="busy" />
      <span>Xóa vĩnh viễn (không vào thùng rác)</span>
    </label>
    <template #footer>
      <BaseButton data-autofocus :disabled="busy" @click="close">Huỷ</BaseButton>
      <BaseButton variant="danger" :loading="busy" @click="submit">
        {{ forGood ? 'Xóa vĩnh viễn' : 'Chuyển vào thùng rác' }}
      </BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.del-list {
  display: grid;
  gap: 2px;
  max-height: 180px;
  margin: 0;
  padding-left: 20px;
  overflow-y: auto;
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
.del-more {
  font-family: var(--font-sans);
  color: var(--text-2);
  list-style: none;
}
</style>
