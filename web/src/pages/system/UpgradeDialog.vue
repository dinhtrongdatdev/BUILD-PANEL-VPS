<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../../api'
import { ApiError, errorMessage, isHandled } from '../../api/http'
import type { SystemUpdates } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import { num } from '../../utils/format'

// Confirms an upgrade (security fixes only, or everything) and starts it. The
// server asks for 2FA (the API layer prompts); a cancelled prompt leaves the
// dialog open. A refusal (an upgrade or a package download already running)
// asks the page to read the status again.
const props = defineProps<{ mode: 'security' | 'all' | ''; status: SystemUpdates }>()
const emit = defineEmits<{ close: []; started: [mode: 'security' | 'all']; refresh: [] }>()

const busy = ref(false)
const error = ref('')
/** the mode on show, kept while the dialog fades out */
const shown = ref<'security' | 'all'>('security')

watch(
  () => props.mode,
  (m) => {
    if (!m) return
    shown.value = m
    busy.value = false
    error.value = ''
  },
  { immediate: true },
)

const all = computed(() => shown.value === 'all')
const count = computed(() => (all.value ? props.status.total : props.status.security))
const title = computed(() =>
  all.value ? `Cập nhật tất cả ${num(count.value)} gói?` : `Cài ${num(count.value)} bản vá bảo mật?`,
)

async function start(): Promise<void> {
  const mode = props.mode
  if (!mode || busy.value) return
  busy.value = true
  error.value = ''
  try {
    await api.systemUpgrade(mode === 'security')
    emit('started', mode)
  } catch (e) {
    if (isHandled(e)) return
    error.value = errorMessage(e)
    if (e instanceof ApiError && (e.status === 400 || e.status === 409)) emit('refresh')
  } finally {
    busy.value = false
  }
}

function close(): void {
  if (!busy.value) emit('close')
}
</script>

<template>
  <BaseModal :open="!!mode" :title="title" size="md" :dismissible="!busy" :close-on-backdrop="false" @close="close">
    <!-- a wrapper: .modal-body turns its direct <div> children into grids, AlertBox included -->
    <div class="ud">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <p class="modal-text">
        <template v-if="all">
          Cài bản mới của mọi gói có bản cập nhật (gồm cả bản vá bảo mật), rồi dọn các gói không còn cần (thường là
          kernel cũ).
        </template>
        <template v-else>Chỉ cài các bản vá từ kho bảo mật của Ubuntu; các gói khác giữ nguyên phiên bản.</template>
      </p>
      <ul class="will">
        <li>
          Trong lúc cài, các dịch vụ như nginx, MariaDB, Redis hoặc SSH có thể khởi động lại trong vài giây: website và
          ứng dụng có thể gián đoạn thoáng qua.
        </li>
        <li>
          Panel vẫn hoạt động. Nếu chính panel được khởi động lại, trang này mất kết nối vài giây rồi tự theo dõi tiếp;
          việc cập nhật vẫn chạy trên máy chủ.
        </li>
        <li>Nếu có kernel mới, cần khởi động lại VPS sau khi cài xong để dùng nó.</li>
      </ul>
      <AlertBox v-if="all && status.removals.length" tone="warn">
        <p>
          <strong>Cập nhật tất cả sẽ gỡ bỏ {{ num(status.removals.length) }} gói:</strong>
        </p>
        <ul class="removals">
          <li v-for="r in status.removals" :key="r">{{ r }}</li>
        </ul>
        <p class="removals-note">
          Thường là kernel cũ hoặc gói được thay bằng gói khác. Nếu trong đó có gói bạn đang dùng, hãy chọn “Cài bản vá
          bảo mật” thay vì cập nhật tất cả.
        </p>
      </AlertBox>
    </div>
    <template #footer>
      <BaseButton :disabled="busy" @click="close">Huỷ</BaseButton>
      <BaseButton variant="primary" :loading="busy" data-autofocus @click="start">
        {{ all ? `Cập nhật ${num(count)} gói` : `Cài ${num(count)} bản vá` }}
      </BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.will {
  display: grid;
  gap: 4px;
  margin: 0;
  padding-left: 20px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.removals {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 6px;
  max-height: 140px;
  margin: 6px 0;
  padding: 0;
  overflow-y: auto;
  list-style: none;
}
.removals li {
  padding: 1px 6px;
  border: 1px solid var(--warn-border);
  border-radius: var(--radius-sm);
  background: var(--surface);
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
.removals-note {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
</style>
