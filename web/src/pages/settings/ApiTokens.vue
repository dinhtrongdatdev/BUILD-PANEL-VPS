<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, useId } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { ApiToken } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import FormField from '../../components/ui/FormField.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { useNow } from '../../composables/useNow'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import { dateTime, timeAgo } from '../../utils/format'
import CopyValue from '../database/CopyValue.vue'

// "API": keys another program (a SaaS) uses to attach its customers' domains
// to a website through the remote API. The key is shown once, at creation;
// creating and revoking ask for the 2FA code (handled by the API layer).

const now = useNow()

const tokens = shallowRef<ApiToken[] | null>(null)
const loadError = ref('')
const loading = ref(false)

async function load(): Promise<void> {
  if (loading.value) return
  loading.value = true
  try {
    tokens.value = await api.apiTokens()
    loadError.value = ''
  } catch (e) {
    if (isHandled(e)) return
    if (tokens.value) toastError(e)
    else loadError.value = errorMessage(e)
  } finally {
    loading.value = false
  }
}

onMounted(load)

const revoking = ref(0)

async function revoke(t: ApiToken): Promise<void> {
  const ok = await confirmDialog({
    title: 'Thu hồi API token',
    message: `Thu hồi token “${t.name}”? Ứng dụng đang dùng nó sẽ bị từ chối ngay. Các tên miền khách đã thêm vẫn giữ nguyên.`,
    confirmText: 'Thu hồi',
    danger: true,
  })
  if (!ok) return
  revoking.value = t.id
  try {
    await api.revokeApiToken(t.id)
    toast.success(`Đã thu hồi token ${t.name}`)
    await load()
  } catch (e) {
    if (!isHandled(e)) toastError(e)
  } finally {
    revoking.value = 0
  }
}

// ---- the create dialog: form → the key, shown once ----

const formId = useId()
const open = ref(false)
const name = ref('')
const nameError = ref('')
const allSites = ref(true)
const chosen = ref<string[]>([])
const siteNames = ref<string[]>([])
const sitesError = ref('')
const ips = ref('')
const busy = ref(false)
const submitError = ref('')
const created = ref<{ key: string; token: ApiToken } | null>(null)

async function openCreate(): Promise<void> {
  open.value = true
  name.value = ''
  nameError.value = ''
  allSites.value = true
  chosen.value = []
  ips.value = ''
  submitError.value = ''
  sitesError.value = ''
  created.value = null
  try {
    siteNames.value = (await api.sites()).sites.map((s) => s.name)
  } catch (e) {
    if (!isHandled(e)) siteNames.value = []
  }
}

function close(): void {
  if (busy.value) return
  open.value = false
  created.value = null
}

