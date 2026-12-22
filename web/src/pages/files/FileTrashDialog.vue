<script setup lang="ts">
import { ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { TrashItem } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import FileIcon from './FileIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import { bytes, dateTime } from '../../utils/format'
import { shownPath, TRASH_DAYS } from './paths'

// "Thùng rác": what "Xóa" put aside; restore to where it was, or delete for good.
const props = defineProps<{ open: boolean }>()
const emit = defineEmits<{ close: []; restored: [dir: string] }>()

const items = shallowRef<TrashItem[] | null>(null)
const error = ref('')
/** id of the row being worked on, "*" while the bin is emptied */
const busy = ref('')

async function load(): Promise<void> {
  try {
    items.value = (await api.trash()).sort((a, b) => b.deleted - a.deleted)
    error.value = ''
  } catch (e) {
    if (isHandled(e)) return
    if (items.value) toastError(e)
    else error.value = errorMessage(e)
  }
}

watch(
  () => props.open,
  (open) => {
    if (!open) return
    items.value = null
    error.value = ''
    busy.value = ''
    void load()
  },
)

async function restore(item: TrashItem): Promise<void> {
  if (busy.value) return
  busy.value = item.id
  try {
    await api.trashRestore(item.id)
    toast.success(`Đã khôi phục ${item.name} về ${shownPath(item.orig_dir)}`)
    emit('restored', item.orig_dir)
    await load()
  } catch (e) {
    // code "exists": something now occupies the original path; the message says so
    toastError(e)
  } finally {
    busy.value = ''
  }
}

async function purge(item: TrashItem): Promise<void> {
  if (busy.value) return
  const ok = await confirmDialog({
    title: 'Xóa vĩnh viễn',
    message: `Xóa hẳn “${item.name}” khỏi thùng rác? Không khôi phục được nữa.`,
    confirmText: 'Xóa vĩnh viễn',
    danger: true,
  })
  if (!ok) return
  busy.value = item.id
  try {
    await api.trashPurge(item.id)
    await load()
  } catch (e) {
    toastError(e)
  } finally {
    busy.value = ''
  }
}

async function empty(): Promise<void> {
  if (busy.value || !items.value?.length) return
  const ok = await confirmDialog({
    title: 'Dọn sạch thùng rác',
    message: `Xóa hẳn cả ${items.value.length} mục trong thùng rác? Không khôi phục được nữa.`,
    confirmText: 'Dọn sạch',
    danger: true,
  })
  if (!ok) return
  busy.value = '*'
  try {
    await api.trashPurge('')
    toast.success('Đã dọn sạch thùng rác')
    await load()
  } catch (e) {
    toastError(e)
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <BaseModal :open="open" title="Thùng rác" size="lg" @close="emit('close')">
    <p class="modal-text">
      Các mục đã xóa được giữ ở đây {{ TRASH_DAYS }} ngày rồi tự động bị xóa hẳn. Khôi phục sẽ đưa mục về đúng thư mục
      cũ.
    </p>

    <EmptyState v-if="!items && error" icon="alert" title="Không tải được thùng rác">
      {{ error }}
      <template #actions><BaseButton @click="load">Thử lại</BaseButton></template>
    </EmptyState>
    <EmptyState v-else-if="items && items.length === 0" icon="trash" title="Thùng rác trống" />
    <div v-else class="table-wrap trash-wrap">
      <table class="table">
        <thead>
          <tr>
            <th scope="col">Tên</th>
            <th scope="col">Thư mục cũ</th>
            <th scope="col" class="is-num">Kích thước</th>
            <th scope="col">Đã xóa lúc</th>
            <th scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
          </tr>
        </thead>
        <tbody>
          <template v-if="items">
            <tr v-for="t in items" :key="t.id">
              <td class="is-strong trash-name">
                <FileIcon :name="t.name" :type="t.type" :size="16" />
                {{ t.name }}
              </td>
              <td class="is-mono trash-dir">{{ shownPath(t.orig_dir) }}</td>
              <td class="is-num">{{ t.type === 'dir' && !t.size ? '–' : bytes(t.size) }}</td>
              <td class="is-nowrap is-num-left">{{ dateTime(t.deleted) }}</td>
              <td class="is-action">
                <span class="trash-actions">
                  <BaseButton size="sm" :loading="busy === t.id" :disabled="!!busy && busy !== t.id" @click="restore(t)">
                    Khôi phục
                  </BaseButton>
                  <BaseButton size="sm" variant="ghost" :disabled="!!busy" @click="purge(t)">Xóa vĩnh viễn</BaseButton>
                </span>
              </td>
            </tr>
          </template>
          <SkeletonRows v-else :cols="5" :rows="4" />
        </tbody>
      </table>
    </div>

    <template #footer>
      <BaseButton
        variant="danger"
        :loading="busy === '*'"
        :disabled="!items || items.length === 0 || (!!busy && busy !== '*')"
        @click="empty"
      >
        <template #icon><AppIcon name="trash" :size="14" /></template>
        Dọn sạch thùng rác
      </BaseButton>
      <BaseButton data-autofocus @click="emit('close')">Đóng</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.trash-wrap {
  max-height: min(56vh, 460px);
  overflow-y: auto;
  border: 1px solid var(--border);
  border-radius: var(--radius);
}
.trash-name {
  overflow-wrap: anywhere;
}
.trash-name .icon {
  margin-right: 4px;
  color: var(--text-3);
}
.trash-dir {
  min-width: 120px;
  overflow-wrap: anywhere;
}
.trash-actions {
  display: inline-flex;
  gap: 4px;
}
</style>
