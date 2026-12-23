<script setup lang="ts">
import { computed, reactive } from 'vue'
import type { HealthCheck } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import { GROUPS, groupMeta, levelMeta, panelRoute, type GroupMeta, type LevelTone } from './levels'

// "Tất cả kiểm tra": every check, one block per group (Hệ thống, Dịch vụ,
// MariaDB, Redis, Bảo mật), one compact row each. Problems keep the server's
// worst-first order inside their group. A row that is not "ok" links to the
// Healthy rows are folded into a count per group.
// page that deals with it (info rows, e.g. "Cần khởi động lại", appear only here).
const props = defineProps<{ checks: HealthCheck[] }>()

interface Row {
  c: HealthCheck
  label: string
  icon: GroupMeta['icon']
  tone: LevelTone
  to: string | null
}

const open = reactive(new Set<string>())
const toggle = (id: string): void => void (open.delete(id) || open.add(id))

interface GroupView extends GroupMeta {
  rows: Row[]
  fine: Row[]
  summary: { text: string; tone: LevelTone }
}

const groups = computed<GroupView[]>(() => {
  const by = new Map<string, HealthCheck[]>()
  for (const c of props.checks) {
    const list = by.get(c.group)
    if (list) list.push(c)
    else by.set(c.group, [c])
  }
  const known = GROUPS.map((g) => g.id as string)
  const order = [...known, ...[...by.keys()].filter((k) => !known.includes(k))]
  return order
    .filter((id) => by.has(id))
    .map((id) => {
      const checks = by.get(id)!
      const crit = checks.filter((c) => c.level === 'crit' && !c.ignored).length
      const warn = checks.filter((c) => c.level === 'warn' && !c.ignored).length
      const summary: GroupView['summary'] = crit
        ? { text: `${crit} nghiêm trọng`, tone: 'danger' }
        : warn
          ? { text: `${warn} cảnh báo`, tone: 'warn' }
          : { text: 'Ổn định', tone: 'ok' }
      const row = (c: HealthCheck): Row => {
        const m = levelMeta(c.level)
        return { c, label: m.label, icon: m.icon, tone: m.tone, to: c.level === 'ok' ? null : panelRoute(c.link, c.key) }
      }
      return {
        ...groupMeta(id),
        summary,
        rows: checks.filter((c) => c.level !== 'ok' && !c.ignored).map(row),
        fine: checks.filter((c) => c.level === 'ok').map(row),
      }
    })
})
</script>

<template>
  <BaseCard title="Tất cả kiểm tra" :subtitle="checks.length ? `${checks.length} mục, kiểm tra lại mỗi phút` : undefined">
    <div v-if="groups.length" class="groups">
      <section v-for="g in groups" :key="g.id" class="group">
        <h3 class="group-title">
          <AppIcon :name="g.icon" :size="15" />
          <span>{{ g.label }}</span>
          <BaseBadge class="group-summary" :tone="g.summary.tone">{{ g.summary.text }}</BaseBadge>
        </h3>
        <ul class="rows">
          <li v-for="r in open.has(g.id) ? [...g.rows, ...g.fine] : g.rows" :key="r.c.key" class="row" :class="`is-${r.tone}`" :title="r.c.detail || undefined">
            <AppIcon class="row-icon" :name="r.icon" :size="15" />
            <span class="sr-only">{{ r.label }}:</span>
            <RouterLink v-if="r.to" class="row-text row-link" :to="r.to">
              <span class="row-where">{{ r.c.where }}</span>
              <span class="row-title">{{ r.c.title }}</span>
            </RouterLink>
            <span v-else class="row-text">
              <span class="row-where">{{ r.c.where }}</span>
              <span class="row-title">{{ r.c.title }}</span>
            </span>
            <span class="row-value">{{ r.c.value || '–' }}</span>
          </li>
        </ul>
        <button v-if="g.fine.length" type="button" class="fold" :aria-expanded="open.has(g.id)" @click="toggle(g.id)">
          <AppIcon name="check-circle" :size="15" />
          {{ g.fine.length }} mục bình thường
          <span class="fold-act">{{ open.has(g.id) ? 'Thu gọn' : 'Xem' }}</span>
        </button>
      </section>
    </div>
    <EmptyState v-else icon="info" title="Chưa có kiểm tra nào" />
  </BaseCard>
</template>

<style scoped>
.groups {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 340px), 1fr));
  gap: 20px 28px;
  align-items: start;
}
.group {
  min-width: 0;
}
.group-title {
  display: flex;
  align-items: center;
  gap: 7px;
  margin: 0 0 4px;
  padding-bottom: 7px;
  border-bottom: 1px solid var(--border);
  font-size: var(--fs-sm);
  font-weight: 600;
}
.group-title > .icon {
  color: var(--text-2);
}
.group-summary {
  margin-left: auto;
}
.rows {
  margin: 0;
  padding: 0;
  list-style: none;
}
.row {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 6px 0;
  border-top: 1px solid var(--border);
}
.row:first-child {
  border-top: 0;
}
.group .rows {
  max-height: 420px;
  overflow-y: auto;
}
.fold {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 6px 0;
  border: 0;
  background: none;
  color: var(--text-2);
  font: inherit;
  font-size: var(--fs-sm);
  cursor: pointer;
}
.fold .icon {
  color: var(--ok);
}
.fold-act {
  margin-left: auto;
  color: var(--accent);
}
.row-icon {
  margin-top: 2px;
  color: var(--text-3);
}
.row.is-ok .row-icon {
  color: var(--ok);
}
.row.is-warn .row-icon {
  color: var(--warn);
}
.row.is-danger .row-icon {
  color: var(--danger);
}
.row-text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-wrap: wrap;
  column-gap: 6px;
  font-size: var(--fs-sm);
  line-height: 1.4;
}
.row-link {
  color: inherit;
  text-decoration: none;
  border-radius: 2px;
}
.row-link .row-title {
  color: var(--accent);
}
.row-where {
  font-weight: 600;
  overflow-wrap: anywhere;
}
.row-title {
  color: var(--text-2);
  overflow-wrap: anywhere;
}
.row-value {
  flex: none;
  max-width: 45%;
  font-size: var(--fs-sm);
  font-weight: 500;
  text-align: right;
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}
.row.is-warn .row-value {
  color: var(--warn);
  font-weight: 600;
}
.row.is-danger .row-value {
  color: var(--danger);
  font-weight: 600;
}
.row.is-neutral .row-value {
  color: var(--text-2);
}
</style>
