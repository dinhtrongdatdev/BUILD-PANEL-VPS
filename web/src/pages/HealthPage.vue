<script setup lang="ts">
import { computed, useId } from 'vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import { healthCounts, problemText, useHealth } from '../composables/useHealth'
import { useNow } from '../composables/useNow'
import { clock, timeAgo } from '../utils/format'
import CheckGroups from './health/CheckGroups.vue'
import HistoryCharts from './health/HistoryCharts.vue'
import { isProblem, overall } from './health/levels'
import HealthTabs from './health/HealthTabs.vue'
import IgnoredList from './health/IgnoredList.vue'
import ProblemList from './health/ProblemList.vue'

// "Giám sát": what is wrong on the VPS right now, where, and what to do;
// then every check and the history charts. The attacks of the last 24 hours
// and the incident log are tabs with pages of their own (HealthAttacksPage,
// HealthIncidentsPage; the tab bar is HealthTabs). The summary is the shared copy the sidebar badge
// polls (once a minute while the tab is visible); history loads on its own.
const { health, error, stale, loading, refresh } = useHealth()
const now = useNow(15_000)
const stateId = useId()

const state = computed(() => overall(healthCounts.value.crit, healthCounts.value.warn))
const problems = computed(() => (health.value?.checks ?? []).filter((c) => isProblem(c.level) && !c.ignored))
const ignored = computed(() => (health.value?.checks ?? []).filter((c) => c.ignored))
const okCount = computed(() => (health.value?.checks ?? []).filter((c) => c.level === 'ok').length)
const infoCount = computed(() => (health.value?.checks ?? []).filter((c) => c.level === 'info').length)

const summary = computed(() => {
  const { crit, warn } = healthCounts.value
  if (crit + warn) return `${problemText(crit, warn)} cần xử lý.`
  return 'Không có vấn đề nào cần xử lý.'
})

const updated = computed(() => {
  const t = health.value?.checked_at ?? 0
  return t ? `Cập nhật lúc ${clock(t, true)} · ${timeAgo(Math.min(t, now.value), now.value)}` : ''
})
</script>

<template>
  <div class="page">
    <PageHeader
      title="Giám sát"
      description="Những gì đang bất thường trên VPS, ở đâu và cách xử lý. Panel tự kiểm tra lại mỗi phút."
    >
      <RouterLink class="btn btn-secondary" :to="{ name: 'settings', query: { tab: 'alerts' } }">
        <AppIcon name="bell" :size="14" />
        <span class="btn-label">Gửi cảnh báo</span>
      </RouterLink>
      <BaseButton :loading="loading && !!health" :disabled="!health && !error" @click="refresh">
        <template #icon><AppIcon name="refresh" :size="14" /></template>
        Làm mới
      </BaseButton>
    </PageHeader>

    <HealthTabs />

    <div v-if="!health && error" class="card">
      <EmptyState icon="alert" title="Không tải được trạng thái giám sát">
        {{ error }}
        <template #actions>
          <BaseButton @click="refresh">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Thử lại
          </BaseButton>
        </template>
      </EmptyState>
    </div>

    <div class="stack">
      <template v-if="health">
        <!-- overall state -->
        <section class="card banner" :class="`is-${state.tone}`" :aria-labelledby="stateId">
          <span class="banner-icon" aria-hidden="true"><AppIcon :name="state.icon" :size="24" /></span>
          <div class="banner-text">
            <!-- announced when the state changes while the page is open -->
            <div role="status">
              <h2 :id="stateId" class="banner-title">{{ state.title }}</h2>
              <p class="banner-sub">{{ summary }}</p>
            </div>
            <p class="banner-time" :class="{ 'is-stale': stale }">
              <template v-if="stale">
                <span class="stale-dot" aria-hidden="true" />
                Mất kết nối, đang thử lại… (dữ liệu dưới đây có thể đã cũ)
              </template>
              <template v-else>{{ updated }}</template>
            </p>
          </div>
          <ul class="banner-counts" aria-label="Số kiểm tra theo mức độ">
            <li class="count is-danger" :class="{ 'is-zero': !healthCounts.crit }">
              <AppIcon name="x-circle" :size="15" />
              <strong>{{ healthCounts.crit }}</strong> nghiêm trọng
            </li>
            <li class="count is-warn" :class="{ 'is-zero': !healthCounts.warn }">
              <AppIcon name="alert" :size="15" />
              <strong>{{ healthCounts.warn }}</strong> cảnh báo
            </li>
            <li class="count is-ok">
              <AppIcon name="check-circle" :size="15" />
              <strong>{{ okCount }}</strong> bình thường
            </li>
            <li v-if="infoCount" class="count is-neutral">
              <AppIcon name="info" :size="15" />
              <strong>{{ infoCount }}</strong> thông tin
            </li>
          </ul>
        </section>

        <ProblemList :checks="problems" :now="now" @changed="refresh" />
        <IgnoredList v-if="ignored.length" :checks="ignored" @changed="refresh" />
        <CheckGroups :checks="health.checks" />
      </template>

      <template v-else-if="!error">
        <div class="card card-pad banner-skeleton" aria-hidden="true">
          <SkeletonBlock width="44px" height="44px" />
          <div class="skeleton-stack banner-text">
            <SkeletonBlock width="30%" height="18px" />
            <SkeletonBlock width="55%" />
          </div>
        </div>
        <div v-for="i in 2" :key="i" class="card card-pad skeleton-stack" aria-hidden="true">
          <SkeletonBlock width="25%" />
          <SkeletonBlock v-for="j in 3" :key="j" :width="`${92 - j * 12}%`" />
        </div>
      </template>

      <HistoryCharts />
    </div>
  </div>
