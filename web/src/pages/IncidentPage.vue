<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api'
import { ApiError, errorMessage, isHandled } from '../api/http'
import type { BoardEvent, HealthCheck, IncidentDetail, IncidentLog } from '../api/types'
import type { ChartMark } from '../components/charts/types'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseCard from '../components/ui/BaseCard.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import type { IconName } from '../components/ui/icons'
import { useHealth } from '../composables/useHealth'
import { useNow } from '../composables/useNow'
import { usePolling } from '../composables/usePolling'
import { clock, dateTime, duration, num, shortDate } from '../utils/format'
import IgnoreButton from './health/IgnoreButton.vue'
import { lasted, levelMeta, panelRoute } from './health/levels'
import SeriesCharts from './monitor/SeriesCharts.vue'
import UsageCard from './monitor/UsageCard.vue'
import { targetRoute } from './monitor/targets'
import { eventMark, eventView } from './overview/events'

// One incident (/health/incidents/<id>): everything about it in one place.
// What was changed just before, how the charts went, who used the server the
// most, what happened when, and what was logged around its beginning.

const route = useRoute()
const id = computed(() => Number(route.params.id) || 0)
const now = useNow(15_000)
const { health, refresh: refreshHealth } = useHealth()

const d = shallowRef<IncidentDetail | null>(null)
const error = ref('')
const missing = ref(false)
const log = shallowRef<IncidentLog | null>(null)
const logError = ref('')

async function load(signal?: AbortSignal): Promise<void> {
  const want = id.value
  if (!want) return
  try {
    const x = await api.incident(want, { signal })
    if (want !== id.value) return
    const first = !d.value
    d.value = x
    error.value = ''
    if (first && x.has_log) void loadLog()
  } catch (e) {
    if (isHandled(e) || want !== id.value) return
    if (e instanceof ApiError && e.status === 404) missing.value = true
    else if (!d.value) error.value = errorMessage(e)
  }
}
async function loadLog(): Promise<void> {
  const want = id.value
  logError.value = ''
  try {
    const l = await api.incidentLog(want)
    if (want === id.value) log.value = l
  } catch (e) {
    if (want === id.value && !isHandled(e)) logError.value = errorMessage(e)
  }
}
// once it is over, nothing changes any more
usePolling(async (signal) => {
  if (!d.value?.resolved || d.value.ended > Date.now() / 1000 - 900) await load(signal)
}, 30_000)
watch(id, (next) => {
  if (!next) return
  d.value = null
  log.value = null
  missing.value = false
  error.value = ''
  void load()
})

const meta = computed(() => levelMeta(d.value?.level ?? 'info'))
const until = computed(() => (d.value ? d.value.ended || Math.max(now.value, d.value.started) : 0))
const affected = computed(() => {
  const x = d.value
  if (!x) return ''
  if (!x.kind) return x.key.startsWith('svc:') || x.key.startsWith('mdb:') || x.key.startsWith('redis:') ? 'Mọi website dùng dịch vụ này' : 'Cả VPS'
  if (!x.sites.length) return `Project ${x.name}`
  return x.sites.slice(0, 3).join(', ') + (x.sites.length > 3 ? ` và ${x.sites.length - 3} tên miền khác` : '')
})
const facts = computed(() => {
  const x = d.value
  if (!x) return []
  return [
    { label: x.resolved ? 'Kéo dài' : 'Đã kéo dài', value: lasted(x.started, until.value), sub: `từ ${dateTime(x.started)}${x.ended ? ` đến ${shortDate(x.ended) === shortDate(x.started) ? clock(x.ended) : dateTime(x.ended)}` : ''}` },
    { label: 'Ảnh hưởng', value: affected.value, sub: x.project && x.kind === 'site' ? `project ${x.project}` : '' },
    { label: 'Request bị lỗi', value: num(x.bad_req), sub: 'lỗi 5xx trong lúc có sự cố' },
    { label: 'Đã báo cho bạn', value: x.told ? clock(x.told) : 'Chưa', sub: x.told ? `sau ${lasted(x.started, x.told)}` : 'không có tin nào được gửi' },
  ]
})

// ---- what was changed before, and what happened when ----

