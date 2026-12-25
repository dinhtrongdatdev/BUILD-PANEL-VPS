<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { CloudflareResp, SuspectsFilter, TrafficSuspect, TrafficSuspectsResp } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import { useNow } from '../../composables/useNow'
import { usePolling } from '../../composables/usePolling'
import { confirmDialog } from '../../state/confirm'
import { toastError } from '../../state/toast'
import { num, timeAgo, timeLeft } from '../../utils/format'
import { bulkToast } from '../security/attackers'
import BanManyDialog from '../security/BanManyDialog.vue'
import CloudflareDialog from './CloudflareDialog.vue'
import NeverBanDialog from './NeverBanDialog.vue'

// "IP nghi tấn công": addresses that sent far more than the website's busiest
// visitor usually does, one row each, by page and by filter: an attack may
// come from thousands. Bans go for a row, the ticked ones, or everything the
// filter finds.
const emit = defineEmits<{ banned: [] }>()

const PAGE = 20
type State = SuspectsFilter['state']
const state = ref<State>('open')
const site = ref('')
const via = ref<SuspectsFilter['via']>('')
const query = ref('')
const q = ref('')
const offset = ref(0)
const filter = computed<SuspectsFilter>(() => ({ state: state.value, site: site.value, via: via.value, q: q.value }))

const data = shallowRef<TrafficSuspectsResp | null>(null)
const cf = shallowRef<CloudflareResp | null>(null)
const error = ref('')
const loading = ref(false)
const now = useNow()

const poll = usePolling(async (signal) => {
  try {
    const from = offset.value
    const [s, k] = await Promise.all([api.trafficSuspects({ ...filter.value, limit: PAGE, offset: from }, { signal }), api.cloudflare({ signal })])
    cf.value = k
    if (!s.items.length && s.total > 0 && from > 0) {
      offset.value = Math.floor((s.total - 1) / PAGE) * PAGE // the list shrank
      return
    }
    data.value = s
    error.value = ''
    const here = new Set(s.items.map((x) => x.ip))
    picked.value = new Set([...picked.value].filter((ip) => here.has(ip)))
  } catch (e) {
    if (!isHandled(e) && !data.value) error.value = errorMessage(e)
  } finally {
    if (!signal.aborted) loading.value = false
  }
}, 15_000)
defineExpose({ refresh: () => poll.refresh() })

const picked = ref(new Set<string>())
const open = ref('') // the row whose reason is shown whole
function again(): void {
  picked.value = new Set()
  open.value = ''
  loading.value = true
  poll.refresh()
}
watch(filter, () => {
  offset.value = 0
  again()
})
watch(offset, again)

let wait: number | undefined
watch(query, (v) => {
  window.clearTimeout(wait)
  wait = window.setTimeout(() => (q.value = v.trim()), 300)
})
onBeforeUnmount(() => window.clearTimeout(wait))

const items = computed(() => data.value?.items ?? [])
const total = computed(() => data.value?.total ?? 0)
const TABS = computed(() => {
  const c = data.value?.counts
  return [
    { id: 'now' as State, label: 'Đang tấn công', n: c?.now ?? 0 },
    { id: 'open' as State, label: 'Chưa chặn', n: c?.open ?? 0 },
    { id: 'banned' as State, label: 'Đang chặn', n: c?.banned ?? 0 },
  ]
})
const narrowed = computed(() => !!(site.value || via.value || q.value))
/** nothing was ever suspected: no need for filters */
const bare = computed(() => !!data.value && !narrowed.value && data.value.counts.all === 0)

const allPicked = computed(() => items.value.length > 0 && items.value.every((s) => picked.value.has(s.ip)))
function toggle(ip: string): void {
  const s = new Set(picked.value)
  if (!s.delete(ip)) s.add(ip)
  picked.value = s
}
function toggleAll(): void {
  picked.value = allPicked.value ? new Set() : new Set(items.value.map((s) => s.ip))
}

