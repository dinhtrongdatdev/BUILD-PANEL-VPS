<script setup lang="ts">
import { computed, ref, shallowRef, useId } from 'vue'
import { RouterLink } from 'vue-router'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { CustomDomain, Site } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import FormField from '../../components/ui/FormField.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { usePolling } from '../../composables/usePolling'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import { dateOnly, dateTime, timeAgo } from '../../utils/format'

// "Tên miền khách": customers' names attached to the website through the
// remote API (Settings → API) or by hand. Each has its own Let's Encrypt
// certificate; the list refreshes while one is being issued.
const props = defineProps<{ site: Site; now: number }>()

const domains = shallowRef<CustomDomain[] | null>(null)
const loadError = ref('')
const query = ref('')

const pending = computed(() => !!domains.value?.some((d) => d.ssl === 'pending'))

const poll = usePolling(async (signal) => {
  try {
    domains.value = await api.customDomains(props.site.name, { signal })
    loadError.value = ''
  } catch (e) {
    if (isHandled(e) || signal.aborted) return
    if (!domains.value) loadError.value = errorMessage(e)
  }
}, 10000)

const shown = computed(() => {
  const q = query.value.trim().toLowerCase()
  const all = domains.value ?? []
  return q ? all.filter((d) => d.domain.includes(q)) : all
})

const counts = computed(() => {
  const c = { active: 0, pending: 0, failed: 0 }
  for (const d of domains.value ?? []) {
    if (d.ssl === 'active') c.active++
    else if (d.ssl === 'failed') c.failed++
    else c.pending++
  }
  return c
})

const SSL: Record<string, { label: string; tone: 'ok' | 'warn' | 'danger' | 'neutral' }> = {
  active: { label: 'Đã có SSL', tone: 'ok' },
  pending: { label: 'Đang cấp SSL', tone: 'neutral' },
  failed: { label: 'Cấp SSL lỗi', tone: 'danger' },
}
const sslOf = (d: CustomDomain) => SSL[d.ssl] ?? SSL.pending

function addedBy(d: CustomDomain): string {
  return d.added_by.startsWith('api:') ? `API (${d.added_by.slice(4)})` : d.added_by || 'hệ thống'
}

const busy = ref('')

async function retry(d: CustomDomain): Promise<void> {
  busy.value = d.domain
  try {
    await api.retryCustomDomain(props.site.name, d.domain)
    toast.success(`Đang xin lại chứng chỉ cho ${d.domain}`)
    poll.refresh()
  } catch (e) {
    if (!isHandled(e)) toastError(e)
  } finally {
    busy.value = ''
  }
}

async function remove(d: CustomDomain): Promise<void> {
  const ok = await confirmDialog({
    title: 'Gỡ tên miền khách',
    message: `Gỡ ${d.domain} khỏi website ${props.site.name}? Tên miền ngừng được phục vụ ngay và chứng chỉ của nó bị xóa. Ứng dụng SaaS có thể thêm lại qua API.`,
    confirmText: 'Gỡ tên miền',
    danger: true,
  })
  if (!ok) return
  busy.value = d.domain
  try {
    await api.removeCustomDomain(props.site.name, d.domain)
    toast.success(`Đã gỡ ${d.domain}`)
    poll.refresh()
  } catch (e) {
    if (!isHandled(e)) toastError(e)
  } finally {
    busy.value = ''
  }
}

// ---- add by hand ----

const formId = useId()
const addOpen = ref(false)
const addName = ref('')
const addError = ref('')
const adding = ref(false)

function openAdd(): void {
  addOpen.value = true
  addName.value = ''
  addError.value = ''
}

async function add(): Promise<void> {
  if (adding.value) return
  if (!addName.value.trim()) {
    addError.value = 'Nhập tên miền của khách.'
    return
  }
  adding.value = true
  addError.value = ''
  try {
    const d = await api.addCustomDomain(props.site.name, addName.value.trim())
    toast.success(`Đã thêm ${d.domain}, đang xin chứng chỉ SSL`)
    addOpen.value = false
    poll.refresh()
  } catch (e) {
    if (!isHandled(e)) addError.value = errorMessage(e)
  } finally {
    adding.value = false
  }
}
</script>

