<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { TrafficResp, TrafficSite } from '../api/types'
import AlertBox from '../components/ui/AlertBox.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonRows from '../components/ui/SkeletonRows.vue'
import { usePolling } from '../composables/usePolling'
import { bytes, duration, fromMB, num } from '../utils/format'
import HealthTabs from './health/HealthTabs.vue'
import TrafficBars from './health/TrafficBars.vue'
import SuspectsCard from './health/SuspectsCard.vue'
import GuardDialog from './health/GuardDialog.vue'
import RateLimitDialog from './health/RateLimitDialog.vue'
import TrafficSiteDialog from './health/TrafficSiteDialog.vue'
import { rpm, share } from './health/traffic'

// "Giám sát", tab "Lưu lượng" (/health/traffic): every website side by side,
// busiest first, from their nginx access logs, so that among many websites
// the one under load (and who is sending it) shows at once. ?site=<name>
// opens a website's detail; the health checks link there.
const route = useRoute()
const router = useRouter()

const WINDOWS = [1, 5, 15, 60] as const
const win = ref<number>(5)
const data = shallowRef<TrafficResp | null>(null)
const error = ref('')
const stale = ref(false)
const query = ref('')
/** the minute the data is for (Unix seconds), for the bars' times */
const at = ref(0)

const poll = usePolling(async (signal) => {
  try {
    data.value = await api.traffic(win.value, { signal })
    at.value = Math.floor(Date.now() / 60_000) * 60
    error.value = ''
    stale.value = false
  } catch (e) {
    if (isHandled(e)) return
    if (data.value) stale.value = true
    else error.value = errorMessage(e)
  }
}, 15_000)
watch(win, () => poll.refresh())

type SortKey = 'req' | 'err' | 'avg' | 'bytes' | 'top' | 'name'
const sortKey = ref<SortKey>('req')
const SORTS: { key: SortKey; label: string }[] = [
  { key: 'req', label: 'Nhiều request nhất' },
  { key: 'err', label: 'Nhiều lỗi 5xx nhất' },
  { key: 'avg', label: 'Phản hồi chậm nhất' },
  { key: 'bytes', label: 'Tốn băng thông nhất' },
  { key: 'top', label: 'Một IP gửi dồn nhất' },
  { key: 'name', label: 'Tên A → Z' },
]

function sortValue(s: TrafficSite): number {
  switch (sortKey.value) {
    case 'err':
      return s.s5
    case 'avg':
      return s.avg_ms
    case 'bytes':
      return s.bytes
    case 'top':
      return s.top_ip_req
  }
  return s.req
}

const rows = computed(() => {
  const q = query.value.trim().toLowerCase()
  const list = (data.value?.sites ?? []).filter(
    (s) => !q || s.domain.toLowerCase().includes(q) || s.name.includes(q) || s.project.includes(q) || s.top_ip.includes(q),
  )
  if (sortKey.value === 'name') return [...list].sort((a, b) => (a.domain || a.name).localeCompare(b.domain || b.name))
  return [...list].sort((a, b) => sortValue(b) - sortValue(a) || (a.domain || a.name).localeCompare(b.domain || b.name))
})

const totals = computed(() => {
  const s = data.value?.sites ?? []
  return {
    req: s.reduce((a, x) => a + x.req, 0),
    s5: s.reduce((a, x) => a + x.s5, 0),
    bytes: s.reduce((a, x) => a + x.bytes, 0),
    active: s.filter((x) => x.req > 0).length,
  }
})

/** counting began less than the window ago (the panel restarted) */
const partial = computed(() => {
  const d = data.value
  if (!d) return ''
  const age = Math.floor(Date.now() / 1000) - d.since
  return age < d.window * 60 ? duration(Math.max(60, age)) : ''
})

const errBad = (s: TrafficSite): boolean => s.req >= 20 && s.s5 / s.req >= 0.2
const topBad = (s: TrafficSite): boolean => s.top_ip_req >= 100 && s.top_ip_req / s.req >= 0.5

const suspects = ref<InstanceType<typeof SuspectsCard> | null>(null)

// ---- detail ----
const open = computed(() => String(route.query.site ?? ''))
function show(s: TrafficSite): void {
  void router.replace({ query: { ...route.query, site: s.name } })
}
function close(): void {
  const q = { ...route.query }
  delete q.site
  void router.replace({ query: q })
}

// ---- what is done by itself ----
const guardOpen = ref(false)
const guardPick = ref<string[]>([])
function guardOne(name: string): void {
  guardPick.value = [name]
  guardOpen.value = true
}
function closeGuard(): void {
  guardOpen.value = false
  guardPick.value = []
}

