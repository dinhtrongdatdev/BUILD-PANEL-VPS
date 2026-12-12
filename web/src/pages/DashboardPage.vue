<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, ref, shallowRef } from 'vue'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { History, Overview, TuningResp } from '../api/types'
import BarMeter from '../components/BarMeter.vue'
import StatTile from '../components/StatTile.vue'
import type { ChartSeries } from '../components/charts/types'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseCard from '../components/ui/BaseCard.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import { usePolling } from '../composables/usePolling'
import { bytes, clock, dateTime, duration, fromGB, fromMB, num, pct, rate } from '../utils/format'
import HealthSummaryCard from './health/HealthSummaryCard.vue'

// uPlot is only needed here, and only once there is something to draw.
const TimeChart = defineAsyncComponent(() => import('../components/charts/TimeChart.vue'))

const overview = shallowRef<Overview | null>(null)
const history = shallowRef<History | null>(null)
const tuning = shallowRef<TuningResp | null>(null)
const overviewError = ref('')
const historyError = ref('')
const tuningError = ref('')
/** a refresh failed after data was already shown: keep it, flag it */
const stale = ref(false)

const overviewPoll = usePolling(async (signal) => {
  try {
    overview.value = await api.overview({ signal })
    overviewError.value = ''
    stale.value = false
  } catch (e) {
    if (isHandled(e)) return
    if (overview.value) stale.value = true
    else overviewError.value = errorMessage(e)
  }
}, 3000)

usePolling(async (signal) => {
  try {
    history.value = await api.history({ signal })
    historyError.value = ''
  } catch (e) {
    if (isHandled(e)) return
    if (!history.value) historyError.value = errorMessage(e)
  }
}, 15000)

async function loadTuning(): Promise<void> {
  tuningError.value = ''
  try {
    tuning.value = await api.tuning()
  } catch (e) {
    if (!isHandled(e)) tuningError.value = errorMessage(e)
  }
}
onMounted(loadTuning)

/** first-load placeholders, same grid spans as the real cards below the charts */
const SKELETON_SPANS = ['span-7', 'span-5', 'span-4', 'span-4', 'span-4']

// ---- stat tiles ----

const swapPct = computed(() => {
  const m = overview.value?.mem
  return m && m.swap_total_mb > 0 ? (m.swap_used_mb / m.swap_total_mb) * 100 : 0
})

/** 1-minute load as a share of the available cores */
const loadPct = computed(() => {
  const o = overview.value
  return o && o.host.cores > 0 ? (o.cpu.load1 / o.host.cores) * 100 : 0
})

// ---- charts ----

const usageSeries = computed<ChartSeries[]>(() => [
  { label: 'CPU', color: '--chart-1', data: history.value?.cpu ?? [] },
  { label: 'RAM', color: '--chart-2', data: history.value?.mem ?? [] },
])

const netSeries = computed<ChartSeries[]>(() => [
  { label: 'Nhận', color: '--chart-1', data: history.value?.rx ?? [] },
  { label: 'Gửi', color: '--chart-2', data: history.value?.tx ?? [] },
])

const historySpan = computed(() => {
  const t = history.value?.t
  return t && t.length >= 2 ? `${duration(t[t.length - 1] - t[0])} gần nhất` : undefined
})

// ---- services ----

const SERVICE_STATES: Record<string, { label: string; tone: string }> = {
  active: { label: 'Đang chạy', tone: 'ok' },
  inactive: { label: 'Đã dừng', tone: 'off' },
  failed: { label: 'Lỗi', tone: 'danger' },
  absent: { label: 'Chưa cài', tone: 'absent' },
}

function serviceState(state: string): { label: string; tone: string } {
  return SERVICE_STATES[state] ?? { label: state, tone: 'off' }
}

/** "2 phân vùng · trống 11,2 GB" */
const diskSummary = computed(() => {
  const d = overview.value?.disks ?? []
  if (!d.length) return undefined
  const free = d.reduce((sum, x) => sum + x.free_gb, 0)
  return `${d.length} phân vùng · trống ${fromGB(free)}`
})

/** "3/5 đang chạy", counting only the services that are installed */
const serviceSummary = computed(() => {
  const list = (overview.value?.services ?? []).filter((s) => s.state !== 'absent')
  if (!list.length) return undefined
  return `${list.filter((s) => s.state === 'active').length}/${list.length} đang chạy`
})

