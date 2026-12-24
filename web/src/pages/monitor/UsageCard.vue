<script setup lang="ts">
import { computed, ref } from 'vue'
import type { WatchUsage, WatchUser } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import type { IconName } from '../../components/ui/icons'
import { duration, fromMB, num } from '../../utils/format'
import { targetRoute } from './targets'

// "Dùng nhiều nhất": who the server worked for over a time, by CPU, memory or
// visitors. CPU is a share of the whole VPS here, so the rows add up to it.
const props = withDefaults(defineProps<{ usage: WatchUsage | null; title?: string; subtitle?: string; error?: string }>(), { title: 'Dùng nhiều nhất' })
defineSlots<{ actions?: () => unknown }>()

type By = 'cpu' | 'mem' | 'web'
const BY: { id: By; label: string }[] = [
  { id: 'cpu', label: 'CPU' },
  { id: 'mem', label: 'RAM' },
  { id: 'web', label: 'Truy cập' },
]
const by = ref<By>('cpu')
const SHOWN = 6
const all = ref(false)

const ICONS: Record<string, IconName> = { site: 'globe', project: 'box', service: 'database' }

function sub(w: WatchUser): string {
  if (w.kind === 'service') return 'Dịch vụ dùng chung'
  if (w.kind === 'project') return w.domains.length ? w.domains.slice(0, 2).join(', ') + (w.domains.length > 2 ? ` +${w.domains.length - 2}` : '') : 'Project'
  return w.project ? `Project ${w.project}` : 'Website'
}

const list = computed(() => {
  const u = props.usage
  if (!u) return []
  const cores = Math.max(1, u.cores)
  const pick: Record<By, { on: (w: WatchUser) => boolean; v: (w: WatchUser) => number; text: (w: WatchUser) => string; more: (w: WatchUser) => string }> = {
    cpu: {
      on: (w) => w.cpu >= 0.05,
      v: (w) => w.cpu / cores,
      text: (w) => `${num(w.cpu / cores, 1)}%`,
      more: (w) => `cao nhất ${num(Math.max(w.cpu_max, w.cpu) / cores, 1)}%`,
    },
    mem: { on: (w) => w.mem_mb > 0, v: (w) => w.mem_mb, text: (w) => fromMB(w.mem_mb), more: () => '' },
    web: {
      on: (w) => w.kind === 'site' && w.req > 0,
      v: (w) => w.req,
      text: (w) => `${num(w.req, w.req < 10 ? 1 : 0)} request/phút`,
      more: (w) => [w.ms >= 0 ? `phản hồi ${num(w.ms)} ms` : '', w.err >= 0.1 ? `lỗi 5xx ${num(w.err, 1)}%` : '', w.work_sec >= 60 ? `khách chờ tổng cộng ${duration(w.work_sec)}` : ''].filter(Boolean).join(' · '),
    },
  }
  const p = pick[by.value]
  const rows = u.items.filter(p.on).sort((a, b) => p.v(b) - p.v(a))
  const top = by.value === 'cpu' ? 100 : rows.length ? p.v(rows[0]) : 1
  return rows.map((w) => ({ id: `${w.kind}-${w.name}`, w, icon: ICONS[w.kind] ?? 'box', to: targetRoute(w.kind, w.name, w.type), sub: sub(w), text: p.text(w), more: p.more(w), width: Math.min(100, (100 * p.v(w)) / top) }))
})
const rows = computed(() => (all.value ? list.value : list.value.slice(0, SHOWN)))

/** what the rows do not explain: the system, the panel, Cloudflare's tunnel… */
const rest = computed(() => {
  const u = props.usage
  if (!u || by.value !== 'cpu' || u.cpu === null) return null
  const known = u.items.reduce((a, w) => a + Math.max(0, w.cpu), 0) / Math.max(1, u.cores)
  return { total: u.cpu, other: Math.max(0, u.cpu - known) }
})
</script>

<template>
  <BaseCard :title="title" :subtitle="subtitle" flush>
    <template #actions>
      <slot name="actions" />
      <div class="seg" role="group" aria-label="Xếp theo">
        <button v-for="b in BY" :key="b.id" type="button" class="seg-btn" :aria-pressed="by === b.id" @click="by = b.id">{{ b.label }}</button>
      </div>
    </template>
    <p v-if="error" class="none">{{ error }}</p>
    <div v-else-if="!usage" class="none skeleton-stack" aria-hidden="true"><SkeletonBlock v-for="i in 4" :key="i" height="30px" /></div>
    <template v-else>
      <p v-if="rest" class="total">
        VPS dùng trung bình <strong>{{ num(rest.total, 1) }}% CPU</strong><template v-if="rest.other >= 1">, trong đó {{ num(rest.other, 1) }}% là hệ điều hành và phần khác</template>.
      </p>
      <ol v-if="rows.length" class="rows">
        <li v-for="r in rows" :key="r.id" class="row">
          <AppIcon :name="r.icon" :size="16" />
          <span class="who">
            <RouterLink v-if="r.to" class="name" :to="r.to">{{ r.w.title }}</RouterLink>
            <span v-else class="name">{{ r.w.title }}</span>
            <span class="cell-sub">{{ r.sub }}</span>
          </span>
          <span class="val">
            <strong>{{ r.text }}</strong>
            <span v-if="r.more" class="cell-sub">{{ r.more }}</span>
          </span>
          <span class="track" aria-hidden="true"><span class="fill" :style="{ width: `${r.width}%` }" /></span>
        </li>
      </ol>
      <p v-else class="none">{{ usage.items.length ? 'Không có gì đáng kể trong khoảng này.' : 'Chưa có số liệu cho khoảng này.' }}</p>
      <p v-if="list.length > SHOWN" class="more"><BaseButton size="sm" @click="all = !all">{{ all ? 'Thu gọn' : `Xem tất cả ${num(list.length)}` }}</BaseButton></p>
    </template>
  </BaseCard>
</template>

<style scoped>
.total,
.none {
  padding: 12px 16px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.total strong {
  color: var(--text);
}
.rows {
  margin: 0;
  padding: 0;
  list-style: none;
}
.row {
  display: grid;
  grid-template-columns: 16px minmax(0, 1fr) auto;
  gap: 4px 10px;
  align-items: start;
  padding: 9px 16px;
  border-top: 1px solid var(--border);
}
.row > .icon {
  margin-top: 2px;
  color: var(--text-2);
}
.who {
  min-width: 0;
}
.name {
  font-weight: 600;
  color: var(--text);
  overflow-wrap: anywhere;
}
.val {
  text-align: right;
  font-variant-numeric: tabular-nums;
}
.track {
  grid-column: 2 / -1;
  height: 5px;
  border-radius: 3px;
  background: var(--meter-track);
  overflow: hidden;
}
.fill {
  display: block;
  height: 100%;
  min-width: 2px;
  border-radius: 3px;
  background: var(--chart-1);
}
.more {
  padding: 10px 16px;
  border-top: 1px solid var(--border);
}
@container page (max-width: 560px) {
  .val .cell-sub {
    white-space: normal;
  }
  .val {
    max-width: 180px;
  }
}
</style>
