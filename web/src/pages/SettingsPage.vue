<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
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
import AlertSettings from './settings/AlertSettings.vue'
import ApiDocs from './settings/ApiDocs.vue'
import ApiTokens from './settings/ApiTokens.vue'
import PanelUpdate from './settings/PanelUpdate.vue'
import RootPassword from './settings/RootPassword.vue'

const MIN_PASSWORD = 12
const now = useNow()

// ---- tabs (?tab=account), as on the database and logs pages ----
// The old anchors still work: /settings#cap-nhat (from "Giám sát") opens the
// update tab, /settings#mat-khau-root the server tab.

type TabId = 'update' | 'alerts' | 'account' | 'sessions' | 'api' | 'server'

const TABS: { id: TabId; label: string }[] = [
  { id: 'update', label: 'Cập nhật' },
  { id: 'alerts', label: 'Cảnh báo' },
  { id: 'account', label: 'Tài khoản' },
  { id: 'sessions', label: 'Phiên đăng nhập' },
  { id: 'api', label: 'API' },
  { id: 'server', label: 'Máy chủ' },
]

const route = useRoute()
const router = useRouter()

const tab = computed<TabId>(() => {
  const q = route.query.tab
  const found = TABS.find((t) => t.id === q)
  if (found) return found.id
  return route.hash === '#mat-khau-root' ? 'server' : 'update'
})

async function select(id: TabId): Promise<void> {
  if (id === tab.value) return
  await router.replace({
    query: { ...route.query, tab: id === 'update' ? undefined : id },
    hash: '',
  })
}

const tablist = ref<HTMLElement | null>(null)

// Arrow keys move between tabs (roving tabindex), as in the ARIA tabs pattern.
async function onTabKeydown(e: KeyboardEvent): Promise<void> {
  const i = TABS.findIndex((t) => t.id === tab.value)
  let next = i
  if (e.key === 'ArrowRight') next = (i + 1) % TABS.length
  else if (e.key === 'ArrowLeft') next = (i - 1 + TABS.length) % TABS.length
  else if (e.key === 'Home') next = 0
  else if (e.key === 'End') next = TABS.length - 1
  else return
  e.preventDefault()
  await select(TABS[next].id)
  await nextTick()
  tablist.value?.querySelector<HTMLElement>('[aria-selected="true"]')?.focus()
}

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
const regen = reactive({
  open: false,
  code: '',
  busy: false,
  error: '',
  codes: [] as string[],
})
const regenOtp = ref<InstanceType<typeof OtpInput> | null>(null)
const regenDone = ref<HTMLElement | null>(null)