// ---- ban, unban ----
const banIps = ref<string[]>([])
const banAll = ref<{ count: number; filter: SuspectsFilter } | null>(null)
function onBanned(): void {
  banIps.value = []
  banAll.value = null
  picked.value = new Set()
  poll.refresh()
  emit('banned')
}
const unbanning = ref(false)
async function unban(ips: string[]): Promise<void> {
  const what = ips.length === 1 ? ips[0] : `${num(ips.length)} IP`
  if (!(await confirmDialog({ title: 'Gỡ chặn', message: `Gỡ chặn ${what}? Địa chỉ này sẽ vào lại được website và máy chủ.`, confirmText: 'Gỡ chặn' }))) return
  unbanning.value = true
  try {
    bulkToast('unban', await api.firewallUnbanMany(ips))
    onBanned()
  } catch (e) {
    toastError(e)
  } finally {
    unbanning.value = false
  }
}

const neverOpen = ref(false)
const neverAdd = ref('')
function spare(ip: string): void {
  neverAdd.value = ip
  neverOpen.value = true
}
const cfOpen = ref(false)

/** the reason without the number that has its own column */
function why(s: TrafficSuspect): string {
  const r = s.reason.replace(/^[\d.]+ request\/phút[,;] */, '')
  return r.charAt(0).toUpperCase() + r.slice(1)
}
function where(s: TrafficSuspect): string {
  return s.sites[0] + (s.more_sites ? ` +${num(s.more_sites)}` : '')
}
</script>

