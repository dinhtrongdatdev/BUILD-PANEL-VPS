<script setup lang="ts">
import { nextTick, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../../api'
import { errorMessage } from '../../api/http'
import type { EnrollStartResp } from '../../api/types'
import QrCode from '../../components/QrCode.vue'
import RecoveryCodes from '../../components/RecoveryCodes.vue'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import FormField from '../../components/ui/FormField.vue'
import OtpInput from '../../components/ui/OtpInput.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { completeSignIn, signOut, takeReturnTo } from '../../state/session'
import { toast } from '../../state/toast'
import { copyText } from '../../utils/clipboard'
import { groupBy4 } from '../../utils/format'

const router = useRouter()

// Step 1: scan + confirm a code. Step 2: save the recovery codes.
const enroll = ref<EnrollStartResp | null>(null)
const loadError = ref('')
const code = ref('')
const busy = ref(false)
const error = ref('')
const otpEl = ref<InstanceType<typeof OtpInput> | null>(null)

const recoveryCodes = ref<string[] | null>(null)
const saved = ref(false)
const finishing = ref(false)
const doneTitle = ref<HTMLElement | null>(null)

async function start(): Promise<void> {
  loadError.value = ''
  enroll.value = null
  try {
    enroll.value = await api.enrollStart()
    await nextTick()
    otpEl.value?.focus()
  } catch (e) {
    loadError.value = errorMessage(e)
  }
}

onMounted(start)

async function copySecret(): Promise<void> {
  if (!enroll.value) return
  if (await copyText(enroll.value.secret)) toast.success('Đã sao chép khoá bí mật')
  else toast.error('Không sao chép được, hãy chép tay khoá này')
}

async function confirm(): Promise<void> {
  if (busy.value) return
  if (!/^\d{6}$/.test(code.value)) {
    error.value = 'Mã gồm 6 chữ số.'
    otpEl.value?.focus()
    return
  }
  busy.value = true
  error.value = ''
  try {
    const res = await api.enrollConfirm(code.value)
    recoveryCodes.value = res.recovery_codes
    await nextTick()
    doneTitle.value?.focus()
  } catch (e) {
    error.value = errorMessage(e)
    code.value = ''
    await nextTick()
    otpEl.value?.focus()
  } finally {
    busy.value = false
  }
}

async function finish(): Promise<void> {
  if (!saved.value || finishing.value) return
  finishing.value = true
  await completeSignIn()
  await router.replace(takeReturnTo())
}

async function backToLogin(): Promise<void> {
  await signOut()
  await router.replace('/login')
}
</script>

<template>
  <!-- Step 2: recovery codes -->
  <section v-if="recoveryCodes" class="auth-card auth-card-wide" aria-labelledby="enroll-done-title">
    <p class="auth-step">Bước 2 / 2</p>
    <h1 id="enroll-done-title" ref="doneTitle" class="auth-title" tabindex="-1">Lưu mã khôi phục</h1>
    <p class="auth-lead">
      Đã bật xác thực hai bước. Các mã dưới đây giúp bạn đăng nhập khi mất điện thoại; mỗi mã chỉ dùng được một lần
      và sẽ không hiển thị lại.
    </p>

    <RecoveryCodes :codes="recoveryCodes" :account="enroll?.account" />

    <label class="check">
      <input v-model="saved" type="checkbox" />
      <span>Tôi đã lưu các mã này</span>
    </label>
    <BaseButton variant="primary" block :disabled="!saved" :loading="finishing" @click="finish">
      Tiếp tục vào bảng điều khiển
    </BaseButton>
  </section>

  <!-- Step 1: scan the QR code and confirm -->
  <section v-else class="auth-card auth-card-wide" aria-labelledby="enroll-title">
    <p class="auth-step">Bước 1 / 2</p>
    <h1 id="enroll-title" class="auth-title">Thiết lập xác thực hai bước</h1>
    <p class="auth-lead">
      Tài khoản quản trị bắt buộc dùng 2FA. Quét mã QR bằng ứng dụng xác thực (Google Authenticator, Aegis, 1Password…)
      rồi nhập mã 6 chữ số để xác nhận.
    </p>

    <AlertBox v-if="loadError" tone="danger">
      {{ loadError }}
      <button type="button" class="link" @click="start">Thử lại</button>
    </AlertBox>

    <template v-else>
      <div class="enroll">
        <div class="enroll-qr">
          <QrCode v-if="enroll" :value="enroll.otpauth_url" label="Mã QR thiết lập xác thực hai bước" />
          <SkeletonBlock v-else width="184px" height="184px" />
        </div>
        <dl class="enroll-info">
          <dt>Không quét được? Nhập khoá thủ công</dt>
          <dd>
            <template v-if="enroll">
              <code class="secret">{{ groupBy4(enroll.secret) }}</code>
              <BaseButton size="sm" @click="copySecret">
                <template #icon><AppIcon name="copy" :size="14" /></template>
                Sao chép
              </BaseButton>
            </template>
            <SkeletonBlock v-else height="34px" />
          </dd>
          <dt>Tài khoản</dt>
          <dd>
            <span v-if="enroll" class="enroll-account">{{ enroll.issuer }} · {{ enroll.account }}</span>
            <SkeletonBlock v-else width="60%" />
          </dd>
        </dl>
      </div>

      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>

      <form class="form" novalidate @submit.prevent="confirm">
        <FormField v-slot="f" label="Mã 6 chữ số từ ứng dụng">
          <OtpInput
            :id="f.id"
            ref="otpEl"
            v-model="code"
            :disabled="!enroll"
            :describedby="f.describedby"
            @complete="confirm"
          />
        </FormField>
        <BaseButton type="submit" variant="primary" block :loading="busy" :disabled="!enroll">
          Xác nhận và bật 2FA
        </BaseButton>
      </form>
    </template>

    <div class="auth-links">
      <button type="button" class="link link-muted" @click="backToLogin">Quay lại đăng nhập</button>
    </div>
  </section>
</template>