async function submit(): Promise<void> {
  if (busy.value) return
  nameError.value = name.value.trim() ? '' : 'Đặt tên để nhận ra token sau này (ví dụ: tên ứng dụng SaaS).'
  sitesError.value = !allSites.value && chosen.value.length === 0 ? 'Chọn ít nhất một website.' : ''
  if (nameError.value || sitesError.value) return
  submitError.value = ''
  busy.value = true
  try {
    created.value = await api.createApiToken({
      name: name.value.trim(),
      sites: allSites.value ? [] : chosen.value,
      allow_ips: ips.value
        .split(/[\s,]+/)
        .map((s) => s.trim())
        .filter(Boolean),
    })
    await load()
  } catch (e) {
    if (!isHandled(e)) submitError.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

const baseUrl = computed(() => `${window.location.origin}/papi/v1`)
const exampleSite = computed(() => created.value?.token.sites[0] || siteNames.value[0] || 'ten-website')
const example = computed(() => {
  const key = created.value?.key ?? 'vpk_…'
  const u = `${baseUrl.value}/sites/${exampleSite.value}/domains`
  return [
    '# Thêm tên miền khách và xin SSL (trả 202, SSL đang cấp)',
    `curl -X POST ${u} \\`,
    `  -H "Authorization: Bearer ${key}" \\`,
    `  -H "Content-Type: application/json" \\`,
    `  -d '{"domain":"shop.khach.com"}'`,
    '',
    '# Hỏi trạng thái: "ssl" là pending | active | failed',
    `curl ${u}/shop.khach.com -H "Authorization: Bearer ${key}"`,
    '',
    '# Gỡ tên miền',
    `curl -X DELETE ${u}/shop.khach.com -H "Authorization: Bearer ${key}"`,
  ].join('\n')
})

function scope(t: ApiToken): string {
  return t.sites.length ? t.sites.join(', ') : 'Mọi website'
}
</script>

<template>
  <BaseCard
    title="API từ xa"
    subtitle="Token cho ứng dụng khác (ví dụ SaaS) tự thêm tên miền của khách vào website và cấp SSL"
    flush
  >
    <template #actions>
      <BaseButton size="sm" :loading="loading && !!tokens" @click="load">
        <template #icon><AppIcon name="refresh" :size="14" /></template>
        Làm mới
      </BaseButton>
      <BaseButton size="sm" variant="primary" @click="openCreate">
        <template #icon><AppIcon name="plus" :size="14" /></template>
        Tạo token
      </BaseButton>
    </template>
    <EmptyState v-if="!tokens && loadError" icon="alert" title="Không tải được danh sách token">
      {{ loadError }}
      <template #actions><BaseButton @click="load">Thử lại</BaseButton></template>
    </EmptyState>
    <EmptyState v-else-if="tokens && tokens.length === 0" icon="key" title="Chưa có API token nào">
      Tạo token rồi đưa cho ứng dụng của bạn. Ứng dụng gọi
      <code>POST /papi/v1/sites/&lt;website&gt;/domains</code> sau khi tên miền của khách đã xác minh trên Cloudflare;
      panel thêm tên miền vào website và tự xin chứng chỉ SSL.
      <template #actions>
        <BaseButton variant="primary" @click="openCreate">Tạo token</BaseButton>
      </template>
    </EmptyState>
    <div v-else class="table-wrap">
      <table role="table" class="table folds">
        <thead role="rowgroup">
          <tr role="row">
            <th role="columnheader" scope="col">Tên</th>
            <th role="columnheader" scope="col">Website</th>
            <th role="columnheader" scope="col">IP được phép</th>
            <th role="columnheader" scope="col">Tạo lúc</th>
            <th role="columnheader" scope="col">Dùng gần nhất</th>
            <th role="columnheader" scope="col" class="is-action">
              <span class="sr-only">Thao tác</span>
            </th>
          </tr>
        </thead>
        <tbody role="rowgroup">
          <template v-if="tokens">
            <tr role="row" v-for="t in tokens" :key="t.id">
              <td role="cell">
                <span class="is-strong">{{ t.name }}</span>
                <span class="cell-sub is-mono">{{ t.prefix }}…</span>
              </td>
              <td role="cell" data-label="Website">
                <BaseBadge v-if="!t.sites.length" tone="warn">Mọi website</BaseBadge>
                <span v-else class="wrap">{{ scope(t) }}</span>
              </td>
              <td role="cell" class="is-mono wrap" data-label="IP được phép">
                {{ t.allow_ips.length ? t.allow_ips.join(', ') : 'Mọi IP' }}
              </td>
              <td role="cell" class="is-nowrap is-num-left" data-label="Tạo lúc">
                {{ dateTime(t.created_at) }}
              </td>
              <td role="cell" class="is-nowrap is-num-left" data-label="Dùng gần nhất">
                <template v-if="t.last_used">
                  {{ timeAgo(t.last_used, now) }}
                  <span class="cell-sub is-mono">{{ t.last_ip }}</span>
                </template>
                <span v-else class="muted">Chưa dùng</span>
              </td>
              <td role="cell" class="is-action">
                <BaseButton
                  size="sm"
                  :loading="revoking === t.id"
                  :disabled="!!revoking && revoking !== t.id"
                  @click="revoke(t)"
                >
                  Thu hồi
                </BaseButton>
              </td>
            </tr>
          </template>
          <SkeletonRows v-else :cols="6" :rows="2" />
        </tbody>
      </table>
    </div>
  </BaseCard>

  <BaseModal
    :open="open"
    :title="created ? 'Token đã tạo' : 'Tạo API token'"
    :size="created ? 'lg' : 'md'"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="close"
  >
    <form v-if="!created" :id="formId" novalidate @submit.prevent="submit">
      <p class="modal-text">
        Ứng dụng dùng token này để thêm và gỡ tên miền của khách trên website. Panel tự xin chứng chỉ Let's Encrypt cho
        từng tên miền và tự gia hạn.
      </p>
      <FormField v-slot="f" label="Tên" :error="nameError">
        <input
          :id="f.id"
          v-model="name"
          class="input"
          maxlength="64"
          placeholder="saas-production"
          :aria-describedby="f.describedby"
          :aria-invalid="f.invalid || undefined"
          data-autofocus
        />
      </FormField>

      <fieldset class="field">
        <legend class="field-label">Website được phép</legend>
        <label class="check"><input v-model="allSites" type="radio" :value="true" /> Mọi website</label>
        <label class="check"><input v-model="allSites" type="radio" :value="false" /> Chỉ các website đã chọn</label>
        <div v-if="!allSites" class="sites">
          <label v-for="s in siteNames" :key="s" class="check">
            <input v-model="chosen" type="checkbox" :value="s" />
            <span class="is-mono">{{ s }}</span>
          </label>
          <p v-if="!siteNames.length" class="muted">Chưa có website nào.</p>
        </div>
        <p v-if="sitesError" class="field-error" role="alert">
          <AppIcon name="alert" :size="14" />
          <span>{{ sitesError }}</span>
        </p>
      </fieldset>

      <FormField
        v-slot="f"
        label="IP được phép (không bắt buộc)"
        hint="IP hoặc dải CIDR của máy chủ ứng dụng, cách nhau bởi dấu phẩy hoặc xuống dòng. Để trống: mọi IP."
      >
        <textarea
          :id="f.id"
          v-model="ips"
          class="input is-mono"
          rows="2"
          placeholder="203.0.113.10, 2001:db8::/64"
          spellcheck="false"
          :aria-describedby="f.describedby"
        />
      </FormField>

      <AlertBox v-if="submitError" tone="danger">{{ submitError }}</AlertBox>
    </form>

    <div v-else class="result">
      <AlertBox tone="warn">
        Sao chép token ngay: panel chỉ lưu mã băm của nó và sẽ không hiện lại. Mất token thì thu hồi và tạo token mới.
      </AlertBox>
      <CopyValue label="Token" :value="created.key" />
      <CopyValue label="Địa chỉ API" :value="baseUrl" />
      <div class="example">
        <p class="field-label">Cách gọi</p>
        <pre class="code">{{ example }}</pre>
      </div>
      <p class="modal-text hint">
        Gọi <code>POST</code> sau khi Custom Hostname trên Cloudflare đã <strong>active</strong>. Let's Encrypt kiểm tra
        qua <code>/.well-known/acme-challenge/</code>, nên Cloudflare phải chuyển đường dẫn này về VPS. Nếu panel đang
        dùng chứng chỉ tự ký, ứng dụng cần tin chứng chỉ đó (hoặc gắn tên miền có SSL cho panel). Mã mẫu, danh sách lỗi và bản cho công cụ AI ở
        mục Tài liệu API, bên dưới danh sách token.
      </p>
    </div>

    <template #footer>
      <template v-if="!created">
        <BaseButton :disabled="busy" @click="close">Hủy</BaseButton>
        <BaseButton type="submit" :form="formId" variant="primary" :loading="busy">
          <template #icon><AppIcon name="key" :size="14" /></template>
          Tạo token
        </BaseButton>
      </template>
      <BaseButton v-else variant="primary" data-autofocus @click="close">Đã lưu token</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.wrap {
  overflow-wrap: anywhere;
}
.muted {
  color: var(--text-2);
}
.sites {
  display: grid;
  gap: 4px;
  max-height: 180px;
  overflow: auto;
  padding: 6px 0 0 22px;
}
fieldset.field {
  border: 0;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 6px;
}
.result {
  display: grid;
  gap: 14px;
}
.example .field-label {
  margin-bottom: 6px;
}
.code {
  margin: 0;
  padding: 10px 12px;
  background: var(--surface-2);
  border-radius: var(--radius-sm);
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.hint {
  font-size: var(--fs-sm);
}
</style>