const changes = computed(() => (d.value?.changes ?? []).map((e, i) => ({ ...eventView(e, i), detail: e.detail })))
function ago(t: number): string {
  const s = (d.value?.started ?? t) - t
  return s >= 60 ? `${duration(s - (s % 60))} trước sự cố` : s >= 0 ? 'ngay trước sự cố' : 'lúc bắt đầu sự cố'
}

interface Step {
  id: string
  t: number
  icon: IconName
  tone: string
  title: string
  sub: string
}
const steps = computed<Step[]>(() => {
  const x = d.value
  if (!x) return []
  const seen = new Set<string>()
  const all: (BoardEvent & { key: string })[] = [...x.changes, ...x.events].map((e) => ({ ...e, key: `${e.kind}-${e.t}-${e.action}-${e.target}-${e.detail}` }))
  const out: Step[] = []
  for (const e of all) {
    if (seen.has(e.key)) continue
    seen.add(e.key)
    const v = eventView(e, 0)
    const mine = e.id === x.id && e.kind !== 'audit'
    out.push({
      id: e.key,
      t: e.t,
      icon: v.icon,
      tone: v.tone,
      title: mine ? (e.kind === 'solved' ? 'Sự cố kết thúc' : `Sự cố bắt đầu: ${x.title}`) : v.title,
      sub: mine ? (e.kind === 'solved' ? `kéo dài ${lasted(x.started, x.ended)}` : x.value) : [v.target, e.kind === 'audit' ? e.detail : '', v.sub].filter(Boolean).join(' · '),
    })
  }
  if (x.told) out.push({ id: 'told', t: x.told, icon: 'bell', tone: 'neutral', title: 'Panel đã gửi cảnh báo', sub: '' })
  return out.sort((a, b) => a.t - b.t || (a.tone === 'neutral' ? -1 : 1))
})

const marks = computed<ChartMark[]>(() => {
  const x = d.value
  if (!x) return []
  const m: ChartMark[] = x.changes.map((e, i) => eventMark(eventView(e, i)))
  m.push({ t: x.started, color: x.level === 'crit' ? '--danger-solid' : '--meter-warn', label: 'Sự cố bắt đầu' })
  if (x.ended) m.push({ t: x.ended, color: '--ok-solid', label: 'Sự cố kết thúc' })
  return m
})
const usedBy = computed(() => {
  const x = d.value
  return x?.kind === 'site' && x.project ? `project ${x.project}` : ''
})

// ---- where to go, what can be done ----

const check = computed<HealthCheck | null>(() => (d.value && !d.value.resolved ? (health.value?.checks.find((c) => c.key === d.value?.key) ?? null) : null))
const place = computed(() => {
  const x = d.value
  if (!x) return null
  if (x.kind) return { to: targetRoute(x.kind, x.name), label: x.kind === 'site' ? 'Mở website' : 'Mở project' }
  const link = panelRoute(x.link, x.key)
  return link ? { to: link, label: 'Mở trang liên quan' } : null
})
const logRoute = computed(() => {
  const x = d.value
  const to = x?.kind ? targetRoute(x.kind, x.name) : null
  return to && typeof to === 'object' ? { ...to, query: { tab: 'logs' } } : { name: 'logs' }
})
const pri = (p: number): string => (p <= 3 ? 'is-err' : p === 4 ? 'is-warn' : '')
async function changed(): Promise<void> {
  refreshHealth()
  await load()
}
</script>

