<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { CloudflareBlocked, CloudflareBlockedResp, CloudflareResp } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { useNow } from '../../composables/useNow'
import { usePolling } from '../../composables/usePolling'
import { confirmDialog } from '../../state/confirm'
import { toastError } from '../../state/toast'
import { dateTime, num, timeAgo, timeLeft } from '../../utils/format'
import CloudflareDialog from '../health/CloudflareDialog.vue'
import { bulkToast } from './attackers'

// "IP đang chặn ở Cloudflare", beside the list of the VPS's own bans: which
// addresses Cloudflare refuses for this panel, newest first, on which domains
// and until when. Mounted while its tab is open, and read again every few
// seconds: Cloudflare follows the bans with a short delay.
const props = defineProps<{
  /** bumped by the page when bans changed elsewhere (or on "Làm mới") */
  refreshKey: number
}>()
const emit = defineEmits<{
  /** an address was unbanned here */
  changed: []
}>()

const PAGE = 50
const query = ref('')
const q = ref('')
const offset = ref(0)
const cf = shallowRef<CloudflareResp | null>(null)
const data = shallowRef<CloudflareBlockedResp | null>(null)
const error = ref('')
const loading = ref(false)
const unbanning = ref('')
const connecting = ref(false)
const now = useNow()
const searchId = useId()

