<script setup lang="ts">
import { nextTick, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../../api'
import { errorMessage } from '../../api/http'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import FormField from '../../components/ui/FormField.vue'
import { beginSession, completeSignIn, stagePath, takeReturnTo } from '../../state/session'

const router = useRouter()
const username = ref('')
const password = ref('')
const busy = ref(false)
const error = ref('')
const userErr = ref('')
const passErr = ref('')
const userEl = ref<HTMLInputElement | null>(null)
const passEl = ref<HTMLInputElement | null>(null)

onMounted(() => userEl.value?.focus())

async function submit(): Promise<void> {
  if (busy.value) return
  const name = username.value.trim()
  error.value = ''
  userErr.value = name ? '' : 'Nhập tên tài khoản.'
  passErr.value = password.value ? '' : 'Nhập mật khẩu.'
  if (userErr.value) return void userEl.value?.focus()
  if (passErr.value) return void passEl.value?.focus()

  busy.value = true
  try {
    const { stage } = await api.login(name, password.value)
    password.value = ''
    beginSession(name, stage)
    if (stage === 'full') await completeSignIn()
    await router.replace(stage === 'full' ? takeReturnTo() : stagePath(stage))
  } catch (e) {
    error.value = errorMessage(e)
    password.value = ''
    await nextTick()
    passEl.value?.focus()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="auth-card" aria-labelledby="login-title">
    <h1 id="login-title" class="auth-title">Đăng nhập</h1>
    <p class="auth-lead">Nhập tài khoản quản trị của máy chủ này.</p>

    <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>

    <form class="form" novalidate @submit.prevent="submit">
      <FormField v-slot="f" label="Tài khoản" :error="userErr">
        <input
          :id="f.id"
          ref="userEl"
          v-model="username"
          class="input"
          type="text"
          name="username"
          autocomplete="username"
          autocapitalize="none"
          spellcheck="false"
          required
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
        />
      </FormField>
      <FormField v-slot="f" label="Mật khẩu" :error="passErr">
        <input
          :id="f.id"
          ref="passEl"
          v-model="password"
          class="input"
          type="password"
          name="password"
          autocomplete="current-password"
          required
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
        />
      </FormField>
      <BaseButton type="submit" variant="primary" block :loading="busy">Đăng nhập</BaseButton>
    </form>
  </section>
</template>
