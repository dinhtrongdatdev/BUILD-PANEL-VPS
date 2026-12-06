<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { api } from '../api'
import { ApiError, errorMessage } from '../api/http'
import { elevateState, settleElevation } from '../state/elevate'
import { session } from '../state/session'
import BaseButton from './ui/BaseButton.vue'
import BaseModal from './ui/BaseModal.vue'
import FormField from './ui/FormField.vue'
import OtpInput from './ui/OtpInput.vue'

// Shown by the API layer when a request answers 403 elevation_required.
// Resolving true makes the API layer retry the original request.
const code = ref('')
const error = ref('')
const busy = ref(false)
const input = ref<InstanceType<typeof OtpInput> | null>(null)

watch(
  () => elevateState.open,
  (open) => {
    if (open) {
      code.value = ''
      error.value = ''
      busy.value = false
    }
  },
)

async function submit(): Promise<void> {
  if (busy.value) return
  if (!/^\d{6}$/.test(code.value)) {
    error.value = 'Mã 2FA gồm 6 chữ số.'
    return
  }
  busy.value = true
  error.value = ''
  try {
    const res = await api.elevate(code.value)
    if (session.user) session.user.elevated_until = res.elevated_until
    settleElevation(true)
  } catch (e) {
    if (e instanceof ApiError && e.silent) {
      // Session expired meanwhile; the app is already heading to /login.
      settleElevation(false)
    } else {
      error.value = errorMessage(e)
      code.value = ''
      await nextTick()
      input.value?.focus()
    }
  } finally {
    busy.value = false
  }
}

function cancel(): void {
  settleElevation(false)
}
</script>

<template>
  <BaseModal
    :open="elevateState.open"
    title="Thao tác nhạy cảm — nhập lại mã 2FA"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="cancel"
  >
    <form novalidate @submit.prevent="submit">
      <p class="modal-text">Nhập mã 6 chữ số từ ứng dụng xác thực để tiếp tục thao tác này.</p>
      <FormField v-slot="f" label="Mã 2FA" :error="error">
        <OtpInput
          :id="f.id"
          ref="input"
          v-model="code"
          autofocus
          :invalid="f.invalid"
          :describedby="f.describedby"
          @complete="submit"
        />
      </FormField>
    </form>
    <template #footer>
      <BaseButton :disabled="busy" @click="cancel">Huỷ</BaseButton>
      <BaseButton variant="primary" :loading="busy" @click="submit">Xác nhận</BaseButton>
    </template>
  </BaseModal>
</template>