<template>
  <BaseCard
    title="Tên miền khách"
    subtitle="Tên miền của khách hàng gắn vào website qua API, mỗi tên miền một chứng chỉ SSL riêng"
    flush
  >
    <template #actions>
      <input
        v-if="domains && domains.length > 8"
        v-model="query"
        class="input search"
        type="search"
        placeholder="Tìm tên miền"
        aria-label="Tìm tên miền khách"
      />
      <BaseButton size="sm" @click="openAdd">
        <template #icon><AppIcon name="plus" :size="14" /></template>
        Thêm tay
      </BaseButton>
    </template>

    <EmptyState v-if="!domains && loadError" icon="alert" title="Không tải được tên miền khách">
      {{ loadError }}
      <template #actions><BaseButton @click="poll.refresh()">Thử lại</BaseButton></template>
    </EmptyState>
    <EmptyState v-else-if="domains && domains.length === 0" icon="globe" title="Chưa có tên miền khách nào">
      Ứng dụng SaaS thêm tên miền của khách bằng API token (tạo trong
      <RouterLink :to="{ name: 'settings', query: { tab: 'api' } }">Cài đặt → API cho ứng dụng</RouterLink>). Panel phục vụ tên miền
      ngay và tự xin chứng chỉ Let's Encrypt.
    </EmptyState>
    <template v-else>
      <p v-if="domains" class="summary">
        {{ domains.length }} tên miền · {{ counts.active }} có SSL
        <template v-if="counts.pending"> · {{ counts.pending }} đang cấp</template>
        <template v-if="counts.failed">
          · <span class="bad">{{ counts.failed }} lỗi</span></template
        >
        <span v-if="pending" class="spinner-inline" aria-hidden="true" />
      </p>
      <div class="table-wrap">
        <table role="table" class="table folds">
          <thead role="rowgroup">
            <tr role="row">
              <th role="columnheader" scope="col">Tên miền</th>
              <th role="columnheader" scope="col">SSL</th>
              <th role="columnheader" scope="col">Hết hạn</th>
              <th role="columnheader" scope="col">Thêm bởi</th>
              <th role="columnheader" scope="col" class="is-action">
                <span class="sr-only">Thao tác</span>
              </th>
            </tr>
          </thead>
          <tbody role="rowgroup">
            <template v-if="domains">
              <tr role="row" v-for="d in shown" :key="d.domain">
                <td role="cell" class="is-strong is-mono name">
                  <a :href="`https://${d.domain}`" target="_blank" rel="noopener noreferrer">{{ d.domain }}</a>
                </td>
                <td role="cell" data-label="SSL">
                  <BaseBadge :tone="sslOf(d).tone">{{ sslOf(d).label }}</BaseBadge>
                  <BaseBadge v-if="d.test" tone="warn">CA thử nghiệm</BaseBadge>
                  <span v-if="d.error" class="cell-sub err" :title="d.error">{{ d.error }}</span>
                  <span v-else-if="d.ssl === 'failed' || (d.ssl === 'pending' && d.last_try)" class="cell-sub">
                    Thử lúc {{ timeAgo(d.last_try, now) }}
                  </span>
                </td>
                <td role="cell" class="is-nowrap is-num-left" data-label="Hết hạn">
                  <template v-if="d.expires_at">{{ dateOnly(d.expires_at) }}</template>
                  <span v-else class="muted">—</span>
                </td>
                <td role="cell" class="is-nowrap" data-label="Thêm bởi">
                  {{ addedBy(d) }}
                  <span class="cell-sub" :title="dateTime(d.created_at)">{{ timeAgo(d.created_at, now) }}</span>
                </td>
                <td role="cell" class="is-action">
                  <div class="actions">
                    <BaseButton
                      v-if="d.ssl !== 'pending' || !d.job || d.job.state !== 'running'"
                      size="sm"
                      :loading="busy === d.domain"
                      :disabled="!!busy && busy !== d.domain"
                      @click="retry(d)"
                    >
                      {{ d.ssl === 'active' ? 'Gia hạn' : 'Xin lại SSL' }}
                    </BaseButton>
                    <BaseButton size="sm" variant="ghost" :disabled="!!busy" @click="remove(d)">
                      <template #icon><AppIcon name="trash" :size="14" /></template>
                      Gỡ
                    </BaseButton>
                  </div>
                </td>
              </tr>
              <tr role="row" v-if="shown.length === 0">
                <td role="cell" colspan="5" class="muted">Không có tên miền nào khớp “{{ query }}”.</td>
              </tr>
            </template>
            <SkeletonRows v-else :cols="5" :rows="3" />
          </tbody>
        </table>
      </div>
    </template>
  </BaseCard>

  <BaseModal :open="addOpen" title="Thêm tên miền khách" size="md" :dismissible="!adding" @close="addOpen = false">
    <form :id="formId" novalidate @submit.prevent="add">
      <p class="modal-text">
        Tên miền được thêm vào website <strong>{{ site.name }}</strong> và panel xin chứng chỉ Let's Encrypt riêng cho
        nó. Tên miền cần đã trỏ về VPS (trực tiếp hoặc qua Cloudflare).
      </p>
      <FormField v-slot="f" label="Tên miền" :error="addError">
        <input
          :id="f.id"
          v-model="addName"
          class="input is-mono"
          placeholder="shop.khach.com"
          autocapitalize="none"
          spellcheck="false"
          :aria-describedby="f.describedby"
          :aria-invalid="f.invalid || undefined"
          data-autofocus
        />
      </FormField>
      <AlertBox tone="info">Ứng dụng thường thêm tên miền qua API; thêm tay dùng khi cần thử hoặc sửa nhanh.</AlertBox>
    </form>
    <template #footer>
      <BaseButton :disabled="adding" @click="addOpen = false">Hủy</BaseButton>
      <BaseButton type="submit" :form="formId" variant="primary" :loading="adding">
        <template #icon><AppIcon name="plus" :size="14" /></template>
        Thêm tên miền
      </BaseButton>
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
.summary {
  margin: 0;
  padding: 10px 16px;
  font-size: var(--fs-sm);
  color: var(--text-2);
  border-bottom: 1px solid var(--border);
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}
.bad,
.err {
  color: var(--danger);
}
.name {
  min-width: 14rem;
  overflow-wrap: anywhere;
}
.err {
  display: block;
  max-width: 22rem;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.actions {
  display: flex;
  gap: 6px;
  justify-content: flex-end;
}
.search {
  width: 180px;
}
.spinner-inline {
  width: 12px;
  height: 12px;
  border: 2px solid var(--border-strong);
  border-top-color: var(--accent);
  border-radius: 50%;
  animation: spin 0.8s linear infinite;
}
@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
</style>