<template>
  <div class="page">
    <RouterLink class="crumb" :to="{ name: 'health-incidents' }"><AppIcon name="arrow-left" :size="14" /> Nhật ký sự cố</RouterLink>

    <PageHeader v-if="!d" title="Sự cố" />
    <div v-if="missing" class="card">
      <EmptyState icon="info" title="Không còn sự cố này">Nhật ký sự cố giữ 90 ngày; mục cũ hơn đã được xóa.</EmptyState>
    </div>
    <div v-else-if="error && !d" class="card">
      <EmptyState icon="alert" title="Không tải được sự cố">
        {{ error }}
        <template #actions><BaseButton @click="load()">Thử lại</BaseButton></template>
      </EmptyState>
    </div>
    <div v-else-if="!d" class="stack" aria-hidden="true">
      <div class="card card-pad skeleton-stack"><SkeletonBlock width="40%" height="22px" /><SkeletonBlock width="70%" /></div>
      <div class="card card-pad"><SkeletonBlock height="234px" /></div>
    </div>

    <template v-else>
      <PageHeader :title="`${d.where}: ${d.title}`">
        <IgnoreButton v-if="check && !check.ignored" :checks="[check]" @changed="changed" />
        <RouterLink
          class="btn btn-secondary btn-md"
          :to="{ name: 'assistant', query: { q: `Phân tích sự cố số ${d.id} (${d.where}: ${d.title}). Nguyên nhân là gì và nên xử lý thế nào?` } }"
        >
          <AppIcon name="spark" :size="16" /><span class="btn-label">Hỏi AI</span>
        </RouterLink>
        <RouterLink v-if="place?.to" class="btn btn-primary btn-md" :to="place.to">
          <span class="btn-label">{{ place.label }}</span><AppIcon name="chevron-right" :size="14" />
        </RouterLink>
      </PageHeader>
      <p class="state">
        <BaseBadge v-if="d.resolved" tone="ok"><AppIcon name="check-circle" :size="13" />Đã hết</BaseBadge>
        <BaseBadge v-else :tone="meta.tone"><AppIcon :name="meta.icon" :size="13" />Đang xảy ra</BaseBadge>
        <span>{{ meta.label }}</span>
        <span v-if="d.value">{{ d.value }}</span>
        <span v-if="d.ignored">Bạn đã chọn bỏ qua sự cố này</span>
        <span v-if="d.again">Đã xảy ra {{ num(d.again) }} lần khác trong 30 ngày trước đó</span>
      </p>

      <div class="stack">
        <dl class="card facts">
          <div v-for="f in facts" :key="f.label">
            <dt>{{ f.label }}</dt>
            <dd class="fact">{{ f.value }}</dd>
            <dd v-if="f.sub" class="cell-sub">{{ f.sub }}</dd>
          </div>
        </dl>

        <BaseCard v-if="!d.resolved && (d.detail || d.hint)" title="Cách xử lý">
          <p v-if="d.detail">{{ d.detail }}</p>
          <p v-if="d.hint" class="hint">{{ d.hint }}</p>
          <p v-if="check?.fix" class="hint"><RouterLink :to="{ name: 'health' }">Panel tự sửa được lỗi này: mở trang Sự cố</RouterLink></p>
        </BaseCard>

        <div class="grid">
          <BaseCard class="span-6 is-fill" title="Thay đổi ngay trước đó" subtitle="Trong 1 giờ trước khi sự cố bắt đầu" flush>
            <ul v-if="changes.length" class="list">
              <li v-for="c in changes" :key="c.id" class="item">
                <span class="mark" aria-hidden="true"><AppIcon :name="c.icon" :size="14" /></span>
                <span class="text">
                  <strong>{{ c.title }}</strong><template v-if="c.target"> · {{ c.target }}</template>
                  <span v-if="c.detail" class="cell-sub clip" :title="c.detail">{{ c.detail }}</span>
                  <span class="cell-sub">{{ ago(c.t) }}{{ c.sub ? `, ${c.sub}` : '' }}</span>
                </span>
                <time class="when">{{ clock(c.t) }}</time>
              </li>
            </ul>
            <p v-else class="none">Không ai thay đổi gì trên panel trong 1 giờ trước đó{{ d.kind ? ' ở phần liên quan' : '' }}. Nguyên nhân có thể là lượng truy cập, code mới tải lên hoặc dịch vụ bên ngoài.</p>
          </BaseCard>
          <UsageCard class="span-6 is-fill" title="Lúc đó ai dùng nhiều nhất" :subtitle="`Từ ${dateTime(d.usage.from)} đến ${shortDate(d.usage.to) === shortDate(d.usage.from) ? clock(d.usage.to) : dateTime(d.usage.to)}`" :usage="d.usage" />
        </div>

        <BaseCard title="Số liệu quanh lúc xảy ra">
          <SeriesCharts :s="d.series" :marks="marks" :used-by="usedBy" :mem-max="d.mem_max_mb" :host-cpu="d.host_cpu" :host-mem="d.host_mem" />
        </BaseCard>

        <BaseCard title="Diễn biến" flush>
          <ol class="list">
            <li v-for="s in steps" :key="s.id" class="item">
              <time class="at" :title="dateTime(s.t)">{{ shortDate(s.t) === shortDate(d.started) ? clock(s.t) : `${shortDate(s.t)} ${clock(s.t)}` }}</time>
              <span class="mark" :class="`is-${s.tone}`" aria-hidden="true"><AppIcon :name="s.icon" :size="14" /></span>
              <span class="text">
                {{ s.title }}
                <span v-if="s.sub" class="cell-sub clip" :title="s.sub">{{ s.sub }}</span>
              </span>
            </li>
          </ol>
        </BaseCard>

        <BaseCard v-if="d.has_log" title="Nhật ký quanh lúc xảy ra" subtitle="Từ 2 phút trước đến 10 phút sau khi bắt đầu" flush>
          <template #actions><RouterLink class="all" :to="logRoute">Mở nhật ký đầy đủ</RouterLink></template>
          <p v-if="logError" class="none">{{ logError }} <button type="button" class="link" @click="loadLog">Thử lại</button></p>
          <div v-else-if="!log" class="none"><SkeletonBlock v-for="i in 3" :key="i" class="gap" /></div>
          <p v-else-if="!log.entries.length" class="none">Không có dòng nhật ký nào trong khoảng này, hoặc nhật ký cũ đã được dọn.</p>
          <ol v-else class="log" tabindex="0" aria-label="Nhật ký quanh lúc xảy ra">
            <li v-for="(l, i) in log.entries" :key="i" :class="[pri(l.priority), { 'is-from': l.time / 1000 >= d.started }]">
              <time>{{ clock(l.time / 1000, true) }}</time>
              <span class="ident">{{ l.ident || l.unit }}</span>
              <span class="msg">{{ l.message }}</span>
            </li>
          </ol>
        </BaseCard>
      </div>
    </template>
  </div>