// ---- tuning ----

const PROFILES: Record<string, string> = {
  balanced: 'Cân bằng',
  db: 'Ưu tiên cơ sở dữ liệu',
  app: 'Ưu tiên ứng dụng',
}

interface TuningGroup {
  title: string
  /** keys are config directive names (shown in monospace) rather than prose */
  directives: boolean
  rows: [key: string, value: string][]
}

/** the hardware the plan was computed from, in one line */
const tuningSubtitle = computed(() => {
  const h = tuning.value?.hardware
  if (!h) return 'Các giá trị panel tính ra từ phần cứng của máy chủ này'
  const parts = [`${h.cores} nhân`, `${fromMB(h.mem_total_mb)} RAM`]
  if (h.swap_total_mb > 0) parts.push(`swap ${fromMB(h.swap_total_mb)}`)
  parts.push(h.rotational ? 'ổ HDD' : 'ổ SSD / NVMe')
  parts.push(`đĩa ${fromGB(h.disk_total_gb)}, trống ${fromGB(h.disk_free_gb)}`)
  return `Tính từ phần cứng phát hiện được: ${parts.join(' · ')}`
})

const tuningGroups = computed<TuningGroup[]>(() => {
  const t = tuning.value
  if (!t) return []
  const p = t.plan
  const onOff = (v: boolean): string => (v ? 'Bật' : 'Tắt')
  const mb = (v: number): string => `${v} MB`
  return [
    {
      title: 'MariaDB',
      directives: true,
      rows: [
        ['innodb_buffer_pool_size', mb(p.mariadb.buffer_pool_mb)],
        ['innodb_log_file_size', mb(p.mariadb.log_file_mb)],
        ['max_connections', String(p.mariadb.max_connections)],
        ['tmp_table_size', mb(p.mariadb.tmp_table_mb)],
        ['innodb_io_capacity', `${p.mariadb.io_capacity} / ${p.mariadb.io_capacity_max}`],
        ['performance_schema', onOff(p.mariadb.performance_schema)],
      ],
    },
    {
      title: 'nginx',
      directives: true,
      rows: [
        ['worker_processes', String(p.nginx.worker_processes)],
        ['worker_connections', String(p.nginx.worker_connections)],
        ['worker_rlimit_nofile', String(p.nginx.rlimit_nofile)],
        ['ssl_session_cache', mb(p.nginx.ssl_session_cache_mb)],
      ],
    },
    {
      title: 'Ứng dụng Go',
      directives: true,
      rows: [
        ['MemoryHigh', mb(p.go_app.memory_high_mb)],
        ['MemoryMax', mb(p.go_app.memory_max_mb)],
        ['GOMEMLIMIT', `${p.go_app.gomemlimit_mb} MiB`],
        ['CPUQuota', `${p.go_app.cpu_quota_pct}%`],
        ['LimitNOFILE', String(p.go_app.limit_nofile)],
      ],
    },
    {
      title: 'Kernel',
      directives: true,
      rows: [
        ['net.core.somaxconn', String(p.kernel.somaxconn)],
        ['fs.file-max', String(p.kernel.file_max)],
        ['vm.swappiness', String(p.kernel.swappiness)],
        ['swapfile', p.kernel.swapfile_mb > 0 ? mb(p.kernel.swapfile_mb) : 'Không tạo'],
        ['tcp_congestion_control', p.kernel.bbr ? 'bbr' : 'mặc định'],
      ],
    },
  ]
})
</script>

