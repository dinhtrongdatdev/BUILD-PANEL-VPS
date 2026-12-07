<script setup lang="ts">
import { computed, reactive, ref, shallowRef } from 'vue'
import { api } from '../../api'
import { ApiError, errorMessage, isHandled } from '../../api/http'
import type { RedisSettingsReq, RedisStatus } from '../../api/types'
import BarMeter from '../../components/BarMeter.vue'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import FormField from '../../components/ui/FormField.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { usePolling } from '../../composables/usePolling'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import { fromMB, num, pct } from '../../utils/format'
import CopyValue from './CopyValue.vue'
import ServiceControls from './ServiceControls.vue'
import { REDIS_POLICIES } from './shared'

// The Redis tab once Redis (or Valkey) is installed: status, memory, the
// password apps connect with, and the settings.
const emit = defineEmits<{ missing: [] }>()

const status = shallowRef<RedisStatus | null>(null)
const error = ref('')
const stale = ref(false)

interface Form {
  password_enabled: boolean
  maxmemory: string
  policy: string
}
const form = reactive<Form>({ password_enabled: true, maxmemory: '', policy: 'allkeys-lru' })
const formError = ref('')
/** the form differs from what the server has: polling leaves it alone */
const dirty = computed(() => {
  const s = status.value
  return !!s && (form.password_enabled !== s.password_enabled || form.maxmemory.trim() !== String(s.maxmemory_mb) || form.policy !== s.policy)
})

function resetForm(s: RedisStatus): void {
  form.password_enabled = s.password_enabled
  form.maxmemory = String(s.maxmemory_mb)
  form.policy = s.policy
  formError.value = ''
}

function apply(s: RedisStatus, force = false): void {
  if (!s.installed) {
    emit('missing')
    return
  }
  const keepForm = !force && dirty.value
  status.value = s
  if (!keepForm) resetForm(s)
  error.value = ''
  stale.value = false
}

const poll = usePolling(async (signal) => {
  try {
    apply(await api.redis({ signal }))
  } catch (e) {
    if (e instanceof ApiError && e.code === 'not_installed') {
      emit('missing')
      return
    }
    if (isHandled(e)) return
    if (status.value) stale.value = true
    else error.value = errorMessage(e)
  }
}, 10_000)

const memPct = computed(() => {
  const s = status.value
  return s && s.maxmemory_mb > 0 ? (s.used_memory_mb / s.maxmemory_mb) * 100 : null
})
const policyHint = computed(() => REDIS_POLICIES.find((p) => p.value === form.policy)?.hint ?? '')
const policies = computed(() => {
  const known = REDIS_POLICIES.some((p) => p.value === form.policy)
  return known || !form.policy ? REDIS_POLICIES : [...REDIS_POLICIES, { value: form.policy, label: form.policy, hint: '' }]
})
const addr = computed(() => status.value?.listen || '127.0.0.1:6379')
const turningOff = computed(() => !!status.value && status.value.password_enabled && !form.password_enabled)

// ---- save ----
const saving = ref(false)
const rotating = ref(false)

function request(newPassword: boolean): RedisSettingsReq | null {
  const s = status.value
  if (!s) return null
  const raw = form.maxmemory.trim()
  const mb = Number(raw)
  if (!/^\d+$/.test(raw) || !Number.isSafeInteger(mb)) {
    formError.value = 'Nhập số MB là số nguyên (0 = không giới hạn).'
    return null
  }
  // A password rotation keeps the saved settings, not half-edited ones.
  if (newPassword) return { password_enabled: true, new_password: true, maxmemory_mb: s.maxmemory_mb, policy: s.policy }
  return { password_enabled: form.password_enabled, new_password: false, maxmemory_mb: mb, policy: form.policy }
}

