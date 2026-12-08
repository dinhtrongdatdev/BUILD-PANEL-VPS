<script setup lang="ts">
import { computed, reactive, ref, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { toast } from '../../state/toast'
import { duration } from '../../utils/format'
import { addrError, canonicalAddr } from './net'

// "Chặn IP": blocks one address on every port for a while. The ban then
// shows in the list of banned addresses, where it can be lifted.
const props = defineProps<{ open: boolean; yourIp: string }>()
const emit = defineEmits<{ close: []; banned: [ip: string] }>()

const HOURS_MAX = 8760
const REASON_MAX = 120
const PRESETS = [
  { hours: 1, label: '1 giờ' },
  { hours: 24, label: '24 giờ' },
  { hours: 168, label: '7 ngày' },
  { hours: 720, label: '30 ngày' },
]

const form = reactive({ ip: '', hours: 24, reason: '' })
const errs = reactive({ ip: '', hours: '' })
const busy = ref(false)
const error = ref('')
const formEl = ref<HTMLFormElement | null>(null)
const presetsId = useId()

watch(
  () => props.open,
  (open) => {
    if (!open) return
    Object.assign(form, { ip: '', hours: 24, reason: '' })
    Object.assign(errs, { ip: '', hours: '' })
    error.value = ''
    busy.value = false
  },
)

const span = computed(() =>
  Number.isInteger(form.hours) && form.hours >= 1 && form.hours <= HOURS_MAX ? duration(form.hours * 3600) : '',
)

function validate(): boolean {
  errs.ip = addrError(form.ip)
  if (!errs.ip && props.yourIp && canonicalAddr(form.ip) === canonicalAddr(props.yourIp)) {
    errs.ip = 'Đây là IP của bạn: chặn nó sẽ khóa bạn khỏi máy chủ.'
  }
  errs.hours =
    Number.isInteger(form.hours) && form.hours >= 1 && form.hours <= HOURS_MAX
      ? ''
      : `Thời gian chặn từ 1 đến ${HOURS_MAX} giờ (1 năm).`
  return !errs.ip && !errs.hours
}

async function submit(): Promise<void> {
  if (busy.value) return
  error.value = ''
  if (!validate()) {
    formEl.value?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
    return
  }
  const ip = canonicalAddr(form.ip) ?? form.ip.trim()
  busy.value = true
  try {
    await api.firewallBan({ ip, hours: form.hours, reason: form.reason.trim() })
    toast.success(`Đã chặn ${ip} trong ${duration(form.hours * 3600)}`)
    emit('banned', ip)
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
  <BaseModal :open="open" title="Chặn IP" size="md" :dismissible="!busy" :close-on-backdrop="false" @close="close">
    <p class="modal-text">
      Địa chỉ bị chặn không kết nối được tới bất kỳ port nào của máy chủ (website, SSH, panel) cho tới khi hết hạn hoặc
      được gỡ chặn.
    </p>
    <form ref="formEl" class="form" novalidate @submit.prevent="submit">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <FormField v-slot="f" label="Địa chỉ IP" :error="errs.ip" :hint="yourIp ? `IP của bạn: ${yourIp}` : undefined">
        <input
          :id="f.id"
          v-model="form.ip"
          class="input mono"
          type="text"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          placeholder="203.0.113.7"
          data-autofocus
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @keydown.enter.prevent="submit"
        />
      </FormField>
      <div class="field">
        <span :id="presetsId" class="field-label">Chặn trong</span>
        <div class="ban-time">
          <div class="seg" role="group" :aria-labelledby="presetsId">
            <button
              v-for="p in PRESETS"
              :key="p.hours"
              type="button"
              class="seg-btn"
              :aria-pressed="form.hours === p.hours"
              @click="form.hours = p.hours"
            >
              {{ p.label }}
            </button>
          </div>
        </div>
      </div>
      <FormField
        v-slot="f"
        label="Số giờ"
        :error="errs.hours"
        :hint="span ? `Hết hạn sau ${span}. Tối đa ${HOURS_MAX} giờ (1 năm).` : `Từ 1 đến ${HOURS_MAX} giờ.`"
      >
        <input
          :id="f.id"
          v-model.number="form.hours"
          class="input hours"
          type="number"
          min="1"
          :max="HOURS_MAX"
          step="1"
          inputmode="numeric"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @keydown.enter.prevent="submit"
        />
      </FormField>
      <FormField v-slot="f" label="Lý do (không bắt buộc)">
        <input
          :id="f.id"
          v-model="form.reason"
          class="input"
          type="text"
          autocomplete="off"
          :maxlength="REASON_MAX"
          placeholder="Ví dụ: dò mật khẩu, spam"
          :aria-describedby="f.describedby"
          @keydown.enter.prevent="submit"
        />
      </FormField>
    </form>
    <template #footer>
      <BaseButton :disabled="busy" @click="close">Huỷ</BaseButton>
      <BaseButton variant="danger" :loading="busy" @click="submit">Chặn IP</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.ban-time {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.hours {
  max-width: 160px;
}
</style>