// ---- rate limits ----
const rateOpen = ref(false)
const ratePick = ref<string[]>([])
function limitOne(name: string): void {
  ratePick.value = [name]
  rateOpen.value = true
}
function closeRate(): void {
  rateOpen.value = false
  ratePick.value = []
}

function projectRoute(s: TrafficSite) {
  return { name: 'project-detail', params: { name: s.project } }
}
</script>

<template>
  <div class="page">
    <PageHeader
      title="Giám sát"
      description="Những gì đang bất thường trên VPS, ở đâu và cách xử lý. Panel tự kiểm tra lại mỗi phút."
    >
      <span v-if="stale" class="stale" role="status">
        <span class="stale-dot" aria-hidden="true" />
        Mất kết nối, đang thử lại…
      </span>
      <BaseButton :disabled="!data?.sites.length" @click="guardOpen = true">
        <template #icon><AppIcon name="ban" :size="14" /></template>
        Tự chặn…
      </BaseButton>
      <BaseButton :disabled="!data?.sites.length" @click="rateOpen = true">
        <template #icon><AppIcon name="shield" :size="14" /></template>
        Giới hạn tốc độ…
      </BaseButton>
      <BaseButton :disabled="!data && !error" @click="poll.refresh()">
        <template #icon><AppIcon name="refresh" :size="14" /></template>
        Làm mới
      </BaseButton>
    </PageHeader>

    <HealthTabs />

    <div v-if="!data && error" class="card">
      <EmptyState icon="alert" title="Không tải được lưu lượng">
        {{ error }}
        <template #actions><BaseButton @click="poll.refresh()">Thử lại</BaseButton></template>
      </EmptyState>
    </div>

    <div v-else class="stack">
      <AlertBox v-if="data && !data.logging" tone="info">
        Chưa cài nginx nên chưa có website nào để theo dõi. Cài nginx trong Ứng dụng, rồi thêm website.
      </AlertBox>

      <SuspectsCard ref="suspects" @banned="poll.refresh()" />

      <section class="card">
        <div class="bar">
          <div class="seg" role="radiogroup" aria-label="Khoảng thời gian">
            <button v-for="w in WINDOWS" :key="w" type="button" class="seg-btn" role="radio" :aria-checked="win === w"
              :aria-pressed="win === w" @click="win = w">
              {{ w }} phút
            </button>
          </div>
          <label class="sr-only" for="traffic-q">Tìm website</label>
          <input id="traffic-q" v-model="query" class="input search" type="search" placeholder="Tìm tên miền, project, IP…" />
          <label class="sr-only" for="traffic-sort">Sắp xếp</label>
          <select id="traffic-sort" v-model="sortKey" class="input sort">
            <option v-for="s in SORTS" :key="s.key" :value="s.key">{{ s.label }}</option>
          </select>
        </div>
        <p v-if="data" class="summary">
          {{ data.window }} phút qua: <strong>{{ rpm(totals.req, data.window) }}</strong> request/phút trên
          <strong>{{ totals.active }}</strong>/{{ data.sites.length }} website, lỗi 5xx {{ share(totals.s5, totals.req) }},
          gửi đi {{ bytes(totals.bytes) }}.
          <span v-if="partial" class="muted">Panel mới khởi động lại: chỉ có số liệu {{ partial }} gần nhất.</span>
        </p>

        <div class="table-wrap">
          <table class="table ttable">
            <thead>
              <tr>
                <th scope="col">Website</th>
                <th scope="col" class="is-num">Request/phút</th>
                <th scope="col" class="chart-col">Theo phút</th>
                <th scope="col" class="is-num">Lỗi 5xx</th>
                <th scope="col" class="is-num">Phản hồi TB</th>
                <th scope="col" class="is-num">Gửi đi</th>
                <th scope="col">IP gửi nhiều nhất</th>
                <th scope="col" class="is-num">Project</th>
              </tr>
            </thead>
            <tbody>
              <template v-if="data">
                <tr v-for="s in rows" :key="s.name" class="row-link" @click="show(s)">
                  <td>
                    <button type="button" class="name link" @click.stop="show(s)">{{ s.domain || s.name }}</button>
                    <span class="cell-sub">
                      {{ s.name }}
                      <BaseBadge v-if="s.rate" tone="neutral" :title="`Giới hạn ${s.rate} request/giây mỗi IP`">≤ {{ num(s.rate) }}/giây</BaseBadge>
                      <BaseBadge v-if="s.attack_until" tone="danger" title="Cloudflare đang kiểm tra mọi khách">Under Attack</BaseBadge>
                      <BaseBadge v-if="s.auto" tone="neutral">Tự chặn</BaseBadge>
                    </span>
                  </td>
                  <td class="is-num is-strong" :class="{ bad: s.limit > 0 && s.now >= s.limit }">
                    {{ rpm(s.req, data.window) }}
                    <AppIcon v-if="s.limit > 0 && s.now >= s.limit" name="alert" :size="13" />
                    <span v-if="s.usual >= 0" class="cell-sub">thường {{ num(s.usual) }}</span>
                  </td>
                  <td class="chart-col"><TrafficBars :series="s.series" :err5="s.err5" :end="at" /></td>
                  <td class="is-num" :class="{ bad: errBad(s) }">
                    {{ share(s.s5, s.req) }}
                    <AppIcon v-if="errBad(s)" name="alert" :size="13" />
                  </td>
                  <td class="is-num">{{ s.avg_ms >= 0 && s.req ? `${num(s.avg_ms)} ms` : '–' }}</td>
                  <td class="is-num">{{ s.req ? bytes(s.bytes) : '–' }}</td>
                  <td class="is-mono" :class="{ bad: topBad(s) }">
                    <template v-if="s.top_ip">
                      {{ s.top_ip }} <span class="muted">{{ share(s.top_ip_req, s.req) }}</span>
                      <BaseBadge v-if="s.top_proxied" tone="neutral">Cloudflare</BaseBadge>
                    </template>
                    <span v-else class="muted">–</span>
                  </td>
                  <td class="is-num">
                    <template v-if="s.project">
                      <RouterLink :to="projectRoute(s)" @click.stop>{{ s.project }}</RouterLink>
                      <span class="cell-sub">
                        {{ s.project_cpu >= 0 ? `CPU ${num(s.project_cpu)}%` : 'CPU –' }} ·
                        {{ s.project_mem_mb ? fromMB(s.project_mem_mb) : 'RAM –' }}
                      </span>
                    </template>
                    <span v-else class="muted">{{ s.kind === 'php' ? 'PHP' : s.kind === 'static' ? 'Tĩnh' : '–' }}</span>
                  </td>
                </tr>
                <tr v-if="!rows.length">
                  <td colspan="8" class="muted">{{ query ? 'Không có website nào khớp.' : 'Chưa có website nào.' }}</td>
                </tr>
              </template>
              <SkeletonRows v-else :cols="8" :rows="4" />
            </tbody>
          </table>
        </div>
      </section>

      <p class="muted small">
        Đếm từ nhật ký truy cập nginx của từng website, cập nhật mỗi 15 giây, giữ 60 phút gần nhất (khởi động lại panel thì
        đếm lại từ phần cuối nhật ký). Website đi qua Cloudflare hiện đúng IP thật của khách. CPU tính theo % của một lõi,
        đo ở lần kiểm tra gần nhất. Tấn công làm nghẽn cả đường mạng (DDoS lớn) cần Cloudflare hoặc chống DDoS của nhà cung
        cấp VPS.
        <template v-if="data && data.skipped > 0"> Có {{ bytes(data.skipped) }} nhật ký ghi quá nhanh nên không được đếm.</template>
      </p>
    </div>

    <TrafficSiteDialog :name="open" :window="win" @close="close" @limit="limitOne" @guard="guardOne" @banned="suspects?.refresh()" />
    <GuardDialog :open="guardOpen" :sites="data?.sites ?? []" :preselect="guardPick" @close="closeGuard"
      @done="closeGuard(); poll.refresh()" />
    <RateLimitDialog :open="rateOpen" :sites="data?.sites ?? []" :preselect="ratePick" @close="closeRate"
      @done="closeRate(); poll.refresh()" />
  </div>
</template>

<style scoped>
.bar {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
  padding: 12px 14px 0;
}
.search {
  flex: 1 1 200px;
  min-width: 0;
}
.sort {
  width: auto;
}
.summary {
  margin: 10px 14px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.summary strong {
  color: var(--text);
}
.name {
  font-weight: 600;
  text-align: left;
}
.row-link {
  cursor: pointer;
}
.chart-col {
  width: 128px;
}
.bad {
  color: var(--danger);
}
.ttable :deep(.badge) {
  margin-left: 4px;
}
.muted {
  color: var(--text-2);
}
.small {
  font-size: var(--fs-sm);
  margin: 0;
}
@media (max-width: 1180px) {
  .chart-col {
    display: none;
  }
}
</style>