<template>
  <BaseCard class="suspects" title="IP nghi tấn công" flush subtitle="Gửi vượt xa mức khách bận nhất lúc bình thường. Website đặt Tự chặn thì panel chặn luôn">
    <template #actions>
      <BaseButton size="sm" :disabled="!data" @click="spare('')">
        <template #icon><AppIcon name="shield" :size="14" /></template>
        Không bao giờ chặn{{ data?.never.length ? ` (${num(data.never.length)})` : '' }}
      </BaseButton>
      <RouterLink v-if="cf?.conns.length" class="btn btn-secondary btn-sm" :to="{ name: 'security', query: { tab: 'cloudflare' } }">
        <AppIcon :name="cf.conns.some((k) => k.error) ? 'alert' : 'cloud'" :size="14" />
        <span class="btn-label">Cloudflare: chặn {{ num(cf.blocked) }} IP</span>
      </RouterLink>
      <BaseButton v-else size="sm" :disabled="!cf" @click="cfOpen = true">
        <template #icon><AppIcon name="cloud" :size="14" /></template>
        Kết nối Cloudflare
      </BaseButton>
    </template>

    <AlertBox v-if="error" tone="danger" class="note">{{ error }}</AlertBox>
    <AlertBox v-if="data?.block_error" tone="danger" class="note">
      nginx chưa nhận danh sách chặn nên IP đi qua Cloudflare vẫn vào được website: {{ data.block_error }}
    </AlertBox>
    <p v-if="bare" class="muted none">Không có IP nào gửi bất thường trong 7 ngày qua.</p>
    <p v-else-if="!data && !error" class="muted none">Đang tải…</p>

    <template v-else-if="data">
      <div class="bar">
        <div class="seg" role="radiogroup" aria-label="Trạng thái">
          <button v-for="t in TABS" :key="t.id" type="button" class="seg-btn" role="radio" :aria-checked="state === t.id" :aria-pressed="state === t.id"
            @click="state = t.id">
            {{ t.label }} <span class="n" :class="{ hot: t.id === 'now' && t.n > 0 }">{{ num(t.n) }}</span>
          </button>
        </div>
        <label class="sr-only" for="sus-q">Tìm IP</label>
        <input id="sus-q" v-model="query" class="input find" type="search" placeholder="Tìm IP…" autocomplete="off" spellcheck="false" maxlength="64" />
        <template v-if="data.sites.length > 1 || site">
          <label class="sr-only" for="sus-site">Website</label>
          <select id="sus-site" v-model="site" class="input pick">
            <option value="">Mọi website</option>
            <option v-for="s in data.sites" :key="s.name" :value="s.name">{{ s.domain }} ({{ num(s.n) }})</option>
          </select>
        </template>
        <label class="sr-only" for="sus-via">Đường vào</label>
        <select id="sus-via" v-model="via" class="input pick">
          <option value="">Mọi đường vào</option>
          <option value="cf">Qua Cloudflare</option>
          <option value="direct">Vào thẳng</option>
        </select>
      </div>

      <div v-if="picked.size || (state !== 'banned' && total > 1)" class="selbar">
        <template v-if="picked.size">
          <strong>Đã chọn {{ num(picked.size) }} IP</strong>
          <BaseButton v-if="state === 'banned'" size="sm" :loading="unbanning" @click="unban([...picked])">Gỡ chặn</BaseButton>
          <BaseButton v-else size="sm" variant="danger" @click="banIps = [...picked]">Chặn {{ num(picked.size) }} IP</BaseButton>
          <BaseButton size="sm" variant="ghost" @click="picked = new Set()">Bỏ chọn</BaseButton>
        </template>
        <BaseButton v-if="state !== 'banned' && total > picked.size" size="sm" :variant="state === 'now' && !picked.size ? 'danger' : 'secondary'"
          @click="banAll = { count: total, filter: { ...filter } }">
          <template #icon><AppIcon name="ban" :size="14" /></template>
          Chặn cả {{ num(total) }} IP {{ state === 'now' ? 'đang tấn công' : narrowed ? 'khớp bộ lọc' : 'chưa chặn' }}
        </BaseButton>
      </div>

      <p v-if="!items.length" class="muted none">
        {{ narrowed ? 'Không có IP nào khớp bộ lọc.' : state === 'now' ? 'Không có IP nào đang tấn công trong 10 phút qua.' : 'Không có IP nào.' }}
      </p>
      <div v-else :class="{ dim: loading }" :aria-busy="loading">
        <table class="table stable">
          <thead>
            <tr>
              <th scope="col" class="c-check"><input type="checkbox" aria-label="Chọn cả trang" :checked="allPicked" :indeterminate.prop="picked.size > 0 && !allPicked" @change="toggleAll" /></th>
              <th scope="col" class="c-ip">Địa chỉ IP</th>
              <th scope="col" class="c-site">Website</th>
              <th scope="col" class="c-n is-num" title="Số request nhiều nhất trong một phút">/phút</th>
              <th scope="col" class="c-why">Lý do</th>
              <th scope="col" class="c-last">Lần cuối</th>
              <th scope="col" class="c-act is-action"><span class="sr-only">Thao tác</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="s in items" :key="s.ip" :class="{ on: picked.has(s.ip) }">
              <td class="c-check"><input type="checkbox" :aria-label="`Chọn ${s.ip}`" :checked="picked.has(s.ip)" @change="toggle(s.ip)" /></td>
              <td class="c-ip">
                <span class="ip">{{ s.ip }}</span>
                <span class="tags">
                  <BaseBadge v-if="s.level === 2" tone="danger">Tấn công</BaseBadge>
                  <BaseBadge v-else tone="warn">Gửi nhiều</BaseBadge>
                  <BaseBadge tone="neutral">{{ s.proxied ? 'Qua Cloudflare' : 'Vào thẳng' }}</BaseBadge>
                </span>
              </td>
              <td class="c-site" :title="s.sites.join(', ')">{{ where(s) }}</td>
              <td class="c-n is-num is-strong">{{ num(s.peak) }}<span class="unit"> request/phút</span></td>
              <td class="c-why">
                <button type="button" class="why" :class="{ whole: open === s.ip }" :title="s.reason" :aria-expanded="open === s.ip" @click="open = open === s.ip ? '' : s.ip">{{ why(s) }}</button>
              </td>
              <td class="c-last">{{ timeAgo(Math.min(s.last, now), now) }}</td>
              <td class="c-act is-action">
                <span v-if="s.banned" class="acts">
                  <span class="left">{{ s.at_cloudflare ? 'ở Cloudflare, ' : '' }}{{ timeLeft(s.until, now) }}</span>
                  <BaseButton size="sm" :disabled="unbanning" @click="unban([s.ip])">Gỡ chặn</BaseButton>
                </span>
                <span v-else class="acts">
                  <BaseButton size="sm" variant="ghost" title="Đưa vào danh sách không bao giờ chặn" @click="spare(s.ip)">Bỏ qua</BaseButton>
                  <BaseButton size="sm" @click="banIps = [s.ip]">Chặn</BaseButton>
                </span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-if="total > PAGE" class="table-foot">
        <span>{{ num(offset + 1) }}–{{ num(offset + items.length) }} / {{ num(total) }}</span>
        <span class="pager">
          <BaseButton size="sm" :disabled="offset === 0" @click="offset = Math.max(0, offset - PAGE)">Trước</BaseButton>
          <BaseButton size="sm" :disabled="offset + PAGE >= total" @click="offset += PAGE">Sau</BaseButton>
        </span>
      </div>
    </template>

    <BanManyDialog :open="banIps.length > 0 || !!banAll" :ips="banIps" :all="banAll" @close="banIps = []; banAll = null" @done="onBanned" />
    <CloudflareDialog :open="cfOpen" :data="cf" @close="cfOpen = false" @changed="(r) => (cf = r)" />
    <NeverBanDialog :open="neverOpen" :items="data?.never ?? []" :add="neverAdd" @close="neverOpen = false" @saved="(r) => { if (data) data = { ...data, never: r.never }; onBanned() }" />
  </BaseCard>