<template>
  <div class="page">
    <PageHeader title="Tổng quan">
      <span v-if="overview" class="live" :class="{ 'is-stale': stale }">
        <span class="live-dot" aria-hidden="true" />
        {{ stale ? 'Mất kết nối, đang thử lại…' : `Cập nhật lúc ${clock(overview.time, true)}` }}
      </span>
      <span v-if="overview" class="chip">
        <AppIcon name="clock" :size="14" />
        Hoạt động {{ duration(overview.uptime_sec) }}
      </span>
    </PageHeader>

    <HealthSummaryCard class="health-line" />

    <div v-if="!overview && overviewError" class="card">
      <EmptyState icon="alert" title="Không tải được dữ liệu hệ thống">
        {{ overviewError }}
        <template #actions>
          <BaseButton @click="overviewPoll.refresh()">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Thử lại
          </BaseButton>
        </template>
      </EmptyState>
    </div>

    <div v-else class="grid dash">
      <!-- Stat tiles -->
      <template v-if="overview">
        <StatTile
          class="span-3"
          icon="cpu"
          label="CPU"
          :value="num(overview.cpu.usage_pct, 1, true)"
          unit="%"
          :sub="`${overview.host.cores} nhân`"
          :percent="overview.cpu.usage_pct"
          :ring-label="pct(overview.cpu.usage_pct)"
        />
        <StatTile
          class="span-3"
          icon="memory"
          label="RAM"
          :value="fromMB(overview.mem.used_mb)"
          :unit="`/ ${fromMB(overview.mem.total_mb)}`"
          :sub="`Khả dụng ${fromMB(overview.mem.available_mb)} · cache ${fromMB(overview.mem.cached_mb)}`"
          :percent="overview.mem.used_pct"
          :ring-label="pct(overview.mem.used_pct)"
        />
        <StatTile
          v-if="overview.mem.swap_total_mb > 0"
          class="span-3"
          icon="swap"
          label="Swap"
          :value="fromMB(overview.mem.swap_used_mb)"
          :unit="`/ ${fromMB(overview.mem.swap_total_mb)}`"
          :sub="`Còn trống ${fromMB(overview.mem.swap_total_mb - overview.mem.swap_used_mb)}`"
          :percent="swapPct"
          :ring-label="pct(swapPct)"
        />
        <StatTile v-else class="span-3" icon="swap" label="Swap" value="Không có" sub="Máy chủ chưa bật swap" />
        <StatTile
          class="span-3"
          icon="activity"
          label="Tải trung bình"
          :value="num(overview.cpu.load1, 2, true)"
          unit="1 phút"
          :sub="`5 phút ${num(overview.cpu.load5, 2, true)} · 15 phút ${num(overview.cpu.load15, 2, true)}`"
          :percent="loadPct"
          :ring-label="pct(Math.min(loadPct, 999))"
        />
      </template>
      <template v-else>
        <div v-for="i in 4" :key="i" class="card card-pad span-3 skeleton-stack">
          <SkeletonBlock width="40%" />
          <SkeletonBlock width="70%" height="26px" />
          <SkeletonBlock width="55%" height="12px" />
        </div>
      </template>

      <!-- History charts -->
      <BaseCard class="span-6 is-fill" title="CPU và RAM" :subtitle="historySpan">
        <div class="chart-slot">
          <TimeChart
            v-if="history"
            :time="history.t"
            :series="usageSeries"
            kind="percent"
            label="Biểu đồ phần trăm CPU và RAM theo thời gian"
          />
          <EmptyState v-else-if="historyError" icon="alert" title="Không tải được lịch sử">{{ historyError }}</EmptyState>
          <SkeletonBlock v-else height="234px" />
        </div>
      </BaseCard>
      <BaseCard class="span-6 is-fill" title="Lưu lượng mạng" :subtitle="historySpan">
        <div class="chart-slot">
          <TimeChart
            v-if="history"
            :time="history.t"
            :series="netSeries"
            kind="rate"
            label="Biểu đồ tốc độ nhận và gửi dữ liệu mạng theo thời gian"
          />
          <EmptyState v-else-if="historyError" icon="alert" title="Không tải được lịch sử">{{ historyError }}</EmptyState>
          <SkeletonBlock v-else height="234px" />
        </div>
      </BaseCard>

      <template v-if="overview">
        <!-- Disks -->
        <BaseCard class="span-7 is-fill" title="Ổ đĩa" :subtitle="diskSummary">
          <ul v-if="overview.disks.length" class="disks">
            <li v-for="d in overview.disks" :key="d.mount" class="disk">
              <div class="disk-head">
                <span class="disk-mount">{{ d.mount }}</span>
                <span class="disk-dev">{{ d.device }} · {{ d.fs }}</span>
                <span class="disk-usage">
                  {{ fromGB(d.used_gb) }} / {{ fromGB(d.total_gb) }}
                  <strong>{{ pct(d.used_pct) }}</strong>
                </span>
              </div>
              <BarMeter :value="d.used_pct" />
              <p class="disk-foot">Còn trống {{ fromGB(d.free_gb) }} · inode đã dùng {{ pct(d.inodes_used_pct) }}</p>
            </li>
          </ul>
          <EmptyState v-else icon="disk" title="Không có phân vùng nào" />
        </BaseCard>

        <!-- Current network / disk I/O rates -->
        <BaseCard class="span-5 is-fill" title="Mạng và đĩa" subtitle="Tốc độ hiện tại">
          <dl class="rates">
            <div class="rate">
              <dt><AppIcon name="arrow-down" :size="14" />Mạng nhận</dt>
              <dd>{{ rate(overview.net.rx_bps) }}</dd>
              <dd class="rate-sub">Tổng {{ bytes(overview.net.rx_bytes) }}</dd>
            </div>
            <div class="rate">
              <dt><AppIcon name="arrow-up" :size="14" />Mạng gửi</dt>
              <dd>{{ rate(overview.net.tx_bps) }}</dd>
              <dd class="rate-sub">Tổng {{ bytes(overview.net.tx_bytes) }}</dd>
            </div>
            <div class="rate">
              <dt><AppIcon name="disk" :size="14" />Đọc đĩa</dt>
              <dd>{{ rate(overview.disk_io.read_bps) }}</dd>
            </div>
            <div class="rate">
              <dt><AppIcon name="disk" :size="14" />Ghi đĩa</dt>
              <dd>{{ rate(overview.disk_io.write_bps) }}</dd>
            </div>
          </dl>
        </BaseCard>

        <!-- Services -->
        <BaseCard class="span-4 is-fill" title="Dịch vụ" :subtitle="serviceSummary" flush>
          <ul v-if="overview.services.length" class="services">
            <li v-for="s in overview.services" :key="s.unit || s.name" class="service">
              <span class="dot" :class="`dot-${serviceState(s.state).tone}`" aria-hidden="true" />
              <span class="service-name">{{ s.name }}</span>
              <span class="service-unit">{{ s.unit }}</span>
              <span class="service-state" :class="`is-${serviceState(s.state).tone}`">
                {{ serviceState(s.state).label }}
              </span>
            </li>
          </ul>
          <EmptyState v-else icon="server" title="Chưa có dịch vụ nào được theo dõi" />
        </BaseCard>

        <!-- Top processes -->
        <BaseCard class="span-4 is-fill" title="Tiến trình" subtitle="Dùng nhiều tài nguyên nhất" flush>
          <div v-if="overview.procs.length" class="table-wrap">
            <table class="table">
              <thead>
                <tr>
                  <th scope="col" class="is-num">PID</th>
                  <th scope="col">Tiến trình</th>
                  <th scope="col">Người dùng</th>
                  <th scope="col" class="is-num">CPU</th>
                  <th scope="col" class="is-num">RAM</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="p in overview.procs" :key="p.pid">
                  <td class="is-num is-muted">{{ p.pid }}</td>
                  <td class="is-strong is-nowrap">{{ p.name }}</td>
                  <td class="is-nowrap">{{ p.user }}</td>
                  <td class="is-num">{{ pct(p.cpu_pct, 1) }}</td>
                  <td class="is-num">{{ fromMB(p.rss_mb) }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <EmptyState v-else icon="cpu" title="Không có dữ liệu tiến trình" />
        </BaseCard>

        <!-- Host -->
        <BaseCard class="span-4 is-fill" title="Máy chủ" subtitle="Phần cứng và hệ điều hành">
          <dl class="kv">
            <div><dt>Tên máy</dt><dd>{{ overview.host.hostname }}</dd></div>
            <div><dt>Hệ điều hành</dt><dd>{{ overview.host.os }}</dd></div>
            <div><dt>Kernel</dt><dd>{{ overview.host.kernel }} · {{ overview.host.arch }}</dd></div>
            <div><dt>CPU</dt><dd>{{ overview.host.cpu_model }}</dd></div>
            <div><dt>Số nhân</dt><dd>{{ overview.host.cores }}</dd></div>
            <div><dt>Thời gian hoạt động</dt><dd>{{ duration(overview.uptime_sec) }}</dd></div>
            <div><dt>Khởi động lúc</dt><dd>{{ dateTime(overview.host.boot_time) }}</dd></div>
          </dl>
        </BaseCard>

      </template>
      <template v-else>
        <div v-for="(span, n) in SKELETON_SPANS" :key="n" class="card card-pad skeleton-stack" :class="span">
          <SkeletonBlock width="35%" />
          <SkeletonBlock v-for="i in 4" :key="i" :width="`${90 - i * 9}%`" />
        </div>
      </template>

      <!-- Tuning plan -->
      <BaseCard
        class="span-12"
        title="Cấu hình tối ưu theo VPS"
        :subtitle="tuningSubtitle"
      >
        <template v-if="tuning" #actions>
          <BaseBadge tone="accent">Hồ sơ: {{ PROFILES[tuning.plan.profile] ?? tuning.plan.profile }}</BaseBadge>
        </template>
        <div v-if="tuning" class="tuning">
          <section v-for="g in tuningGroups" :key="g.title" class="tuning-group">
            <h3 class="tuning-title">{{ g.title }}</h3>
            <dl class="tuning-list">
              <div v-for="[k, v] in g.rows" :key="k">
                <dt :class="{ 'is-directive': g.directives }">{{ k }}</dt>
                <dd>{{ v }}</dd>
              </div>
            </dl>
          </section>
        </div>
        <EmptyState v-else-if="tuningError" icon="alert" title="Không tải được cấu hình tối ưu">
          {{ tuningError }}
          <template #actions><BaseButton @click="loadTuning">Thử lại</BaseButton></template>
        </EmptyState>
        <div v-else class="skeleton-stack">
          <SkeletonBlock v-for="i in 5" :key="i" :width="`${95 - i * 8}%`" />
        </div>
      </BaseCard>
    </div>
  </div>
</template>

<style scoped>
.health-line {
  margin-bottom: 16px;
}
.live {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--fs-sm);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.live-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--ok-solid);
}
.live.is-stale {
  color: var(--warn);
}
.live.is-stale .live-dot {
  background: var(--meter-warn);
}