</template>

<style scoped>
.card + .stack {
  margin-top: 16px;
}

/* ---- overall state ---- */
.banner {
  --tone: var(--ok);
  --tone-soft: var(--ok-soft);
  --tone-border: var(--ok-border);
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
  padding: 16px;
  border-color: var(--tone-border);
  background: linear-gradient(90deg, var(--tone-soft), var(--surface) 70%);
}
.banner.is-warn {
  --tone: var(--warn);
  --tone-soft: var(--warn-soft);
  --tone-border: var(--warn-border);
}
.banner.is-danger {
  --tone: var(--danger);
  --tone-soft: var(--danger-soft);
  --tone-border: var(--danger-border);
}
.banner-icon {
  flex: none;
  display: grid;
  place-items: center;
  width: 44px;
  height: 44px;
  border-radius: 50%;
  background: var(--tone-soft);
  border: 1px solid var(--tone-border);
  color: var(--tone);
}
.banner-text {
  flex: 1 1 240px;
  min-width: 0;
}
.banner-title {
  font-size: var(--fs-xl);
  font-weight: 650;
  line-height: 1.25;
  letter-spacing: -0.01em;
  color: var(--tone);
}
.banner-sub {
  margin-top: 2px;
  font-weight: 500;
}
.banner-time {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 2px;
  font-size: var(--fs-sm);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.banner-time.is-stale {
  color: var(--warn);
}
.stale-dot {
  flex: none;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--meter-warn);
}
.banner-counts {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.count {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 4px 10px;
  border: 1px solid var(--border);
  border-radius: 999px;
  background: var(--surface);
  font-size: var(--fs-sm);
  color: var(--text-2);
  white-space: nowrap;
}
.count strong {
  color: var(--text);
  font-variant-numeric: tabular-nums;
}
.count.is-danger:not(.is-zero) {
  border-color: var(--danger-border);
  background: var(--danger-soft);
}
.count.is-danger:not(.is-zero) .icon,
.count.is-danger:not(.is-zero) strong {
  color: var(--danger);
}
.count.is-warn:not(.is-zero) {
  border-color: var(--warn-border);
  background: var(--warn-soft);
}
.count.is-warn:not(.is-zero) .icon,
.count.is-warn:not(.is-zero) strong {
  color: var(--warn);
}
.count.is-ok .icon {
  color: var(--ok);
}
.count.is-zero .icon {
  color: var(--text-3);
}
.banner-skeleton {
  display: flex;
  align-items: center;
  gap: 16px;
}
</style>