const poll = usePolling(async (signal) => {
  try {
    for (;;) {
      const want = { q: q.value, limit: PAGE, offset: offset.value }
      const [k, r] = await Promise.all([api.cloudflare({ signal }), api.cloudflareBlocked(want, { signal })])
      cf.value = k
      if (want.q !== q.value || want.offset !== offset.value) continue // another page or search meanwhile
      if (!r.items.length && r.total > 0 && want.offset > 0) {
        offset.value = Math.floor((r.total - 1) / PAGE) * PAGE // the list shrank
        continue
      }
      data.value = r
      error.value = ''
      return
    }
  } catch (e) {
    if (!isHandled(e) && !data.value) error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
}, 5000)
function again(): void {
  loading.value = true
  poll.refresh()
}
watch([q, offset, () => props.refreshKey], again)

let wait: number | undefined
function search(): void {
  window.clearTimeout(wait)
  offset.value = 0
  q.value = query.value.replace(/[%_\\]/g, '').trim() // the server refuses wildcards
}
watch(query, () => {
  window.clearTimeout(wait)
  wait = window.setTimeout(search, 300)
})
onBeforeUnmount(() => window.clearTimeout(wait))

const rows = computed(() => data.value?.items ?? [])
const total = computed(() => data.value?.total ?? 0)
const connected = computed(() => !!cf.value?.conns.length)
const failed = computed(() => cf.value?.conns.filter((k) => k.error) ?? [])

async function unban(b: CloudflareBlocked): Promise<void> {
  const ok = await confirmDialog({
    title: 'Gỡ chặn địa chỉ IP',
    message: `Gỡ chặn ${b.ip}? Địa chỉ này sẽ vào lại được website và máy chủ, cả qua Cloudflare.`,
    confirmText: 'Gỡ chặn',
  })
  if (!ok) return
  unbanning.value = b.ip
  try {
    bulkToast('unban', await api.firewallUnbanMany([b.ip]))
    emit('changed')
    again()
  } catch (e) {
    toastError(e)
  } finally {
    unbanning.value = ''
  }
}

function onConnections(r: CloudflareResp): void {
  cf.value = r
  again()
}
</script>

<template>
  <BaseCard title="IP đang chặn ở Cloudflare" :subtitle="data && connected ? `${num(data.all)} địa chỉ` : undefined" flush>
    <template v-if="connected" #actions>
      <BaseButton size="sm" @click="connecting = true">
        <template #icon><AppIcon :name="failed.length ? 'alert' : 'cloud'" :size="14" /></template>
        Tài khoản Cloudflare
      </BaseButton>
    </template>

    <EmptyState v-if="!data && error" icon="alert" title="Không tải được danh sách IP chặn ở Cloudflare">
      {{ error }}
      <template #actions>
        <BaseButton @click="again">
          <template #icon><AppIcon name="refresh" :size="14" /></template>
          Thử lại
        </BaseButton>
      </template>
    </EmptyState>

    <EmptyState v-else-if="cf && !connected" icon="cloud" title="Chưa kết nối Cloudflare">
      Kết nối tài khoản để IP bị chặn mà đi qua Cloudflare bị từ chối ngay tại đó, không còn tới VPS.
      <template #actions>
        <BaseButton variant="primary" @click="connecting = true">Kết nối Cloudflare</BaseButton>
      </template>
    </EmptyState>

    <template v-else>
      <AlertBox v-for="k in failed" :key="k.id" tone="danger" class="note">
        {{ k.account || 'Cloudflare' }}: {{ k.error }}. Danh sách ở Cloudflare có thể chưa khớp với IP đang bị chặn trên panel.
      </AlertBox>
      <AlertBox v-if="cf?.missing.length" tone="warn" class="note">
        Chưa có token quản lý: {{ cf.missing.slice(0, 5).join(', ') }}{{ cf.missing.length > 5 ? '…' : '' }}. IP bị chặn ở đó
        chỉ bị từ chối trên VPS.
      </AlertBox>

      <EmptyState v-if="data && !data.all" icon="shield" title="Không có IP nào đang bị chặn ở Cloudflare">
        IP bị chặn trên panel mà có truy cập website qua Cloudflare sẽ xuất hiện ở đây sau khoảng 15 giây.
      </EmptyState>

      <template v-else>
        <div class="toolbar">
          <form class="search" role="search" @submit.prevent="search">
            <AppIcon name="search" />
            <label class="sr-only" :for="searchId">Tìm theo địa chỉ IP hoặc lý do chặn</label>
            <input
              :id="searchId"
              v-model="query"
              class="input"
              type="search"
              placeholder="Tìm theo IP hoặc lý do"
              autocomplete="off"
              autocapitalize="none"
              spellcheck="false"
              maxlength="45"
            />
          </form>
          <span v-if="data && q" class="toolbar-text count" role="status">{{ num(total) }} / {{ num(data.all) }} địa chỉ khớp</span>
        </div>

        <EmptyState v-if="data && !rows.length" icon="search" title="Không có IP nào khớp">
          Không có địa chỉ nào chứa “{{ q }}” trong địa chỉ hay lý do.
        </EmptyState>
        <div v-else class="table-wrap" :class="{ 'is-refreshing': loading && !!data }" :aria-busy="loading">
          <table role="table" class="table folds">
            <thead role="rowgroup">
              <tr role="row">
                <th role="columnheader" scope="col">Địa chỉ IP</th>
                <th role="columnheader" scope="col">Lý do</th>
                <th role="columnheader" scope="col">Tên miền</th>
                <th role="columnheader" scope="col">Đưa lên lúc</th>
                <th role="columnheader" scope="col">Hết hạn</th>
                <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
              </tr>
            </thead>
            <tbody role="rowgroup">
              <template v-if="data">
                <tr v-for="b in rows" :key="b.ip" role="row">
                  <td role="cell" class="is-mono is-strong">{{ b.ip }}</td>
                  <td role="cell" data-label="Lý do">{{ b.reason || '–' }}</td>
                  <td role="cell" data-label="Tên miền">
                    <span v-for="d in b.domains" :key="d" class="domain">{{ d }}</span>
                    <template v-if="!b.domains.length">–</template>
                  </td>
                  <td role="cell" data-label="Đưa lên lúc">
                    {{ dateTime(b.since) }}
                    <span class="cell-sub">{{ timeAgo(b.since, now) }}</span>
                  </td>
                  <td role="cell" data-label="Hết hạn">
                    <template v-if="b.until">
                      {{ dateTime(b.until) }}
                      <span class="cell-sub">{{ timeLeft(b.until, now) }}</span>
                    </template>
                    <BaseBadge v-else tone="neutral" title="Lệnh chặn đã hết, panel đang gỡ luật ở Cloudflare">Đang gỡ</BaseBadge>
                  </td>
                  <td role="cell" class="is-action">
                    <BaseButton v-if="b.until" size="sm" :loading="unbanning === b.ip" :disabled="!!unbanning && unbanning !== b.ip" @click="unban(b)">
                      Gỡ chặn<span class="sr-only"> {{ b.ip }}</span>
                    </BaseButton>
                  </td>
                </tr>
              </template>
              <SkeletonRows v-else :cols="6" :rows="4" />
            </tbody>
          </table>
        </div>
        <div v-if="total > PAGE" class="table-foot">
          <span>{{ num(offset + 1) }}–{{ num(offset + rows.length) }} / {{ num(total) }}</span>
          <span class="pager">
            <BaseButton size="sm" :disabled="offset === 0" @click="offset = Math.max(0, offset - PAGE)">
              <template #icon><AppIcon name="arrow-left" :size="14" /></template>
              Trước
            </BaseButton>
            <BaseButton size="sm" :disabled="offset + PAGE >= total" @click="offset += PAGE">
              Sau
              <AppIcon name="chevron-right" :size="14" />
            </BaseButton>
          </span>
        </div>
      </template>
      <p class="hint">
        Chỉ gồm IP do panel này đưa lên; luật tự tạo trên trang Cloudflare không hiện ở đây. Gỡ chặn hoặc hết hạn thì panel tự
        gỡ luôn ở Cloudflare.
      </p>
    </template>

    <CloudflareDialog :open="connecting" :data="cf" @close="connecting = false" @changed="onConnections" />
  </BaseCard>
</template>

<style scoped>
.note {
  margin: 12px 16px;
}
.count {
  font-size: var(--fs-sm);
  font-variant-numeric: tabular-nums;
}
.domain {
  display: block;
  overflow-wrap: anywhere;
}
.pager {
  display: inline-flex;
  gap: 6px;
}
.hint {
  margin: 0;
  padding: 10px 16px;
  border-top: 1px solid var(--border);
  font-size: var(--fs-sm);
  color: var(--text-2);
}
</style>