async function save(): Promise<void> {
  if (saving.value) return
  formError.value = ''
  const req = request(false)
  if (!req) return
  saving.value = true
  try {
    apply(await api.redisSettings(req), true)
    toast.success('Đã lưu cấu hình Redis')
  } catch (e) {
    if (!isHandled(e)) formError.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

async function rotate(): Promise<void> {
  if (rotating.value || !status.value) return
  const ok = await confirmDialog({
    title: 'Đổi mật khẩu Redis?',
    message:
      'Panel sinh mật khẩu mới và Redis dùng nó ngay. Các ứng dụng đang dùng mật khẩu cũ sẽ không kết nối được cho tới khi bạn cập nhật cấu hình của chúng.',
    confirmText: 'Đổi mật khẩu',
  })
  if (!ok) return
  const req = request(true)
  if (!req) return
  rotating.value = true
  try {
    const keep = { ...form }
    const wasDirty = dirty.value
    apply(await api.redisSettings(req), true)
    // edits in progress on the memory settings survive the rotation
    if (wasDirty) Object.assign(form, { maxmemory: keep.maxmemory, policy: keep.policy })
    toast.success('Đã đổi mật khẩu Redis')
  } catch (e) {
    toastError(e)
  } finally {
    rotating.value = false
  }
}

function revert(): void {
  if (status.value) resetForm(status.value)
}
</script>

<template>
  <div class="stack">
    <div v-if="!status && error" class="card">
      <EmptyState icon="alert" title="Không tải được trạng thái Redis">
        {{ error }}
        <template #actions>
          <BaseButton @click="poll.refresh()">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Thử lại
          </BaseButton>
        </template>
      </EmptyState>
    </div>

    <template v-else-if="status">
      <!-- status strip -->
      <section class="card strip" aria-label="Trạng thái Redis">
        <div class="strip-facts">
          <BaseBadge :tone="status.running ? 'ok' : 'danger'">
            <span class="state-dot" aria-hidden="true" />
            {{ status.running ? 'Đang chạy' : 'Đã dừng' }}
          </BaseBadge>
          <span class="fact">
            <span class="fact-k">Phiên bản</span>
            {{ status.flavor === 'valkey' ? 'Valkey' : 'Redis' }} {{ status.version || '' }}
          </span>
          <span class="fact"><span class="fact-k">Địa chỉ</span> <code>{{ addr }}</code></span>
          <span v-if="stale" class="stale" role="status">
            <span class="stale-dot" aria-hidden="true" />
            Mất kết nối, đang thử lại…
          </span>
        </div>
        <ServiceControls name="redis" title="Redis" :running="status.running" @done="poll.refresh()" />
      </section>

      <div class="grid">
        <!-- usage -->
        <BaseCard class="span-5" title="Sử dụng">
          <dl class="usage">
            <div>
              <dt>Bộ nhớ đang dùng</dt>
              <dd>
                {{ fromMB(status.used_memory_mb) }}
                <span class="usage-sub">
                  / {{ status.maxmemory_mb > 0 ? fromMB(status.maxmemory_mb) : 'không giới hạn' }}
                  <template v-if="memPct !== null"> ({{ pct(memPct) }})</template>
                </span>
                <BarMeter v-if="memPct !== null" class="usage-bar" :value="memPct" />
              </dd>
            </div>
            <div>
              <dt>Số khoá</dt>
              <dd>{{ num(status.keys) }}</dd>
            </div>
          </dl>
        </BaseCard>

        <!-- password & connection -->
        <BaseCard class="span-7" title="Kết nối từ ứng dụng">
          <template #actions>
            <BaseButton size="sm" :loading="rotating" :disabled="!status.password_enabled" @click="rotate">
              <template #icon><AppIcon name="key" :size="14" /></template>
              Đổi mật khẩu
            </BaseButton>
          </template>
          <div class="conn">
            <CopyValue v-if="status.password_enabled" label="Mật khẩu" :value="status.password" secret />
            <AlertBox v-else tone="warn">
              Redis đang không yêu cầu mật khẩu: mọi chương trình trên VPS này đều đọc và ghi được dữ liệu.
            </AlertBox>
            <p class="conn-hint">Đặt trong cấu hình (ví dụ tệp <code>.env</code>) của ứng dụng:</p>
            <CopyValue label="REDIS_ADDR" :value="`REDIS_ADDR=${addr}`" />
            <CopyValue
              v-if="status.password_enabled"
              label="REDIS_PASSWORD"
              :value="`REDIS_PASSWORD=${status.password}`"
              display="REDIS_PASSWORD=••••••••••••"
              secret
            />
          </div>
        </BaseCard>
      </div>

      <!-- settings -->
      <BaseCard title="Cấu hình">
        <form class="rform" novalidate @submit.prevent="save">
          <label class="switch">
            <input v-model="form.password_enabled" type="checkbox" role="switch" :disabled="saving" />
            <span class="switch-track" aria-hidden="true"><span class="switch-thumb" /></span>
            <span class="switch-text">
              <span class="switch-label">Yêu cầu mật khẩu</span>
              <span class="switch-hint">Ứng dụng phải gửi mật khẩu (AUTH) mới dùng được Redis. Nên bật.</span>
            </span>
          </label>
          <AlertBox v-if="turningOff" tone="danger">
            Khi tắt, <strong>bất kỳ chương trình nào trên VPS</strong> (kể cả một ứng dụng bị chiếm quyền) đều đọc, ghi
            và xoá được mọi dữ liệu trong Redis. Chỉ tắt khi bạn hiểu rõ rủi ro.
          </AlertBox>

          <div class="rform-row">
            <FormField
              v-slot="f"
              label="Giới hạn bộ nhớ (MB)"
              hint="Redis không dùng quá mức này; khi chạm tới, chính sách bên cạnh quyết định khoá nào bị xoá. 0 = không giới hạn (không nên)."
            >
              <input
                :id="f.id"
                v-model="form.maxmemory"
                class="input is-mono"
                type="text"
                inputmode="numeric"
                autocomplete="off"
                :aria-describedby="f.describedby"
                @input="formError = ''"
              />
            </FormField>
            <FormField v-slot="f" label="Khi đầy bộ nhớ" :hint="policyHint">
              <select :id="f.id" v-model="form.policy" class="input" :aria-describedby="f.describedby">
                <option v-for="p in policies" :key="p.value" :value="p.value">{{ p.label }}</option>
              </select>
            </FormField>
          </div>

          <AlertBox v-if="formError" tone="danger">{{ formError }}</AlertBox>

          <div class="form-actions rform-actions">
            <BaseButton :disabled="!dirty || saving" @click="revert">Hoàn tác</BaseButton>
            <BaseButton type="submit" variant="primary" :loading="saving" :disabled="!dirty">Lưu</BaseButton>
          </div>
        </form>
      </BaseCard>
    </template>

    <div v-else class="stack" aria-hidden="true">
      <div class="card card-pad skeleton-stack">
        <SkeletonBlock width="40%" />
      </div>
      <div class="card card-pad skeleton-stack">
        <SkeletonBlock width="20%" />
        <SkeletonBlock height="64px" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.strip {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px 16px;
  padding: 14px 16px;
}
.strip-facts {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 18px;
  min-width: 0;
}
.fact {
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
.fact-k {
  color: var(--text-2);
}
.fact code,
.conn-hint code {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.state-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}
.stale {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--fs-sm);
  color: var(--warn);
}
.stale-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--meter-warn);
}