</template>

<style scoped>
.crumb {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 10px;
  font-size: var(--fs-sm);
}
.state {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 14px;
  margin: -6px 0 16px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.facts {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 135px), 1fr));
  gap: 14px 24px;
  margin: 0;
  padding: 16px;
}
.facts dt {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.facts dd {
  margin: 0;
}
.facts .fact {
  font-size: var(--fs-md);
  font-weight: 650;
  overflow-wrap: anywhere;
}
.grid > .is-fill {
  align-self: stretch;
}
.hint {
  margin-top: 8px;
}
.list {
  margin: 0;
  padding: 4px 0;
  list-style: none;
}
.item {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 8px 16px;
}
.mark {
  flex: none;
  display: grid;
  place-items: center;
  width: 26px;
  height: 26px;
  border-radius: 50%;
  background: var(--surface-3);
  color: var(--text-2);
}
.mark.is-ok {
  background: var(--ok-soft);
  color: var(--ok);
}
.mark.is-warn {
  background: var(--warn-soft);
  color: var(--warn);
}
.mark.is-danger {
  background: var(--danger-soft);
  color: var(--danger);
}
.text {
  flex: 1 1 auto;
  min-width: 0;
  overflow-wrap: anywhere;
}
.clip {
  display: -webkit-box;
  overflow: hidden;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}
.when,
.at {
  flex: none;
  font-size: var(--fs-sm);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.at {
  min-width: 42px;
  margin-top: 3px;
}
.none {
  padding: 14px 16px;
  color: var(--text-2);
}
.gap {
  margin-bottom: 8px;
}
.all {
  font-size: var(--fs-sm);
}
.log {
  max-height: 420px;
  margin: 0;
  padding: 8px 0;
  overflow: auto;
  list-style: none;
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  line-height: 1.6;
}
.log li {
  display: flex;
  gap: 12px;
  padding: 1px 16px;
}
.log time {
  flex: none;
  color: var(--text-3);
}
.ident {
  flex: none;
  max-width: 110px;
  overflow: hidden;
  color: var(--text-2);
  text-overflow: ellipsis;
  white-space: nowrap;
}
.msg {
  min-width: 0;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
.log .is-err .msg {
  color: var(--danger);
}
.log .is-warn .msg {
  color: var(--warn);
}
@container page (max-width: 560px) {
  .log li {
    flex-wrap: wrap;
    gap: 0 10px;
    margin-bottom: 6px;
  }
  .msg {
    flex: 1 1 100%;
  }
}
</style>
