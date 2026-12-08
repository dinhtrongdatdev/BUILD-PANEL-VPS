<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, shallowRef } from 'vue'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { SessionInfo } from '../api/types'
import RecoveryCodes from '../components/RecoveryCodes.vue'
import AlertBox from '../components/ui/AlertBox.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseCard from '../components/ui/BaseCard.vue'
import BaseModal from '../components/ui/BaseModal.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import FormField from '../components/ui/FormField.vue'
import OtpInput from '../components/ui/OtpInput.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonRows from '../components/ui/SkeletonRows.vue'
import { useNow } from '../composables/useNow'
import { confirmDialog } from '../state/confirm'
import { refreshSession, session } from '../state/session'
import { toast, toastError } from '../state/toast'
import { dateTime, timeAgo, userAgentShort } from '../utils/format'
import PanelUpdate from './settings/PanelUpdate.vue'
import RootPassword from './settings/RootPassword.vue'

const MIN_PASSWORD = 12
const now = useNow()

// ---- change password ----

const pw = reactive({ old: '', next: '', confirm: '', code: '' })
const pwErr = reactive({ old: '', next: '', confirm: '', code: '' })
const pwBusy = ref(false)
const pwError = ref('')
const pwForm = ref<HTMLFormElement | null>(null)

function validatePassword(): boolean {
  pwErr.old = pw.old ? '' : 'Nhập mật khẩu hiện tại.'
  pwErr.next = [...pw.next].length >= MIN_PASSWORD ? '' : `Mật khẩu mới phải có ít nhất ${MIN_PASSWORD} ký tự.`
  pwErr.confirm = pw.confirm === pw.next ? '' : 'Mật khẩu nhập lại không khớp.'
  pwErr.code = /^\d{6}$/.test(pw.code) ? '' : 'Mã 2FA gồm 6 chữ số.'
  return !pwErr.old && !pwErr.next && !pwErr.confirm && !pwErr.code
}

async function changePassword(): Promise<void> {
  if (pwBusy.value) return
  pwError.value = ''
  if (!validatePassword()) {
    await nextTick()
    pwForm.value?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
    return
  }
  pwBusy.value = true
  try {
    await api.changePassword({ old: pw.old, new: pw.next, code: pw.code })
    Object.assign(pw, { old: '', next: '', confirm: '', code: '' })
    toast.success('Đã đổi mật khẩu')
  } catch (e) {
    if (!isHandled(e)) pwError.value = errorMessage(e)
    // A TOTP code is single-use: always ask for a fresh one.
    pw.code = ''
  } finally {
    pwBusy.value = false
  }
}

// ---- recovery codes ----

const recoveryLeft = computed(() => session.user?.recovery_left ?? 0)
const regen = reactive({ open: false, code: '', busy: false, error: '', codes: [] as string[] })
const regenOtp = ref<InstanceType<typeof OtpInput> | null>(null)
const regenDone = ref<HTMLElement | null>(null)

function openRegen(): void {
  Object.assign(regen, { open: true, code: '', busy: false, error: '', codes: [] })
}

function closeRegen(): void {
  if (regen.busy) return
  regen.open = false
  regen.code = ''
  regen.codes = []
}

async function regenerate(): Promise<void> {
  if (regen.busy) return
  if (!/^\d{6}$/.test(regen.code)) {
    regen.error = 'Mã 2FA gồm 6 chữ số.'
    regenOtp.value?.focus()
    return
  }
  regen.busy = true
  regen.error = ''
  try {
    regen.codes = await api.regenerateRecovery(regen.code)
    refreshSession().catch(() => undefined)
    // The code field is gone now; keep keyboard focus inside the dialog.
    await nextTick()
    regenDone.value?.focus()
  } catch (e) {
    if (isHandled(e)) {
      regen.open = false
    } else {
      regen.error = errorMessage(e)
      regen.code = ''
      await nextTick()
      regenOtp.value?.focus()
    }
  } finally {
    regen.busy = false
  }
}

// ---- sessions ----

const sessions = shallowRef<SessionInfo[] | null>(null)
const sessionsError = ref('')
const revoking = ref('')

async function loadSessions(): Promise<void> {
  try {
    sessions.value = await api.sessions()
    sessionsError.value = ''
  } catch (e) {
    if (isHandled(e)) return
    if (sessions.value) toastError(e)
    else sessionsError.value = errorMessage(e)
  }
}

