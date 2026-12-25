<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Ban, BansResp } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { useNow } from '../../composables/useNow'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import { dateTime, num, timeLeft } from '../../utils/format'

// "IP đang bị chặn": every ban in force, longest first, a page at a time,
// searchable by address or reason.

const props = defineProps<{
  /** bumped by the page when bans changed elsewhere (or on "Làm mới"): the list is read again */
  refreshKey: number
}>()
const emit = defineEmits<{
  /** an address was unbanned here */
  changed: []
}>()

const PAGE = 50
const DEBOUNCE_MS = 300
const MAX_QUERY_BYTES = 45

const query = ref('')
/** the search the next request uses (cleaned of what the server refuses) */
const applied = ref('')
const offset = ref(0)
const data = shallowRef<BansResp | null>(null)
/** the parameters of the rows on screen */
const shown = ref({ q: '', offset: 0 })
const loading = ref(false)
const error = ref('')
const unbanning = ref('')
const now = useNow()
const searchId = useId()
let ctl: AbortController | null = null

async function load(): Promise<void> {
  ctl?.abort()
  const c = new AbortController()
  ctl = c
  loading.value = true
  const params = { q: applied.value, limit: PAGE, offset: offset.value }
  try {
    const r = await api.firewallBans(params, { signal: c.signal })
    if (c !== ctl) return
    // past the end (the list shrank): show the last page instead
    if (!r.items.length && r.total > 0 && params.offset > 0) {
      offset.value = Math.floor((r.total - 1) / PAGE) * PAGE
      void load()
      return
    }
    data.value = r
    shown.value = { q: params.q, offset: params.offset }
    error.value = ''
  } catch (e) {
    if (c !== ctl || isHandled(e)) return
    if (data.value) toastError(e)
    else error.value = errorMessage(e)
  } finally {
    if (c === ctl) {
      loading.value = false
      ctl = null
    }
  }
}

onMounted(load)

watch(
  () => props.refreshKey,
  () => void load(),
)

// ---- search ----

let debounce: number | undefined
const encoder = new TextEncoder()

/** The server refuses LIKE wildcards and more than 45 bytes. */
function clean(s: string): string {
  let q = s.replace(/[%_\\]/g, '').trim()
  while (encoder.encode(q).length > MAX_QUERY_BYTES) q = q.slice(0, -1)
  return q.trim()
}

function search(): void {
  window.clearTimeout(debounce)
  const q = clean(query.value)
  if (q === applied.value) return
  applied.value = q
  offset.value = 0
  void load()
}

watch(query, () => {
  window.clearTimeout(debounce)
  debounce = window.setTimeout(search, DEBOUNCE_MS)
})

onBeforeUnmount(() => {
  window.clearTimeout(debounce)
  ctl?.abort()
})

// ---- paging ----

const rows = computed(() => data.value?.items ?? [])
const total = computed(() => data.value?.total ?? 0)
const range = computed(() => ({ from: shown.value.offset + 1, to: shown.value.offset + rows.value.length }))

function go(step: 1 | -1): void {
  const next = Math.max(0, offset.value + step * PAGE)
  if (next === offset.value || (step > 0 && next >= total.value)) return
  offset.value = next
  // back to the top of the card when its head has scrolled away
  const el = document.getElementById('ip-bi-chan')
  if (el && el.getBoundingClientRect().top < 0) el.scrollIntoView({ block: 'start' })
  void load()
}

// ---- unban ----

async function unban(ban: Ban): Promise<void> {
  const ok = await confirmDialog({
    title: 'Gỡ chặn địa chỉ IP',
    message: `Gỡ chặn ${ban.ip}? Địa chỉ này sẽ kết nối lại được tới máy chủ.`,
    confirmText: 'Gỡ chặn',
  })
  if (!ok) return
  unbanning.value = ban.ip
  try {
    await api.firewallUnban(ban.ip)
    toast.success(`Đã gỡ chặn ${ban.ip}`)
    emit('changed')
    await load()
  } catch (e) {
    toastError(e)
  } finally {
    unbanning.value = ''
  }
}

defineExpose({ load })
</script>

