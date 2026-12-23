<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { TrafficCount, TrafficDetail } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { usePolling } from '../../composables/usePolling'
import { toast } from '../../state/toast'
import { bytes, clock, num, userAgentShort } from '../../utils/format'
import BanManyDialog from '../security/BanManyDialog.vue'
import TrafficBars from './TrafficBars.vue'
import { rpm, share } from './traffic'

// One website's traffic: requests per minute, and the addresses, paths and
// browsers that sent the most, with "Chặn" on an address.
const props = defineProps<{ name: string; window: number }>()
const emit = defineEmits<{ close: []; limit: [name: string]; guard: [name: string]; banned: [] }>()

const detail = shallowRef<TrafficDetail | null>(null)
const error = ref('')
const at = ref(0)
type Tab = 'ips' | 'paths' | 'uas'
const tab = ref<Tab>('ips')

const poll = usePolling(async (signal) => {
  if (!props.name) return
  try {
    detail.value = await api.trafficSite(props.name, props.window, { signal })
    at.value = Math.floor(Date.now() / 60_000) * 60
    error.value = ''
  } catch (e) {
    if (!isHandled(e) && !detail.value) error.value = errorMessage(e)
  }
}, 15_000)

watch(
  () => [props.name, props.window],
  () => {
    if (props.name) poll.refresh()
  },
)

const d = computed(() => detail.value)
type Via = 'all' | 'cf' | 'direct'
const via = ref<Via>('all')
const ips = computed(() => (d.value?.ip_list ?? []).filter((x) => via.value === 'all' || x.proxied === (via.value === 'cf')))
const list = computed<TrafficCount[]>(() => (d.value ? (tab.value === 'ips' ? ips.value : tab.value === 'paths' ? d.value.paths : d.value.uas) : []))
const other = computed(() => (d.value ? (tab.value === 'ips' ? (via.value === 'all' ? d.value.ips_other : 0) : tab.value === 'paths' ? d.value.paths_other : d.value.uas_other) : 0))
/** both kinds are there: worth telling apart */
const mixed = computed(() => new Set(d.value?.ip_list.map((x) => x.proxied)).size > 1)

const DAYS = 7
/** what is usual, in words */
const usual = computed(() => {
  const s = d.value
  if (!s) return ''
  if (s.usual < 0) return `Đang học mức bình thường (${num(s.learned)}/24 giờ đầu).`
  const more = s.learned < DAYS * 24 ? ` Mới học ${num(s.learned)} giờ, sau ${DAYS} ngày sẽ chính xác hơn.` : ''
  return `Giờ này thường có ${num(s.usual)} request/phút, khách bận nhất khoảng ${num(s.usual_ip)}.${more}`
})
const underAttack = computed(() => !!d.value && d.value.attack_until > 0)
const switching = ref(false)
async function setAttack(on: boolean): Promise<void> {
  if (!d.value) return
  switching.value = true
  try {
    await api.trafficAttack(d.value.name, on)
    toast.success(on ? 'Cloudflare sẽ kiểm tra mọi khách trong 1 giờ' : 'Đang tắt Under Attack')
    poll.refresh()
  } catch (e) {
    if (!isHandled(e)) toast.error(errorMessage(e))
  } finally {
    switching.value = false
  }
}
const over = computed(() => !!d.value && d.value.limit > 0 && d.value.now >= d.value.limit)

// ---- ban ----
const banIps = ref<string[]>([])
const banOpen = ref(false)
function ban(ip: string): void {
  banIps.value = [ip]
  banOpen.value = true
}
function onBanned(): void {
  banOpen.value = false
  toast.success(`Đã chặn ${banIps.value[0]}`)
  emit('banned')
  poll.refresh()
}
</script>

