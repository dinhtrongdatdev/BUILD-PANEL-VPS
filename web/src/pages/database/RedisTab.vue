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
import { toast } from '../../state/toast'
import { fromMB, num, pct } from '../../utils/format'
import RedisConnection from './RedisConnection.vue'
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

function request(): RedisSettingsReq | null {
  if (!status.value) return null
  const raw = form.maxmemory.trim()
  const mb = Number(raw)
  if (!/^\d+$/.test(raw) || !Number.isSafeInteger(mb)) {
    formError.value = 'Nhập số MB là số nguyên (0 = không giới hạn).'
    return null
  }
  return { password_enabled: form.password_enabled, new_password: false, maxmemory_mb: mb, policy: form.policy }
}

async function save(): Promise<void> {
  if (saving.value) return
  formError.value = ''
  const req = request()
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

/** The password was rotated: edits in progress on the memory settings survive it. */
function onRotated(s: RedisStatus): void {
  const keep = { ...form }
  const wasDirty = dirty.value
  apply(s, true)
  if (wasDirty) Object.assign(form, { maxmemory: keep.maxmemory, policy: keep.policy })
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
        <RedisConnection class="span-7" :status="status" @updated="onRotated" />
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
.fact code {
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

@container (max-width: 520px) {
  .rform-row {
    grid-template-columns: 1fr;
  }
}
</style>
