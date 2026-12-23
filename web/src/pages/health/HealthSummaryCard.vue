<script setup lang="ts">
import { computed, useId } from 'vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { healthCounts, problemText, useHealth } from '../../composables/useHealth'
import { useNow } from '../../composables/useNow'
import { groupProblems } from './groups'
import { levelMeta, isProblem, overall, since } from './levels'

// The dashboard's line about the "Giám sát" page: overall state, the first
// few problems, a link to the rest. Same data as the sidebar badge.
const { health, error } = useHealth()
const now = useNow()

const SHOWN = 3
const titleId = useId()

const state = computed(() => overall(healthCounts.value.crit, healthCounts.value.warn))
const problems = computed(() =>
  groupProblems((health.value?.checks ?? []).filter((c) => isProblem(c.level) && !c.ignored)).map((g) => ({ c: g.first, n: g.checks.length })),
)
const title = computed(() => {
  const { crit, warn } = healthCounts.value
  return crit + warn ? `Giám sát: ${problemText(crit, warn)}` : 'Giám sát: mọi thứ ổn định'
})
</script>

<template>
  <section v-if="health" class="card hs" :class="`is-${state.tone}`" :aria-labelledby="titleId">
    <span class="hs-icon" aria-hidden="true"><AppIcon :name="state.icon" :size="20" /></span>
    <div class="hs-text">
      <h2 :id="titleId" class="hs-title">{{ title }}</h2>
      <ul v-if="problems.length" class="hs-list">
        <li v-for="{ c, n } in problems.slice(0, SHOWN)" :key="c.key" class="hs-item">
          <AppIcon :class="`is-${levelMeta(c.level).tone}`" :name="levelMeta(c.level).icon" :size="13" />
          <span class="sr-only">{{ levelMeta(c.level).label }}:</span>
          <span>
            <strong>{{ n > 1 ? `${n} ${c.group === 'web' ? 'website' : 'nơi'}` : c.where }}</strong> · {{ c.title }}<template v-if="n === 1 && c.value"> ({{ c.value }})</template>
            <span v-if="n === 1 && c.since" class="hs-since"> – {{ since(c.since, now) }}</span>
          </span>
        </li>
        <li v-if="problems.length > SHOWN" class="hs-more">và {{ problems.length - SHOWN }} mục khác</li>
      </ul>
      <p v-else class="hs-sub">Không có vấn đề nào cần xử lý. Panel tự kiểm tra lại mỗi phút.</p>
    </div>
    <RouterLink class="btn btn-secondary btn-sm hs-go" :to="{ name: 'health' }">
      <span class="btn-label">Xem chi tiết</span>
      <span class="sr-only">trong trang Giám sát</span>
      <AppIcon name="chevron-right" :size="14" />
    </RouterLink>
  </section>

  <section v-else-if="error" class="card hs is-muted" :aria-labelledby="titleId">
    <span class="hs-icon" aria-hidden="true"><AppIcon name="activity" :size="20" /></span>
    <div class="hs-text">
      <h2 :id="titleId" class="hs-title">Giám sát: chưa tải được trạng thái</h2>
      <p class="hs-sub">{{ error }}</p>
    </div>
    <RouterLink class="btn btn-secondary btn-sm hs-go" :to="{ name: 'health' }">
      <span class="btn-label">Mở trang Giám sát</span>
    </RouterLink>
  </section>

  <div v-else class="card hs" aria-hidden="true">
    <SkeletonBlock width="36px" height="36px" />
    <div class="hs-text skeleton-stack">
      <SkeletonBlock width="30%" />
      <SkeletonBlock width="55%" height="12px" />
    </div>
  </div>
</template>

<style scoped>
.hs {
  --tone: var(--text-3);
  --tone-soft: var(--surface-2);
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 14px;
  padding: 12px 16px;
}
.hs.is-ok {
  --tone: var(--ok);
  --tone-soft: var(--ok-soft);
}
.hs.is-warn {
  --tone: var(--warn);
  --tone-soft: var(--warn-soft);
  border-color: var(--warn-border);
}
.hs.is-danger {
  --tone: var(--danger);
  --tone-soft: var(--danger-soft);
  border-color: var(--danger-border);
}
.hs-icon {
  flex: none;
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  border-radius: 50%;
  background: var(--tone-soft);
  color: var(--tone);
}
.hs-text {
  flex: 1 1 260px;
  min-width: 0;
}
.hs-title {
  font-size: var(--fs-md);
  font-weight: 600;
  line-height: 1.35;
}
.hs-sub {
  margin-top: 1px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.hs-list {
  display: grid;
  gap: 2px;
  margin: 3px 0 0;
  padding: 0;
  list-style: none;
  font-size: var(--fs-sm);
}
.hs-item {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  overflow-wrap: anywhere;
}
.hs-item > .icon {
  margin-top: 3px;
}
.hs-item > .icon.is-warn {
  color: var(--warn);
}
.hs-item > .icon.is-danger {
  color: var(--danger);
}
.hs-since,
.hs-more {
  color: var(--text-2);
}
.hs-more {
  padding-left: 19px;
}
.hs-go {
  margin-left: auto;
}
</style>