<template>
  <BaseModal :open="!!name" :title="d?.domain || name" size="lg" @close="emit('close')">
    <AlertBox v-if="error && !d" tone="danger">{{ error }}</AlertBox>
    <div v-else-if="d" class="detail">
      <dl class="tiles">
        <div class="tile"><dt>Request/phút</dt><dd>{{ rpm(d.req, d.window) }}</dd></div>
        <div class="tile"><dt>Lỗi 5xx</dt><dd :class="{ bad: d.req >= 20 && d.s5 / d.req >= 0.2 }">{{ share(d.s5, d.req) }}</dd></div>
        <div class="tile"><dt>Lỗi 4xx</dt><dd>{{ share(d.s4, d.req) }}</dd></div>
        <div class="tile"><dt>Bị giới hạn (429)</dt><dd>{{ num(d.s429) }}</dd></div>
        <div class="tile"><dt>Phản hồi TB</dt><dd>{{ d.avg_ms >= 0 ? `${num(d.avg_ms)} ms` : '–' }}</dd></div>
        <div class="tile"><dt>Địa chỉ IP</dt><dd>{{ num(d.ips) }}</dd></div>
        <div class="tile"><dt>Dữ liệu gửi đi</dt><dd>{{ bytes(d.bytes) }}</dd></div>
      </dl>

      <figure class="chart">
        <figcaption class="legend">
          <span><i class="sw sw-req" aria-hidden="true" />Request mỗi phút</span>
          <span><i class="sw sw-err" aria-hidden="true" />Trong đó lỗi 5xx</span>
          <span class="muted">{{ d.window }} phút gần nhất; rê chuột lên cột để xem số</span>
        </figcaption>
        <TrafficBars :series="d.series" :err5="d.err5" :end="at" large />
      </figure>

      <p class="usual">
        {{ usual }}
        <span :class="{ bad: over }">
          Phút vừa qua: <strong>{{ num(d.now) }}</strong><template v-if="d.limit"> / ngưỡng {{ num(d.limit) }}</template>.
        </span>
        Một IP bị nghi khi gửi từ {{ num(d.limit_ip) }} request/phút.
        <template v-if="d.blocked">Đã từ chối {{ num(d.blocked) }} request của IP bị chặn.</template>
      </p>

      <AlertBox v-if="d.attack_error" tone="danger">Under Attack: {{ d.attack_error }}</AlertBox>
      <p class="rate">
        <span>
          Khi bị tấn công: <strong>{{ d.auto ? 'tự chặn IP' : 'chỉ báo' }}{{ d.attack ? ', tự bật Under Attack' : '' }}</strong>
        </span>
        <span class="btns">
          <BaseButton v-if="underAttack" size="sm" variant="danger" :loading="switching" @click="setAttack(false)">
            Tắt Under Attack ({{ clock(d.attack_until) }})
          </BaseButton>
          <BaseButton v-else-if="d.cloudflare" size="sm" :loading="switching" @click="setAttack(true)">Bật Under Attack 1 giờ</BaseButton>
          <BaseButton size="sm" @click="emit('guard', d.name)">Đổi</BaseButton>
        </span>
      </p>
      <p class="rate">
        <span>Giới hạn tốc độ: <strong>{{ d.rate ? `${num(d.rate)} request/giây mỗi IP` : 'chưa bật' }}</strong></span>
        <BaseButton size="sm" @click="emit('limit', d.name)">
          <template #icon><AppIcon name="shield" :size="14" /></template>
          {{ d.rate ? 'Đổi giới hạn' : 'Bật giới hạn' }}
        </BaseButton>
      </p>


      <div class="tabs" role="tablist" aria-label="Danh sách">
        <button v-for="t in [{ id: 'ips', l: 'Địa chỉ IP' }, { id: 'paths', l: 'Đường dẫn' }, { id: 'uas', l: 'Trình duyệt / bot' }] as const"
          :key="t.id" type="button" class="tab" role="tab" :aria-selected="tab === t.id" @click="tab = t.id">
          {{ t.l }}
        </button>
      </div>
      <div v-if="tab === 'ips' && (mixed || via !== 'all')" class="seg via" role="radiogroup" aria-label="Đường vào">
        <button v-for="v in [{ id: 'all', l: 'Tất cả' }, { id: 'cf', l: 'Qua Cloudflare' }, { id: 'direct', l: 'Vào thẳng' }] as const"
          :key="v.id" type="button" class="seg-btn" role="radio" :aria-checked="via === v.id" :aria-pressed="via === v.id" @click="via = v.id">
          {{ v.l }}
        </button>
      </div>
      <div class="table-wrap">
        <table class="table">
          <thead>
            <tr>
              <th scope="col">{{ tab === 'ips' ? 'Địa chỉ IP' : tab === 'paths' ? 'Đường dẫn (bỏ phần ?…)' : 'Trình duyệt / bot' }}</th>
              <th scope="col" class="is-num">Request</th>
              <th scope="col" class="is-num share">Tỉ lệ</th>
              <th v-if="tab === 'ips'" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="x in list" :key="x.value">
              <td class="val" :class="{ 'is-mono': tab !== 'uas' }" :title="x.value">
                {{ tab === 'uas' ? userAgentShort(x.value) || x.value : x.value }}
                <span v-if="tab === 'uas'" class="cell-sub">{{ x.value }}</span>
                <BaseBadge v-if="tab === 'ips'" tone="neutral">{{ x.proxied ? 'Qua Cloudflare' : 'Vào thẳng' }}</BaseBadge>
              </td>
              <td class="is-num">{{ num(x.n) }}</td>
              <td class="is-num share">{{ share(x.n, d.req) }}</td>
              <td v-if="tab === 'ips'" class="is-action">
                <BaseBadge v-if="x.banned" tone="danger"><AppIcon name="ban" :size="13" />Đang chặn</BaseBadge>
                <BaseButton v-else size="sm" @click="ban(x.value)">
                  <template #icon><AppIcon name="ban" :size="14" /></template>
                  Chặn<span class="sr-only"> {{ x.value }}</span>
                </BaseButton>
              </td>
            </tr>
            <tr v-if="other > 0">
              <td class="muted">Còn lại</td>
              <td class="is-num muted">{{ num(other) }}</td>
              <td class="is-num muted share">{{ share(other, d.req) }}</td>
              <td v-if="tab === 'ips'" />
            </tr>
            <tr v-if="!list.length && !other">
              <td :colspan="tab === 'ips' ? 4 : 3" class="muted">Chưa có request nào trong khoảng này.</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p class="muted small">
        Đếm từ nhật ký truy cập nginx của website, cập nhật mỗi 15 giây. Với lưu lượng rất lớn, phút đã qua chỉ giữ 100 địa
        chỉ gửi nhiều nhất; tổng số vẫn đúng.
      </p>
    </div>
    <div v-else class="skeleton-stack" aria-hidden="true">
      <SkeletonBlock width="100%" height="60px" />
      <SkeletonBlock width="100%" height="150px" />
    </div>
    <BanManyDialog :open="banOpen" :ips="banIps" @close="banOpen = false" @done="onBanned" />
  </BaseModal>