/* cards side by side in one row end at the same line */
.dash > .is-fill {
  align-self: stretch;
}

/* keeps the card from jumping while the chart chunk (uPlot) is still loading */
.chart-slot {
  min-height: 234px;
}

/* disks */
.disks {
  display: grid;
  gap: 14px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.disk-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 2px 10px;
  margin-bottom: 6px;
}
.disk-mount {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  font-weight: 600;
}
.disk-dev {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.disk-usage {
  margin-left: auto;
  font-size: var(--fs-sm);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.disk-usage strong {
  margin-left: 6px;
  font-weight: 600;
  color: var(--text);
}
.disk-foot {
  margin: 5px 0 0;
  font-size: var(--fs-xs);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}

/* current rates */
.rates {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px 12px;
  margin: 0;
}
.rate dt {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.rate dd {
  margin: 2px 0 0;
  font-size: var(--fs-xl);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.rate dd.rate-sub {
  margin: 0;
  font-size: var(--fs-xs);
  font-weight: 400;
  color: var(--text-2);
}

/* services */
.services {
  margin: 0;
  padding: 0;
  list-style: none;
}
.service {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 16px;
  border-top: 1px solid var(--border);
}
.service:first-child {
  border-top: 0;
}
.service-name {
  font-weight: 500;
}
.service-unit {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  color: var(--text-3);
}
.service-state {
  margin-left: auto;
  flex: none;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.service-state.is-ok {
  color: var(--ok);
}
.service-state.is-danger {
  font-weight: 600;
  color: var(--danger);
}

/* tuning plan */
.tuning {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(210px, 1fr));
  gap: 18px 24px;
}
.tuning-title {
  margin: 0 0 6px;
  padding-bottom: 6px;
  border-bottom: 1px solid var(--border);
  font-size: var(--fs-sm);
  font-weight: 600;
}
.tuning-list {
  margin: 0;
}
.tuning-list > div {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  padding: 3px 0;
}
.tuning-list dt {
  min-width: 0;
  font-size: var(--fs-sm);
  color: var(--text-2);
  overflow-wrap: anywhere;
}
.tuning-list dt.is-directive {
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
}
.tuning-list dd {
  margin: 0;
  flex: none;
  font-size: var(--fs-sm);
  font-weight: 500;
  font-variant-numeric: tabular-nums;
}
</style>
