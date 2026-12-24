<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { AttackerHours, AttackerRow, AttackersResp, FirewallBulkResp, FirewallBulkResult } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { useNow } from '../../composables/useNow'
import { confirmDialog } from '../../state/confirm'
import { toastError } from '../../state/toast'
import { num, timeAgo } from '../../utils/format'
import AttackerDetailDialog from './AttackerDetailDialog.vue'
import { ADMIN_HINT, WINDOWS, YOUR_IP_HINT, banBadge, bulkToast, sinceText, stamp } from './attackers'
import BanManyDialog from './BanManyDialog.vue'
import { canonicalAddr } from './net'

// "Địa chỉ tấn công": every address that failed to sign in, probed the panel
// or came too fast within a window, most attacks first, a page at a time.
// Ticked rows feed the bar above the table: "Chặn N IP" for those not banned,
// "Gỡ chặn N IP" for those that are. Administrators' addresses (and the
// caller's own) cannot be banned, so they cannot be ticked unless banned.
// The detail dialog is a v-model (`detail`), so the page can open it from
// the address bar (/security?ip=…#tan-cong).

const props = defineProps<{
  yourIp: string
  /** bumped by the page when bans changed elsewhere (or on "Làm mới"): the list is read again */
  refreshKey: number
}>()
const emit = defineEmits<{
  /** a ban was added or lifted here: the banned list is out of date */
  changed: []
}>()
const detailIp = defineModel<string>('detail', { default: '' })

const PAGE = 50
const DEBOUNCE_MS = 300

const hours = ref<AttackerHours>(24)
const query = ref('')
/** the search the next request uses (cleaned of what the server refuses) */
const applied = ref('')
const offset = ref(0)
const data = shallowRef<AttackersResp | null>(null)
/** the parameters of the rows on screen */
const shown = ref({ hours: 24 as AttackerHours, q: '', offset: 0 })
const loading = ref(false)
const error = ref('')
const now = useNow()
const searchId = useId()
let ctl: AbortController | null = null

