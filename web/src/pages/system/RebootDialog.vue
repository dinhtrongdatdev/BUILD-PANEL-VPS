<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import { api } from '../../api'
import { ApiError, errorMessage, isHandled } from '../../api/http'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { clock, nowSec } from '../../utils/format'
import { REBOOT_DELAYS } from './shared'

// Restarting the VPS, now or in 1-60 minutes, confirmed by typing the
// server's hostname (so the right VPS is restarted when several are managed);
// without a known hostname, the words "khởi động lại". The server asks for
// 2FA (the API layer prompts); a cancelled prompt leaves the dialog open.
const props = defineProps<{
  /** null = closed; otherwise the delay preselected, in seconds */
  delay: number | null
  hostname: string
}>()
const emit = defineEmits<{
  close: []
  /** `at`: when the server said it will happen (0 = it did not say) */
  done: [delaySec: number, at: number]
  /** the server refused (an upgrade is running…): read the status again */
  refresh: []
}>()

const chosen = ref(0)
const typed = ref('')
const busy = ref(false)
const error = ref('')
const field = ref<HTMLInputElement | null>(null)
const whenId = useId()

watch(
  () => props.delay,
  (d) => {
    if (d === null) return
    chosen.value = d
    typed.value = ''
    busy.value = false
    error.value = ''
  },
  { immediate: true },
)

const word = computed(() => props.hostname.trim() || 'khởi động lại')
const norm = (s: string): string => s.normalize('NFC').trim().toLowerCase()
const matches = computed(() => norm(typed.value) === norm(word.value))
const later = computed(() => chosen.value > 0)
const label = computed(() => REBOOT_DELAYS.find((d) => d.sec === chosen.value)?.label ?? '')

async function submit(): Promise<void> {
  if (busy.value || props.delay === null) return
  if (!matches.value) {
    error.value = `Gõ đúng “${word.value}” để xác nhận.`
    field.value?.focus()
    return
  }
  const delay = chosen.value
  busy.value = true
  error.value = ''
  try {
    const at = await api.systemReboot(delay)
    emit('done', delay, at)
  } catch (e) {
    if (isHandled(e)) return
    error.value = errorMessage(e)
    if (e instanceof ApiError && (e.status === 400 || e.status === 409)) emit('refresh')
    await nextTick()
    field.value?.focus()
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
    :open="delay !== null"
    title="Khởi động lại VPS?"
    size="md"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="close"
  >
    <form class="rform" novalidate @submit.prevent="submit">
      <div class="field">
        <span :id="whenId" class="field-label">Khi nào</span>
        <div class="seg" role="group" :aria-labelledby="whenId">
          <button
            v-for="d in REBOOT_DELAYS"
            :key="d.sec"
            type="button"
            class="seg-btn"
            :aria-pressed="chosen === d.sec"
            :disabled="busy"
            @click="chosen = d.sec"
          >
            {{ d.label }}
          </button>
        </div>
      </div>

      <p class="modal-text">
        <template v-if="later">
          VPS sẽ khởi động lại sau {{ label }} (khoảng {{ clock(nowSec() + chosen) }}). Trước lúc đó có thể hủy hẹn giờ
          trên trang này.
        </template>
        <template v-else>VPS sẽ khởi động lại sau vài giây.</template>
      </p>
      <ul class="will">
        <li>Các phiên SSH bị ngắt; website, ứng dụng và panel không truy cập được trong khoảng 1–2 phút.</li>
        <li>
          Các dịch vụ của panel, website (nginx), MariaDB, Redis và các Go project tự chạy lại sau khi VPS khởi động
          xong.
        </li>
        <li v-if="!later">Trang này chờ VPS chạy lại rồi tự tải lại; phiên đăng nhập vẫn giữ nguyên.</li>
      </ul>

      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <FormField
        v-slot="f"
        :label="hostname.trim() ? `Gõ tên máy chủ “${word}” để xác nhận` : `Gõ “${word}” để xác nhận`"
      >
        <input
          :id="f.id"
          ref="field"
          v-model="typed"
          class="input confirm-word"
          type="text"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          :aria-describedby="f.describedby"
        />
      </FormField>
    </form>
    <template #footer>
      <BaseButton :disabled="busy" @click="close">Huỷ</BaseButton>
      <BaseButton variant="danger" :loading="busy" :disabled="!matches" @click="submit">
        {{ later ? `Hẹn khởi động lại sau ${label}` : 'Khởi động lại ngay' }}
      </BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.rform {
  display: grid;
  gap: 12px;
}
.will {
  display: grid;
  gap: 4px;
  margin: 0;
  padding-left: 20px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.confirm-word {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.seg-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
</style>