async function revoke(s: SessionInfo): Promise<void> {
  const ok = await confirmDialog({
    title: 'Thu hồi phiên đăng nhập',
    message: `Thu hồi phiên từ ${s.ip} (${userAgentShort(s.user_agent)})? Thiết bị đó sẽ phải đăng nhập lại.`,
    confirmText: 'Thu hồi',
    danger: true,
  })
  if (!ok) return
  revoking.value = s.id
  try {
    await api.revokeSession(s.id)
    toast.success('Đã thu hồi phiên đăng nhập')
    await loadSessions()
  } catch (e) {
    toastError(e)
  } finally {
    revoking.value = ''
  }
}

onMounted(() => {
  void loadSessions()
  // recovery_left may have changed since sign-in (a code used on another device)
  refreshSession().catch(() => undefined)
})
</script>

<template>
  <div class="page">
    <PageHeader
      title="Cài đặt"
      description="Cập nhật panel; mật khẩu, mã khôi phục và các phiên đăng nhập của tài khoản quản trị; mật khẩu root của máy chủ."
    />

    <div class="grid">
      <!-- Panel update (the health page links here: /settings#cap-nhat) -->
      <PanelUpdate id="cap-nhat" class="span-12" />

      <!-- Change password -->
      <BaseCard class="span-6" title="Đổi mật khẩu">
        <AlertBox v-if="pwError" tone="danger">{{ pwError }}</AlertBox>
        <form ref="pwForm" class="form" novalidate @submit.prevent="changePassword">
          <!-- lets password managers attach the new password to the right account -->
          <input
            class="sr-only"
            type="text"
            name="username"
            autocomplete="username"
            :value="session.user?.username"
            readonly
            tabindex="-1"
            aria-hidden="true"
          />
          <FormField v-slot="f" label="Mật khẩu hiện tại" :error="pwErr.old">
            <input
              :id="f.id"
              v-model="pw.old"
              class="input"
              type="password"
              autocomplete="current-password"
              :aria-invalid="f.invalid || undefined"
              :aria-describedby="f.describedby"
            />
          </FormField>
          <FormField v-slot="f" label="Mật khẩu mới" :error="pwErr.next" :hint="`Ít nhất ${MIN_PASSWORD} ký tự.`">
            <input
              :id="f.id"
              v-model="pw.next"
              class="input"
              type="password"
              autocomplete="new-password"
              :aria-invalid="f.invalid || undefined"
              :aria-describedby="f.describedby"
            />
          </FormField>
          <FormField v-slot="f" label="Nhập lại mật khẩu mới" :error="pwErr.confirm">
            <input
              :id="f.id"
              v-model="pw.confirm"
              class="input"
              type="password"
              autocomplete="new-password"
              :aria-invalid="f.invalid || undefined"
              :aria-describedby="f.describedby"
            />
          </FormField>
          <FormField v-slot="f" label="Mã 2FA" :error="pwErr.code" hint="Mã 6 chữ số từ ứng dụng xác thực.">
            <OtpInput :id="f.id" v-model="pw.code" :invalid="f.invalid" :describedby="f.describedby" />
          </FormField>
          <div class="form-actions">
            <BaseButton type="submit" variant="primary" :loading="pwBusy">Đổi mật khẩu</BaseButton>
          </div>
        </form>
      </BaseCard>

      <!-- Recovery codes -->
      <BaseCard class="span-6" title="Mã khôi phục">
        <div class="recovery">
          <p class="recovery-count" :class="{ 'is-low': recoveryLeft <= 2 }">
            <AppIcon name="key" :size="18" />
            <span>
              Còn <strong>{{ recoveryLeft }}</strong> mã chưa dùng
            </span>
          </p>
          <p class="recovery-text">
            Mã khôi phục dùng để đăng nhập khi bạn không có ứng dụng xác thực. Mỗi mã chỉ dùng được một lần.
          </p>
          <AlertBox v-if="recoveryLeft <= 2" tone="warn">
            Sắp hết mã khôi phục. Hãy tạo bộ mã mới để không bị khoá ngoài panel.
          </AlertBox>
          <div class="form-actions">
            <BaseButton @click="openRegen">
              <template #icon><AppIcon name="refresh" :size="14" /></template>
              Tạo lại mã khôi phục
            </BaseButton>
          </div>
        </div>
      </BaseCard>

      <!-- Sessions -->
      <BaseCard class="span-12" title="Phiên đăng nhập" subtitle="Các thiết bị đang đăng nhập vào panel" flush>
        <EmptyState v-if="!sessions && sessionsError" icon="alert" title="Không tải được danh sách phiên">
          {{ sessionsError }}
          <template #actions><BaseButton @click="loadSessions">Thử lại</BaseButton></template>
        </EmptyState>
        <EmptyState v-else-if="sessions && sessions.length === 0" icon="devices" title="Không có phiên đăng nhập nào" />
        <div v-else class="table-wrap">
          <table class="table">
            <thead>
              <tr>
                <th scope="col">IP</th>
                <th scope="col">Trình duyệt</th>
                <th scope="col">Tạo lúc</th>
                <th scope="col">Hoạt động gần nhất</th>
                <th scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
              </tr>
            </thead>
            <tbody>
              <template v-if="sessions">
                <tr v-for="s in sessions" :key="s.id">
                  <td class="is-mono is-strong">{{ s.ip }}</td>
                  <td :title="s.user_agent || undefined">{{ userAgentShort(s.user_agent) }}</td>
                  <td class="is-nowrap is-num-left">{{ dateTime(s.created_at) }}</td>
                  <td class="is-nowrap is-num-left">
                    {{ dateTime(s.last_seen) }}
                    <span class="cell-sub">{{ timeAgo(s.last_seen, now) }}</span>
                  </td>
                  <td class="is-action">
                    <BaseBadge v-if="s.current" tone="accent">Phiên này</BaseBadge>
                    <BaseButton
                      v-else
                      size="sm"
                      :loading="revoking === s.id"
                      :disabled="!!revoking && revoking !== s.id"
                      @click="revoke(s)"
                    >
                      Thu hồi
                    </BaseButton>
                  </td>
                </tr>
              </template>
              <SkeletonRows v-else :cols="5" :rows="3" />
            </tbody>
          </table>
        </div>
      </BaseCard>

      <!-- The server's root account (not the panel's) -->
      <RootPassword id="mat-khau-root" class="span-12" />
    </div>

    <!-- Regenerate recovery codes -->
    <BaseModal
      :open="regen.open"
      :title="regen.codes.length ? 'Mã khôi phục mới' : 'Tạo lại mã khôi phục'"
      size="md"
      :dismissible="!regen.busy"
      :close-on-backdrop="false"
      @close="closeRegen"
    >
      <div v-if="regen.codes.length" ref="regenDone" class="regen-done" tabindex="-1">
        <AlertBox tone="ok">Đã tạo bộ mã mới. Các mã cũ không còn dùng được.</AlertBox>
        <p class="modal-text">Hãy lưu các mã này ngay bây giờ, chúng sẽ không hiển thị lại.</p>
        <RecoveryCodes :codes="regen.codes" :account="session.user?.username" />
      </div>
      <form v-else novalidate @submit.prevent="regenerate">
        <p class="modal-text">
          Toàn bộ mã khôi phục hiện tại sẽ bị vô hiệu và thay bằng một bộ mã mới. Nhập mã 2FA để xác nhận.
        </p>
        <FormField v-slot="f" label="Mã 2FA" :error="regen.error">
          <OtpInput
            :id="f.id"
            ref="regenOtp"
            v-model="regen.code"
            autofocus
            :invalid="f.invalid"
            :describedby="f.describedby"
          />
        </FormField>
      </form>
      <template #footer>
        <template v-if="regen.codes.length">
          <BaseButton variant="primary" @click="closeRegen">Tôi đã lưu, đóng</BaseButton>
        </template>
        <template v-else>
          <BaseButton :disabled="regen.busy" @click="closeRegen">Huỷ</BaseButton>
          <BaseButton variant="primary" :loading="regen.busy" @click="regenerate">Tạo mã mới</BaseButton>
        </template>
      </template>
    </BaseModal>
  </div>
</template>

<style scoped>
.recovery {
  display: grid;
  gap: 12px;
}
.recovery-count {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0;
  font-size: var(--fs-lg);
}
.recovery-count strong {
  font-size: var(--fs-xl);
  font-variant-numeric: tabular-nums;
}
.recovery-count.is-low {
  color: var(--warn);
}
.regen-done:focus {
  outline: none;
}
.recovery-text {
  margin: 0;
  color: var(--text-2);
}
</style>