.usage {
  display: grid;
  gap: 14px;
  margin: 0;
}
.usage dt {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.usage dd {
  margin: 2px 0 0;
  font-size: var(--fs-lg);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.usage-sub {
  font-size: var(--fs-sm);
  font-weight: 400;
  color: var(--text-2);
}
.usage-bar {
  max-width: 320px;
  margin-top: 6px;
}

.conn {
  display: grid;
  gap: 10px;
}
.conn-hint {
  font-size: var(--fs-sm);
  color: var(--text-2);
}

.rform {
  display: grid;
  gap: 14px;
  container-type: inline-size;
}
.rform-row {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px 12px;
  align-items: start;
}
.rform-actions {
  justify-content: flex-end;
}
.is-mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}

/* a checkbox drawn as an on/off switch */
.switch {
  position: relative;
  display: flex;
  align-items: flex-start;
  gap: 10px;
  width: fit-content;
  cursor: pointer;
}
.switch input {
  position: absolute;
  opacity: 0;
  width: 36px;
  height: 20px;
  margin: 0;
}
.switch-track {
  flex: none;
  position: relative;
  width: 36px;
  height: 20px;
  margin-top: 1px;
  border-radius: 999px;
  background: var(--border-strong);
  transition: background-color 0.15s ease;
}
.switch-thumb {
  position: absolute;
  top: 2px;
  left: 2px;
  width: 16px;
  height: 16px;
  border-radius: 50%;
  background: var(--surface);
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.25);
  transition: transform 0.15s ease;
}
.switch input:checked + .switch-track {
  background: var(--accent-solid);
}
.switch input:checked + .switch-track .switch-thumb {
  transform: translateX(16px);
}
.switch input:focus-visible + .switch-track {
  outline: 2px solid var(--focus);
  outline-offset: 2px;
}
.switch input:disabled + .switch-track {
  opacity: 0.5;
}
.switch-text {
  display: grid;
  gap: 1px;
}
.switch-label {
  font-weight: 500;
}
.switch-hint {
  font-size: var(--fs-sm);
  color: var(--text-2);
}

@container (max-width: 520px) {
  .rform-row {
    grid-template-columns: 1fr;
  }
}
</style>
