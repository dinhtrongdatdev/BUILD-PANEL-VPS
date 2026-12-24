<script setup lang="ts">
import { computed, useId } from 'vue'
import type { Overview } from '../../api/types'
import type { BoardItem } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { healthCounts, useHealth } from '../../composables/useHealth'
import { useNow } from '../../composables/useNow'
import { timeAgo } from '../../utils/format'
import { groupProblems } from '../health/groups'
import { isProblem, levelMeta, panelRoute } from '../health/levels'

// The first thing on the page: is anything wrong, what, and the way to it.
// Fixing and ignoring stay on "Sự cố", where the advice is.
const props = defineProps<{ items: BoardItem[]; overview: Overview | null }>()
const { health, error, refresh } = useHealth()
const now = useNow(15_000)
const id = useId()
const SHOWN = 3

const groups = computed(() => groupProblems((health.value?.checks ?? []).filter((c) => isProblem(c.level) && !c.ignored)))
const rows = computed(() =>
  groups.value.slice(0, SHOWN).map((g) => ({
    id: g.id,
    title: g.first.title,
    where: g.checks.length > 1 ? `${g.checks.length} nơi: ${g.checks.slice(0, 2).map((c) => c.where).join(', ')}…` : g.first.where,
    value: g.checks.length > 1 ? '' : g.first.value,
    since: g.checks.length > 1 || !g.first.since ? '' : timeAgo(Math.min(g.first.since, now.value), now.value),
    meta: levelMeta(g.first.level),
    to: g.checks.length > 1 ? null : g.first.incident ? { name: 'incident', params: { id: g.first.incident } } : panelRoute(g.first.link, g.first.key),
  })),
)
const tone = computed(() => (healthCounts.value.crit ? 'danger' : healthCounts.value.warn ? 'warn' : 'ok'))

const calm = computed(() => {
  const sites = props.items.filter((i) => i.kind === 'site').length
  const projects = props.items.length - sites
  const up = props.overview?.services.filter((s) => s.state === 'active').length ?? 0
  return `${sites} website, ${projects} project và ${up} dịch vụ hệ thống đang được theo dõi, không có gì bất thường.`
})
const checked = computed(() => (health.value ? `Kiểm tra lần cuối ${timeAgo(Math.min(health.value.checked_at, now.value), now.value)}` : ''))
</script>

<template>
  <section v-if="!health && error" class="card verdict is-warn" :aria-labelledby="id">
    <div class="head">
      <span class="mark" aria-hidden="true"><AppIcon name="alert" :size="20" /></span>
      <div class="text">
        <h2 :id="id" class="title">Chưa kiểm tra được tình trạng</h2>
        <p class="sub">{{ error }}</p>
      </div>
      <BaseButton @click="refresh">Thử lại</BaseButton>
    </div>
  </section>
  <section v-else-if="!health" class="card card-pad skeleton-stack" aria-hidden="true">
    <SkeletonBlock width="30%" height="18px" />
    <SkeletonBlock width="55%" />
  </section>
  <section v-else class="card verdict" :class="`is-${tone}`" :aria-labelledby="id">
    <div class="head">
      <span class="mark" aria-hidden="true"><AppIcon :name="tone === 'ok' ? 'check-circle' : tone === 'warn' ? 'alert' : 'x-circle'" :size="20" /></span>
      <div class="text" role="status">
        <h2 :id="id" class="title">{{ healthCounts.problems ? `${healthCounts.problems} việc cần xử lý` : 'Mọi thứ đang ổn' }}</h2>
        <p class="sub">{{ healthCounts.problems ? checked : `${calm} ${checked}.` }}</p>
      </div>
      <RouterLink class="btn btn-md" :class="healthCounts.problems ? 'btn-primary' : 'btn-secondary'" :to="{ name: healthCounts.problems ? 'health' : 'health-checks' }">
        <span class="btn-label">{{ healthCounts.problems ? 'Xem cách xử lý' : 'Xem các kiểm tra' }}</span>
      </RouterLink>
    </div>
    <ul v-if="rows.length" class="rows">
      <li v-for="r in rows" :key="r.id">
        <AppIcon :name="r.meta.icon" :size="16" :class="`is-${r.meta.tone}`" />
        <span class="sr-only">{{ r.meta.label }}:</span>
        <span class="what">
          <strong>{{ r.where }}</strong> · {{ r.title }}
          <span v-if="r.value" class="muted">({{ r.value }})</span>
        </span>
        <span v-if="r.since" class="when">{{ r.since }}</span>
        <RouterLink v-if="r.to" class="btn btn-secondary btn-sm" :to="r.to" :aria-label="`Xem sự cố của ${r.where}`">
          <span class="btn-label">Xem</span>
          <AppIcon name="chevron-right" :size="14" />
        </RouterLink>
      </li>
    </ul>
    <RouterLink v-if="groups.length > SHOWN" class="more" :to="{ name: 'health' }">Và {{ groups.length - SHOWN }} mục khác</RouterLink>
  </section>
</template>

<style scoped>
.verdict {
  border-left: 4px solid var(--ok-solid);
}
.verdict.is-warn {
  border-left-color: var(--meter-warn);
}
.verdict.is-danger {
  border-left-color: var(--danger-solid);
}
.head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 14px;
  padding: 14px 16px;
}
.mark {
  flex: none;
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  border-radius: 50%;
  background: var(--ok-soft);
  color: var(--ok);
}
.is-warn .mark {
  background: var(--warn-soft);
  color: var(--warn);
}
.is-danger .mark {
  background: var(--danger-soft);
  color: var(--danger);
}
.text {
  flex: 1 1 240px;
  min-width: 0;
}
.title {
  font-size: var(--fs-lg);
  font-weight: 650;
}
.sub,
.when,
.muted {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.rows {
  margin: 0;
  padding: 0;
  list-style: none;
}
.rows li {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 16px;
  border-top: 1px solid var(--border);
}
.rows .icon.is-warn {
  color: var(--warn);
}
.rows .icon.is-danger {
  color: var(--danger);
}
.what {
  flex: 1 1 auto;
  min-width: 0;
  overflow-wrap: anywhere;
}
.when {
  flex: none;
  white-space: nowrap;
}
.more {
  display: block;
  padding: 10px 16px;
  border-top: 1px solid var(--border);
  font-size: var(--fs-sm);
}
@container page (max-width: 560px) {
  .when {
    display: none;
  }
}
</style>