</template>

<style scoped>
.suspects :deep(.card-actions) {
  flex-wrap: wrap;
}
.bar,
.selbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 10px 14px;
  border-bottom: 1px solid var(--border);
}
.selbar {
  padding-block: 7px;
  font-size: var(--fs-sm);
}
.n {
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.n.hot {
  color: var(--danger);
  font-weight: 600;
}
.find {
  flex: 1 1 150px;
  width: auto;
  max-width: 260px;
}
.pick {
  width: auto;
  max-width: 220px;
}
.dim {
  opacity: 0.6;
}
.stable {
  table-layout: fixed;
}
.c-check {
  width: 40px;
}
.c-ip {
  width: 23%;
}
.c-site {
  width: 12%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.c-n {
  width: 88px;
}
.c-last {
  width: 96px;
  color: var(--text-2);
}
.c-act {
  width: 164px;
}
.stable tr.on td {
  background: var(--accent-soft);
}
.ip {
  display: block;
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  font-weight: 600;
  overflow-wrap: anywhere;
}
.tags {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  margin-top: 3px;
}
.why {
  display: -webkit-box;
  width: 100%;
  padding: 0;
  border: 0;
  background: none;
  color: var(--text-2);
  font: inherit;
  font-size: var(--fs-sm);
  text-align: left;
  cursor: pointer;
  overflow: hidden;
  overflow-wrap: anywhere;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}
.why.whole {
  display: block;
  color: var(--text);
}
.unit {
  display: none;
}
.acts {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.left {
  color: var(--text-2);
  font-size: var(--fs-xs);
}
.muted {
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.none {
  margin: 0;
  padding: 14px;
}
.note {
  margin: 12px 14px;
}
.pager {
  display: inline-flex;
  gap: 6px;
}
@media (max-width: 1000px) {
  .stable .c-last {
    display: none;
  }
}
/* phones: each address is a block, the buttons in sight */
@media (max-width: 720px) {
  .bar .seg {
    width: 100%;
  }
  .bar .seg-btn {
    flex: 1;
    padding-inline: 6px;
  }
  .find {
    max-width: none;
    flex-basis: 100%;
  }
  .pick {
    flex: 1 1 130px;
    min-width: 0;
  }
  .stable,
  .stable tbody {
    display: block;
  }
  .stable thead {
    display: none;
  }
  .stable tr {
    display: grid;
    grid-template: 'check ip ip' auto 'check site n' auto 'check why why' auto 'check act act' auto / 30px 1fr auto;
    gap: 3px 8px;
    padding: 10px 14px;
    border-bottom: 1px solid var(--border);
  }
  .stable tr.on {
    background: var(--accent-soft);
  }
  .stable td {
    width: auto;
    height: auto;
    padding: 0;
    border: 0;
    background: none;
  }
  .stable tr.on td {
    background: none;
  }
  .stable .c-check {
    grid-area: check;
    padding-top: 2px;
  }
  .stable .c-ip {
    grid-area: ip;
  }
  .stable .c-site {
    grid-area: site;
    width: auto;
  }
  .stable .c-n {
    grid-area: n;
  }
  .stable .c-why {
    grid-area: why;
  }
  .stable .c-act {
    grid-area: act;
    text-align: right;
  }
  .unit {
    display: inline;
    color: var(--text-2);
    font-weight: 400;
  }
}
</style>