function openRegen(): void {
  Object.assign(regen, {
    open: true,
    code: '',
    busy: false,
    error: '',
    codes: [],
  })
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

// ---- 2FA re-check before sensitive actions ----
// Signing in always takes the 2FA code; this only decides whether sensitive
// actions ask for it again. Changing it either way takes a code.

const stepUp = computed(() => session.user?.step_up ?? false)
const su = reactive({ open: false, enable: false, code: '', busy: false, error: '' })
const suOtp = ref<InstanceType<typeof OtpInput> | null>(null)

function openStepUp(): void {
  Object.assign(su, { open: true, enable: !stepUp.value, code: '', busy: false, error: '' })
}

function closeStepUp(): void {
  if (su.busy) return
  su.open = false
  su.code = ''
}

async function saveStepUp(): Promise<void> {
  if (su.busy) return
  if (!/^\d{6}$/.test(su.code)) {
    su.error = 'Mã 2FA gồm 6 chữ số.'
    suOtp.value?.focus()
    return
  }
  su.busy = true
  su.error = ''
  try {
    const r = await api.setStepUp(su.enable, su.code)
    if (session.user) session.user.step_up = r.step_up
    su.open = false
    toast.success(r.step_up ? 'Đã bật xác nhận 2FA khi thao tác' : 'Đã tắt xác nhận 2FA khi thao tác')
  } catch (e) {
    if (isHandled(e)) {
      su.open = false
    } else {
      su.error = errorMessage(e)
      su.code = ''
      await nextTick()
      suOtp.value?.focus()
    }
  } finally {
    su.busy = false
  }
}

// ---- sessions ----

const sessions = shallowRef<SessionInfo[] | null>(null)
const sessionsError = ref('')
const revoking = ref('')
const sessionsLoading = ref(false)

async function loadSessions(): Promise<void> {
  if (sessionsLoading.value) return
  sessionsLoading.value = true
  try {
    sessions.value = await api.sessions()
    sessionsError.value = ''
  } catch (e) {
    if (isHandled(e)) return
    if (sessions.value) toastError(e)
    else sessionsError.value = errorMessage(e)
  } finally {
    sessionsLoading.value = false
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

// the list is read when its tab is opened (and again on every later visit)
watch(
  tab,
  (t) => {
    if (t === 'sessions') void loadSessions()
  },
  { immediate: true },
)

onMounted(() => {
  // recovery_left may have changed since sign-in (a code used on another device)
  refreshSession().catch(() => undefined)
})
</script>

<template>
  <div class="page">
    <PageHeader
      title="Cài đặt"
      description="Cập nhật panel, cảnh báo qua Telegram và email, tài khoản quản trị (mật khẩu, mã khôi phục, phiên đăng nhập) và mật khẩu root của máy chủ."
    />

    <div ref="tablist" class="tabs settings-tabs" role="tablist" aria-label="Nhóm cài đặt" @keydown="onTabKeydown">
      <button
        v-for="t in TABS"
        :id="`tab-${t.id}`"
        :key="t.id"
        type="button"
        class="tab"
        role="tab"
        :aria-selected="tab === t.id"
        :aria-controls="`tabpanel-${t.id}`"
        :tabindex="tab === t.id ? 0 : -1"
        @click="select(t.id)"
      >
        {{ t.label }}
      </button>
    </div>

    <!-- Panel update (the health page links here: /settings#cap-nhat) -->
    <div v-show="tab === 'update'" id="tabpanel-update" class="tabpanel" role="tabpanel" aria-labelledby="tab-update">
      <PanelUpdate id="cap-nhat" />
    </div>

    <!-- Problems sent to Telegram or by email -->
    <div v-if="tab === 'alerts'" id="tabpanel-alerts" class="tabpanel" role="tabpanel" aria-labelledby="tab-alerts">
      <AlertSettings />
    </div>

    <!-- The panel's admin account: password and recovery codes -->
    <div
      v-show="tab === 'account'"
      id="tabpanel-account"
      class="tabpanel grid"
      role="tabpanel"
      aria-labelledby="tab-account"
    >
      <!-- Change password -->
      <BaseCard class="span-7" title="Đổi mật khẩu" :subtitle="`Tài khoản quản trị ${session.user?.username ?? ''}`">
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
      <BaseCard class="span-5" title="Mã khôi phục" subtitle="Đăng nhập khi không có ứng dụng xác thực">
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

      <!-- 2FA re-check before sensitive actions -->
      <BaseCard class="span-12" title="Xác nhận 2FA khi thao tác" subtitle="Sau khi đã đăng nhập">
        <div class="stepup">
          <label class="switch">
            <input
              type="checkbox"
              role="switch"
              :checked="stepUp"
              aria-haspopup="dialog"
              @click.prevent="openStepUp"
            />
            <span class="switch-track" aria-hidden="true"><span class="switch-thumb" /></span>
            <span class="switch-text">
              <span class="switch-label">Hỏi lại mã 2FA trước thao tác nhạy cảm</span>
              <span class="switch-hint">
                Khi bật, các thao tác như xoá website, cài/gỡ ứng dụng, đổi tường lửa, chạy lệnh bằng root… sẽ hỏi lại
                mã 2FA (mỗi lần nhập có hiệu lực 15 phút). Đăng nhập thì luôn bắt buộc 2FA, dù bật hay tắt.
              </span>
            </span>
          </label>
        </div>
      </BaseCard>
    </div>

    <!-- Sessions -->
    <div
      v-show="tab === 'sessions'"
      id="tabpanel-sessions"
      class="tabpanel"
      role="tabpanel"
      aria-labelledby="tab-sessions"
    >
      <BaseCard title="Phiên đăng nhập" subtitle="Các thiết bị đang đăng nhập vào panel" flush>
        <template #actions>
          <BaseButton size="sm" :loading="sessionsLoading && !!sessions" @click="loadSessions">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Làm mới
          </BaseButton>
        </template>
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
                <th scope="col" class="is-action">
                  <span class="sr-only">Thao tác</span>
                </th>
              </tr>
            </thead>
            <tbody>
              <template v-if="sessions">
                <tr v-for="s in sessions" :key="s.id">
                  <td class="is-mono is-strong">{{ s.ip }}</td>
                  <td :title="s.user_agent || undefined">
                    {{ userAgentShort(s.user_agent) }}
                  </td>
                  <td class="is-nowrap is-num-left">
                    {{ dateTime(s.created_at) }}
                  </td>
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
    </div>

    <!-- Remote API tokens -->
    <div v-if="tab === 'api'" id="tabpanel-api" class="tabpanel" role="tabpanel" aria-labelledby="tab-api">
      <ApiTokens />
      <ApiDocs class="api-docs" />
    </div>

    <!-- The server's root account (not the panel's) -->
    <div v-show="tab === 'server'" id="tabpanel-server" class="tabpanel" role="tabpanel" aria-labelledby="tab-server">
      <RootPassword id="mat-khau-root" />
    </div>

    <!-- Turn the 2FA re-check on or off -->
    <BaseModal
      :open="su.open"
      :title="su.enable ? 'Bật xác nhận 2FA khi thao tác' : 'Tắt xác nhận 2FA khi thao tác'"
      size="md"
      :dismissible="!su.busy"
      :close-on-backdrop="false"
      @close="closeStepUp"
    >
      <form novalidate @submit.prevent="saveStepUp">
        <p v-if="su.enable" class="modal-text">
          Các thao tác nhạy cảm sẽ hỏi lại mã 2FA. Nhập mã 2FA để xác nhận.
        </p>
        <template v-else>
          <AlertBox tone="warn">
            Khi tắt, ai đang dùng được phiên đăng nhập này (ví dụ máy bạn bỏ quên chưa khoá) sẽ làm được mọi thao tác
            nhạy cảm mà không cần mã 2FA.
          </AlertBox>
          <p class="modal-text">Nhập mã 2FA để xác nhận.</p>
        </template>
        <FormField v-slot="f" label="Mã 2FA" :error="su.error">
          <OtpInput
            :id="f.id"
            ref="suOtp"
            v-model="su.code"
            autofocus
            :invalid="f.invalid"
            :describedby="f.describedby"
          />
        </FormField>
      </form>
      <template #footer>
        <BaseButton :disabled="su.busy" @click="closeStepUp">Huỷ</BaseButton>
        <BaseButton :variant="su.enable ? 'primary' : 'danger'" :loading="su.busy" @click="saveStepUp">
          {{ su.enable ? 'Bật' : 'Tắt' }}
        </BaseButton>
      </template>
    </BaseModal>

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
.api-docs {
  margin-top: 14px;
}
/* four tabs do not fit a phone: the bar scrolls sideways instead of wrapping */
.settings-tabs {
  overflow-x: auto;
  scrollbar-width: none;
}
.settings-tabs .tab {
  flex: none;
  white-space: nowrap;
}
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