</template>

<style scoped>
.detail {
  display: grid;
  gap: 14px;
}
.tiles {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(110px, 1fr));
  gap: 8px;
  margin: 0;
}
.tile {
  padding: 8px 10px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
}
.tile dt {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.tile dd {
  margin: 2px 0 0;
  font-size: var(--fs-lg, 1.1rem);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.tile dd.bad {
  color: var(--danger);
}
.chart {
  margin: 0;
}
.usual {
  margin: 0;
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.usual strong {
  color: inherit;
}
.usual .bad {
  color: var(--danger);
}
.via {
  justify-self: start;
}
/* the button to ban must be in sight on a phone */
@media (max-width: 720px) {
  .share {
    display: none;
  }
}
.rate {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin: 0;
  font-size: var(--fs-sm);
}
.btns {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.legend {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 14px;
  margin-bottom: 6px;
  font-size: var(--fs-sm);
}
.legend span {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.sw {
  width: 10px;
  height: 10px;
  border-radius: 2px;
}
.sw-req {
  background: var(--accent);
}
.sw-err {
  background: var(--danger);
}
.val {
  max-width: 420px;
  overflow-wrap: anywhere;
}
.val :deep(.badge) {
  margin-left: 6px;
}
.muted {
  color: var(--text-2);
}
.small {
  font-size: var(--fs-sm);
  margin: 0;
}
</style>