async function load(): Promise<void> {
  ctl?.abort()
  const c = new AbortController()
  ctl = c
  loading.value = true
  const params = { hours: hours.value, q: applied.value, limit: PAGE, offset: offset.value }
  try {
    const r = await api.securityAttackers(params, { signal: c.signal })
    if (c !== ctl) return
    // past the end (the list shrank): show the last page instead
    if (!r.items.length && r.total > 0 && params.offset > 0) {
      offset.value = Math.floor((r.total - 1) / PAGE) * PAGE
      void load()
      return
    }
    data.value = r
    shown.value = { hours: params.hours, q: params.q, offset: params.offset }
    error.value = ''
    prune()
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

watch(hours, () => {
  offset.value = 0
  selected.value = new Set()
  void load()
})

watch(
  () => props.refreshKey,
  () => void load(),
)

// ---- search ----

let debounce: number | undefined

/** The server refuses LIKE wildcards and more than 45 characters. */
function clean(s: string): string {
  return s.replace(/[\s%_\\]/g, '').slice(0, 45)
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
const range = computed(() => {
  const from = shown.value.offset + 1
  return { from, to: shown.value.offset + rows.value.length }
})

function go(step: 1 | -1): void {
  const next = Math.max(0, offset.value + step * PAGE)
  if (next === offset.value || (step > 0 && next >= total.value)) return
  offset.value = next
  selected.value = new Set()
  // back to the top of the card when its head has scrolled away
  const el = document.getElementById('tan-cong')
  if (el && el.getBoundingClientRect().top < 0) el.scrollIntoView({ block: 'start' })
  void load()
}

// ---- who can be banned, selection ----

const isYou = (r: AttackerRow): boolean =>
  !!props.yourIp && canonicalAddr(r.ip) === canonicalAddr(props.yourIp)

/** why the address cannot be banned; "" = it can (or it is banned already) */
function banBlock(r: AttackerRow): string {
  if (r.banned) return ''
  if (r.admin) return ADMIN_HINT
  if (isYou(r)) return YOUR_IP_HINT
  return ''
}

const canSelect = (r: AttackerRow): boolean => r.banned || !banBlock(r)

/** the rows with what the template shows about them */
const view = computed(() =>
  rows.value.map((r) => ({ r, ban: banBadge(r), block: banBlock(r), you: isYou(r), selectable: canSelect(r) })),
)

const selected = ref(new Set<string>())
const selectable = computed(() => rows.value.filter(canSelect))
const chosen = computed(() => rows.value.filter((r) => selected.value.has(r.ip)))
const toBan = computed(() => chosen.value.filter((r) => !r.banned).map((r) => r.ip))
const toUnban = computed(() => chosen.value.filter((r) => r.banned).map((r) => r.ip))
const allSelected = computed(
  () => selectable.value.length > 0 && selectable.value.every((r) => selected.value.has(r.ip)),
)

function toggle(r: AttackerRow): void {
  const s = new Set(selected.value)
  if (s.has(r.ip)) s.delete(r.ip)
  else s.add(r.ip)
  selected.value = s
}

function toggleAll(): void {
  selected.value = allSelected.value ? new Set() : new Set(selectable.value.map((r) => r.ip))
}

/** keeps only ticked rows that are still on the page and can still be ticked */
function prune(): void {
  const keep = new Set(rows.value.filter((r) => selected.value.has(r.ip) && canSelect(r)).map((r) => r.ip))
  if (keep.size !== selected.value.size) selected.value = keep
}

function unselect(ips: string[]): void {
  const s = new Set(selected.value)
  for (const ip of ips) s.delete(ip)
  selected.value = s
}

// ---- ban, unban ----

const banOpen = ref(false)
const banIps = ref<string[]>([])
/** the address being unbanned, "*" for the ticked ones */
const unbanning = ref('')
const detailKey = ref(0)
/** addresses the last bulk action could not handle */
const refusals = ref<{ title: string; items: FirewallBulkResult[] } | null>(null)

function askBan(ips: string[]): void {
  if (!ips.length) return
  banIps.value = ips
  banOpen.value = true
}

function settle(kind: 'ban' | 'unban', r: FirewallBulkResp, failed: FirewallBulkResult[]): void {
  unselect(r.results.filter((x) => x.ok).map((x) => x.ip))
  refusals.value =
    failed.length && r.results.length > 1
      ? { title: `${failed.length} IP không ${kind === 'ban' ? 'chặn' : 'gỡ chặn'} được`, items: failed }
      : null
  if (r.done > 0) {
    void load()
    detailKey.value++
    emit('changed')
  }
}

function onBanned(r: FirewallBulkResp): void {
  banOpen.value = false
  // the dialog already toasted the outcome
  settle('ban', r, r.results.filter((x) => !x.ok))
}

async function askUnban(ips: string[], key: string): Promise<void> {
  if (!ips.length || unbanning.value) return
  const one = ips.length === 1
  const ok = await confirmDialog({
    title: one ? 'Gỡ chặn địa chỉ IP' : `Gỡ chặn ${ips.length} IP`,
    message: one
      ? `Gỡ chặn ${ips[0]}? Địa chỉ này sẽ kết nối lại được tới máy chủ.`
      : `Gỡ chặn ${ips.length} địa chỉ IP đã chọn? Các địa chỉ này sẽ kết nối lại được tới máy chủ.`,
    confirmText: 'Gỡ chặn',
  })
  if (!ok) return
  unbanning.value = key
  try {
    const r = await api.firewallUnbanMany(ips)
    settle('unban', r, bulkToast('unban', r))
  } catch (e) {
    toastError(e)
  } finally {
    unbanning.value = ''
  }
}

// ---- display ----

const since = computed(() => sinceText(shown.value.hours))
const ago = (ts: number): string => timeAgo(Math.min(ts, now.value), now.value)
</script>

<template>
  <BaseCard
    id="tan-cong"
    class="attackers"
    title="Địa chỉ tấn công"
    subtitle="Đăng nhập sai, dò đường dẫn panel hoặc gửi yêu cầu quá nhanh; nhiều nhất trước"
    flush
  >
    <template #actions>
      <div class="seg" role="group" aria-label="Khoảng thời gian">
        <button
          v-for="w in WINDOWS"
          :key="w.hours"
          type="button"
          class="seg-btn"
          :aria-pressed="hours === w.hours"
          @click="hours = w.hours"
        >
          {{ w.label }}
        </button>
      </div>
    </template>

    <div class="toolbar">
      <form class="search" role="search" @submit.prevent="search">
        <AppIcon name="search" />
        <label class="sr-only" :for="searchId">Tìm theo địa chỉ IP</label>
        <input
          :id="searchId"
          v-model="query"
          class="input"
          type="search"
          placeholder="Tìm theo IP, ví dụ 203.0.113"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          maxlength="45"
        />
      </form>
      <div class="tools">
        <span v-if="data" class="toolbar-text count" role="status">{{ num(total) }} địa chỉ {{ since }}</span>
        <BaseButton size="sm" :loading="loading && !!data" @click="load">
          <template #icon><AppIcon name="refresh" :size="14" /></template>
          Làm mới
        </BaseButton>
      </div>
    </div>

    <!-- actions on the ticked rows -->
    <div v-if="chosen.length" class="selbar" role="group" aria-label="Thao tác với các IP đã chọn">
      <span class="selbar-count">Đã chọn {{ chosen.length }} IP</span>
      <BaseButton v-if="toBan.length" size="sm" variant="danger" @click="askBan(toBan)">
        <template #icon><AppIcon name="ban" :size="14" /></template>
        Chặn {{ toBan.length }} IP
      </BaseButton>
      <BaseButton
        v-if="toUnban.length"
        size="sm"
        :loading="unbanning === '*'"
        :disabled="!!unbanning && unbanning !== '*'"
        @click="askUnban(toUnban, '*')"
      >
        <template #icon><AppIcon name="restore" :size="14" /></template>
        Gỡ chặn {{ toUnban.length }} IP
      </BaseButton>
      <BaseButton size="sm" variant="ghost" @click="selected = new Set()">Bỏ chọn</BaseButton>
    </div>

    <div v-if="refusals" class="toolbar-note">
      <AlertBox tone="warn">
        <div class="refusals-head">
          <strong>{{ refusals.title }}</strong>
          <button type="button" class="icon-btn icon-btn-sm" aria-label="Ẩn thông báo" @click="refusals = null">
            <AppIcon name="close" :size="14" />
          </button>
        </div>
        <ul class="refusals">
          <li v-for="x in refusals.items" :key="x.ip">
            <span class="mono">{{ x.ip }}</span>: {{ x.error || 'lỗi không rõ' }}
          </li>
        </ul>
      </AlertBox>
    </div>

    <EmptyState v-if="!data && error" icon="alert" title="Không tải được danh sách địa chỉ tấn công">
      {{ error }}
      <template #actions>
        <BaseButton @click="load">
          <template #icon><AppIcon name="refresh" :size="14" /></template>
          Thử lại
        </BaseButton>
      </template>
    </EmptyState>

    <EmptyState
      v-else-if="data && !rows.length"
      :icon="shown.q ? 'search' : 'shield'"
      :title="shown.q ? 'Không có IP nào khớp' : 'Không có địa chỉ nào tấn công'"
    >
      <template v-if="shown.q">Không có địa chỉ nào chứa “{{ shown.q }}” {{ since }}.</template>
      <template v-else>
        {{ since.charAt(0).toUpperCase() + since.slice(1) }} không có lần đăng nhập sai, dò đường dẫn hay gửi yêu cầu
        quá nhanh nào.
      </template>
    </EmptyState>

    <template v-else>
      <div class="table-wrap" :class="{ 'is-refreshing': loading && !!data }" :aria-busy="loading">
        <table role="table" class="table folds atable">
          <thead role="rowgroup">
            <tr role="row">
              <th role="columnheader" scope="col" class="col-check">
                <input
                  type="checkbox"
                  aria-label="Chọn tất cả IP trên trang này"
                  :checked="allSelected"
                  :indeterminate.prop="chosen.length > 0 && !allSelected"
                  :disabled="!selectable.length"
                  @change="toggleAll"
                />
              </th>
              <th role="columnheader" scope="col">Địa chỉ IP</th>
              <th role="columnheader" scope="col" class="is-num">Panel sai</th>
              <th role="columnheader" scope="col" class="is-num">SSH sai</th>
              <th role="columnheader" scope="col" class="is-num">Dò đường dẫn</th>
              <th role="columnheader" scope="col" class="is-num">Quá nhanh</th>
              <th role="columnheader" scope="col" class="col-first">Lần đầu</th>
              <th role="columnheader" scope="col">Lần cuối</th>
              <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
            </tr>
          </thead>
          <tbody role="rowgroup">
            <template v-if="data">
              <tr role="row"
                v-for="{ r, ban, block, you, selectable: canTick } in view"
                :key="r.ip"
                :class="{ 'is-selected': selected.has(r.ip) }"
              >
                <td role="cell" class="col-check" :title="canTick ? undefined : block">
                  <input
                    type="checkbox"
                    :aria-label="`Chọn ${r.ip}`"
                    :checked="selected.has(r.ip)"
                    :disabled="!canTick"
                    @change="toggle(r)"
                  />
                </td>
                <td role="cell" class="col-ip" data-label="Địa chỉ IP">
                  <button type="button" class="ip" :title="`Xem chi tiết ${r.ip}`" @click="detailIp = r.ip">
                    {{ r.ip }}
                  </button>
                  <span v-if="ban || r.admin || you" class="badges">
                    <BaseBadge v-if="ban" :tone="ban.tone" :title="ban.title">
                      <AppIcon name="ban" :size="12" />
                      {{ ban.text }}
                    </BaseBadge>
                    <BaseBadge v-if="r.admin" tone="accent" :title="ADMIN_HINT">
                      <AppIcon name="shield" :size="12" />
                      Quản trị viên
                    </BaseBadge>
                    <BaseBadge v-if="you" tone="ok" :title="YOUR_IP_HINT">IP của bạn</BaseBadge>
                  </span>
                </td>
                <td role="cell" class="is-num" :class="{ 'is-zero': !r.panel }" data-label="Panel sai">{{ num(r.panel) }}</td>
                <td role="cell" class="is-num" :class="{ 'is-zero': !r.ssh }" data-label="SSH sai">{{ num(r.ssh) }}</td>
                <td role="cell" class="is-num" :class="{ 'is-zero': !r.probes }" data-label="Dò đường dẫn">{{ num(r.probes) }}</td>
                <td role="cell" class="is-num" :class="{ 'is-zero': !r.rate_limited }" data-label="Quá nhanh">{{ num(r.rate_limited) }}</td>
                <td role="cell" class="is-nowrap col-first" data-label="Lần đầu">
                  {{ ago(r.first_seen) }}
                  <span class="cell-sub">{{ stamp(r.first_seen) }}</span>
                </td>
                <td role="cell" class="is-nowrap" data-label="Lần cuối">
                  {{ ago(r.last_seen) }}
                  <span class="cell-sub">{{ stamp(r.last_seen) }}</span>
                </td>
                <td role="cell" class="is-action">
                  <span class="row-actions">
                    <BaseButton
                      v-if="r.banned"
                      size="sm"
                      :loading="unbanning === r.ip"
                      :disabled="!!unbanning && unbanning !== r.ip"
                      @click="askUnban([r.ip], r.ip)"
                    >
                      Gỡ chặn<span class="sr-only"> {{ r.ip }}</span>
                    </BaseButton>
                    <span v-else class="btn-wrap" :title="block || undefined">
                      <BaseButton size="sm" :disabled="!!block" @click="askBan([r.ip])">
                        Chặn<span class="sr-only"> {{ r.ip }}</span>
                      </BaseButton>
                    </span>
                    <BaseButton size="sm" variant="ghost" @click="detailIp = r.ip">
                      Chi tiết<span class="sr-only"> {{ r.ip }}</span>
                    </BaseButton>
                  </span>
                </td>
              </tr>
            </template>
            <SkeletonRows v-else :cols="9" :rows="6" />
          </tbody>
        </table>
      </div>
      <div v-if="data && total > 0" class="table-foot">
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

    <BanManyDialog :open="banOpen" :ips="banIps" @close="banOpen = false" @done="onBanned" />
    <AttackerDetailDialog
      :ip="detailIp"
      :hours="hours"
      :your-ip="yourIp"
      :refresh-key="detailKey"
      :unbanning="!!detailIp && unbanning === detailIp"
      @close="detailIp = ''"
      @ban="(ip) => askBan([ip])"
      @unban="(ip) => askUnban([ip], ip)"
    />
  </BaseCard>
</template>

<style scoped>
/* a jump to #tan-cong (and paging) lands below the sticky top bar */
.attackers {
  scroll-margin-top: 64px;
}
.tools {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
}
.count {
  font-size: var(--fs-sm);
  font-variant-numeric: tabular-nums;
}
.selbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 8px;
  padding: 8px 16px;
  border-bottom: 1px solid var(--border);
  background: var(--accent-soft);
  font-size: var(--fs-sm);
}
.selbar-count {
  margin-right: 6px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.refusals-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
}
.refusals-head .icon-btn {
  margin: -4px -6px -4px 0;
}
.refusals {
  margin: 2px 0 0;
  padding-left: 18px;
}
.refusals li {
  overflow-wrap: anywhere;
}
.mono {
  font-family: var(--font-mono);
}
.atable .col-check {
  width: 1%;
  padding-right: 4px;
}
.atable .col-check input {
  display: block;
  width: 16px;
  height: 16px;
  margin: 0;
  accent-color: var(--accent-solid);
}
.atable .col-check input:disabled {
  cursor: not-allowed;
}
.atable tr.is-selected td {
  background: var(--accent-soft);
}
.col-ip {
  min-width: 150px;
}
/* the address opens the detail */
.ip {
  padding: 0;
  border: 0;
  border-radius: 2px;
  background: none;
  color: var(--text);
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  font-weight: 600;
  text-align: left;
  overflow-wrap: anywhere;
}
.ip:hover {
  color: var(--accent);
}
.badges {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  margin-top: 4px;
}
.atable .is-zero {
  color: var(--text-3);
}
.row-actions {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
.btn-wrap {
  display: inline-flex;
}
.pager {
  display: inline-flex;
  gap: 6px;
}

@container page (max-width: 760px) {
  .atable.folds tbody tr:not(.skeleton-row) td.col-check:first-child {
    flex: none;
  }
  .atable.folds tbody tr:not(.skeleton-row) td.col-ip:nth-child(n) {
    flex: 1 1 70%;
  }
}
/* narrower: the first time is in the address's detail, its buttons stay in sight */
@container page (min-width: 761px) and (max-width: 1080px) {
  .atable .col-first {
    display: none;
  }
}
</style>
