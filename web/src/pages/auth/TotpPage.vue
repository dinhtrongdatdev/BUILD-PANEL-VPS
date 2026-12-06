<script setup lang="ts">
import { nextTick, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../../api'
import { errorMessage } from '../../api/http'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import FormField from '../../components/ui/FormField.vue'
import OtpInput from '../../components/ui/OtpInput.vue'
import { completeSignIn, signOut, takeReturnTo } from '../../state/session'

const router = useRouter()
const mode = ref<'totp' | 'recovery'>('totp')
const code = ref('')
const recovery = ref('')
const busy = ref(false)
const error = ref('')
const fieldError = ref('')
const otpEl = ref<InstanceType<typeof OtpInput> | null>(null)
const recoveryEl = ref<HTMLInputElement | null>(null)

async function focusInput(): Promise<void> {
  await nextTick()
  if (mode.value === 'totp') otpEl.value?.focus()
  else recoveryEl.value?.focus()
}

async function verify(value: string): Promise<void> {
  if (busy.value) return
  busy.value = true
  error.value = ''
  fieldError.value = ''
  try {
    await api.totp(value)
    await completeSignIn()
    await router.replace(takeReturnTo())
  } catch (e) {
    error.value = errorMessage(e)
    code.value = ''
    recovery.value = ''
    void focusInput()
  } finally {
    busy.value = false
  }
}

function submit(): void {
  if (mode.value === 'totp') {
    if (code.value.length !== 6) {
      fieldError.value = 'Mã gồm 6 chữ số.'
      void focusInput()
      return
    }
    void verify(code.value)
  } else {
    const value = recovery.value.trim()
    if (!value) {
      fieldError.value = 'Nhập một mã khôi phục.'
      void focusInput()
      return
    }
    void verify(value)
  }
}

function switchMode(next: 'totp' | 'recovery'): void {
  mode.value = next
  code.value = ''
  recovery.value = ''
  error.value = ''
  fieldError.value = ''
  void focusInput()
}

async function backToLogin(): Promise<void> {
  await signOut()
  await router.replace('/login')
}
</script>

<template>
  <section class="auth-card" aria-labelledby="totp-title">
    <h1 id="totp-title" class="auth-title">Xác thực hai bước</h1>
    <p class="auth-lead">
      {{
        mode === 'totp'
          ? 'Nhập mã 6 chữ số trong ứng dụng xác thực của bạn.'
          : 'Nhập một mã khôi phục chưa dùng. Mỗi mã chỉ dùng được một lần.'
      }}
    </p>

    <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>

    <form class="form" novalidate @submit.prevent="submit">
      <FormField v-if="mode === 'totp'" v-slot="f" label="Mã xác thực" :error="fieldError">
        <OtpInput
          :id="f.id"
          ref="otpEl"
          v-model="code"
          autofocus
          :invalid="f.invalid"
          :describedby="f.describedby"
          @complete="verify"
        />
      </FormField>
      <FormField v-else v-slot="f" label="Mã khôi phục" :error="fieldError">
        <input
          :id="f.id"
          ref="recoveryEl"
          v-model="recovery"
          class="input input-code"
          type="text"
          autocomplete="off"
          autocapitalize="none"
          autocorrect="off"
          spellcheck="false"
          placeholder="abcd-efgh-ij"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
        />
      </FormField>
      <BaseButton type="submit" variant="primary" block :loading="busy">Xác nhận</BaseButton>
    </form>

    <div class="auth-links">
      <button v-if="mode === 'totp'" type="button" class="link" @click="switchMode('recovery')">
        Dùng mã khôi phục
      </button>
      <button v-else type="button" class="link" @click="switchMode('totp')">Dùng mã từ ứng dụng xác thực</button>
      <button type="button" class="link link-muted" @click="backToLogin">Quay lại đăng nhập</button>
    </div>
  </section>
</template>