<template>
  <!-- adding a ban is the page's own "Chặn IP" button -->
  <BaseCard id="ip-bi-chan" title="IP đang bị chặn" :subtitle="data ? `${num(data.all)} địa chỉ` : undefined" flush>
    <EmptyState v-if="!data && error" icon="alert" title="Không tải được danh sách IP bị chặn">
      {{ error }}
      <template #actions>
        <BaseButton @click="load">
          <template #icon><AppIcon name="refresh" :size="14" /></template>
          Thử lại
        </BaseButton>
      </template>
    </EmptyState>

    <EmptyState v-else-if="data && !data.all" icon="shield" title="Không có IP nào đang bị chặn">
      Các địa chỉ dò mật khẩu hoặc quét cổng sẽ tự động xuất hiện ở đây.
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
            placeholder="Tìm theo IP hoặc lý do, ví dụ 203.0.113 hoặc SSH"
            autocomplete="off"
            autocapitalize="none"
            spellcheck="false"
            maxlength="45"
          />
        </form>
        <span v-if="data && shown.q" class="toolbar-text count" role="status">
          {{ num(total) }} / {{ num(data.all) }} địa chỉ khớp
        </span>
      </div>

      <EmptyState v-if="data && !rows.length" icon="search" title="Không có IP nào khớp">
        Không có địa chỉ bị chặn nào chứa “{{ shown.q }}” trong địa chỉ hay lý do.
      </EmptyState>

      <template v-else>
        <div class="table-wrap" :class="{ 'is-refreshing': loading && !!data }" :aria-busy="loading">
          <table role="table" class="table folds">
            <thead role="rowgroup">
              <tr role="row">
                <th role="columnheader" scope="col">Địa chỉ IP</th>
                <th role="columnheader" scope="col">Lý do</th>
                <th role="columnheader" scope="col">Hết hạn</th>
                <th role="columnheader" scope="col" class="is-num">Số lần</th>
                <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
              </tr>
            </thead>
            <tbody role="rowgroup">
              <template v-if="data">
                <tr role="row" v-for="b in rows" :key="b.ip">
                  <td role="cell" class="is-mono is-strong">
                    {{ b.ip }}
                    <BaseBadge v-if="b.at_cloudflare" tone="neutral" title="Cũng bị chặn ngay tại Cloudflare">Cloudflare</BaseBadge>
                  </td>
                  <td role="cell" data-label="Lý do">{{ b.reason || '–' }}</td>
                  <td role="cell" data-label="Hết hạn">
                    <template v-if="b.until > 0">
                      {{ dateTime(b.until) }}
                      <span class="cell-sub">{{ timeLeft(b.until, now) }}</span>
                    </template>
                    <template v-else>Vĩnh viễn</template>
                  </td>
                  <td role="cell" class="is-num" data-label="Số lần">{{ b.count }}</td>
                  <td role="cell" class="is-action">
                    <BaseButton
                      size="sm"
                      :loading="unbanning === b.ip"
                      :disabled="!!unbanning && unbanning !== b.ip"
                      @click="unban(b)"
                    >
                      Gỡ chặn<span class="sr-only"> {{ b.ip }}</span>
                    </BaseButton>
                  </td>
                </tr>
              </template>
              <SkeletonRows v-else :cols="5" :rows="4" />
            </tbody>
          </table>
        </div>
        <div v-if="data && total > PAGE" class="table-foot">
          <span>{{ num(range.from) }}–{{ num(range.to) }} / {{ num(total) }}</span>
          <span class="pager">
            <BaseButton size="sm" :disabled="offset === 0" @click="go(-1)">
              <template #icon><AppIcon name="arrow-left" :size="14" /></template>
              Trước
            </BaseButton>
            <BaseButton size="sm" :disabled="offset + PAGE >= total" @click="go(1)">
              Sau
              <AppIcon name="chevron-right" :size="14" />
            </BaseButton>
          </span>
        </div>
      </template>
    </template>
  </BaseCard>
</template>

<style scoped>
.count {
  font-size: var(--fs-sm);
  font-variant-numeric: tabular-nums;
}
.pager {
  display: inline-flex;
  gap: 6px;
}
</style>
