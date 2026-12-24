<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter, type RouteLocationRaw } from 'vue-router'
import type { BoardItem } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import type { IconName } from '../../components/ui/icons'
import { dateTime, fromMB, num } from '../../utils/format'
import { found } from '../../utils/search'
import DayStrip from './DayStrip.vue'

// Every website and project on one line each, those in trouble first, then
// the busiest. The requests of a project are those of its websites.
const props = defineProps<{ items: BoardItem[] | null }>()
const router = useRouter()
const SHOWN = 8

const filter = ref<'' | 'bad' | 'site' | 'project'>('')
const query = ref('')
const all = ref(false)

type Tone = 'ok' | 'warn' | 'danger' | 'neutral'
const STATES: Record<BoardItem['state'], { label: string; tone: Tone; icon: IconName; rank: number }> = {
  crit: { label: 'Có sự cố', tone: 'danger', icon: 'x-circle', rank: 0 },
  warn: { label: 'Cảnh báo', tone: 'warn', icon: 'alert', rank: 1 },
  ok: { label: 'Hoạt động', tone: 'ok', icon: 'check-circle', rank: 2 },
  unknown: { label: 'Chưa kiểm tra', tone: 'neutral', icon: 'info', rank: 3 },
  paused: { label: 'Tạm dừng', tone: 'neutral', icon: 'pause', rank: 4 },
  stopped: { label: 'Đã dừng', tone: 'neutral', icon: 'stop', rank: 4 },
}
const MAINT = { label: 'Đang bảo trì', tone: 'neutral' as Tone, icon: 'clock' as IconName, rank: 3 }
const TYPES: Record<string, string> = { static: 'Web tĩnh', php: 'PHP', proxy: 'Chuyển tiếp', project: 'Website', go: 'Go', python: 'Python', node: 'Node.js' }

const bad = (i: BoardItem): boolean => !i.maint && (i.state === 'crit' || i.state === 'warn')

const traffic = computed(() => {
  const m = new Map<string, { req: number; bad: number; ms: number }>()
  for (const i of props.items ?? []) {
    if (i.kind !== 'site' || !i.project || i.req <= 0) continue
    const s = m.get(i.project) ?? { req: 0, bad: 0, ms: 0 }
    m.set(i.project, { req: s.req + i.req, bad: s.bad + (i.req * i.err) / 100, ms: s.ms + i.req * Math.max(0, i.ms) })
  }
  return m
})

function route(i: BoardItem): RouteLocationRaw {
  if (i.kind === 'site') return { name: 'website-detail', params: { name: i.name } }
  return { name: i.type === 'python' ? 'python-project-detail' : i.type === 'node' ? 'node-project-detail' : 'project-detail', params: { name: i.name } }
}

function sub(i: BoardItem): string {
  if (i.kind === 'site') return i.project ? `Project ${i.project}` : (TYPES[i.type] ?? i.type)
  const more = i.domains.length > 1 ? ` +${i.domains.length - 1}` : ''
  return [TYPES[i.type] ?? i.type, i.domains[0] ? i.domains[0] + more : 'chưa có tên miền'].join(' · ')
}

const counts = computed(() => {
  const l = props.items ?? []
  const sites = l.filter((i) => i.kind === 'site').length
  return { all: l.length, bad: l.filter(bad).length, site: sites, project: l.length - sites }
})
const FILTERS = computed(() => [
  { id: '' as const, label: 'Tất cả', n: counts.value.all },
  { id: 'bad' as const, label: 'Có vấn đề', n: counts.value.bad },
  { id: 'site' as const, label: 'Website', n: counts.value.site },
  { id: 'project' as const, label: 'Project', n: counts.value.project },
])

const matching = computed(() =>
  (props.items ?? [])
    .filter((i) => (filter.value === 'bad' ? bad(i) : !filter.value || i.kind === filter.value))
    .filter((i) => !query.value.trim() || found(`${i.title} ${i.name} ${i.project} ${i.domains.join(' ')}`, query.value.trim()))
    .map((i) => {
      const t = i.kind === 'project' ? traffic.value.get(i.name) : undefined
      const req = i.kind === 'site' ? i.req : i.domains.length ? (t?.req ?? 0) : -1
      const err = t ? (100 * t.bad) / t.req : i.err
      const ms = t ? Math.round(t.ms / t.req) : i.ms
      return { i, state: i.maint ? MAINT : (STATES[i.state] ?? STATES.unknown), why: i.maint ? `đến ${dateTime(i.maint)}` : i.problem, req, err, ms, to: route(i) }
    })
    .sort((a, b) => a.state.rank - b.state.rank || b.req - a.req || a.i.title.localeCompare(b.i.title)),
)
const rows = computed(() => (all.value ? matching.value : matching.value.slice(0, SHOWN)))
</script>

<template>
  <section class="card" aria-labelledby="board-title">
    <div class="bar">
      <h2 id="board-title" class="title">Website và project</h2>
      <div class="seg" role="group" aria-label="Lọc">
        <button v-for="f in FILTERS" :key="f.id" type="button" class="seg-btn" :aria-pressed="filter === f.id" @click="filter = f.id">
          {{ f.label }} <span class="count">{{ num(f.n) }}</span>
        </button>
      </div>
      <input v-model="query" class="input find" type="search" aria-label="Tìm website, project" placeholder="Tìm tên miền, project…" autocomplete="off" spellcheck="false" />
    </div>
    <div class="table-wrap">
      <table class="table btable" role="table">
        <thead role="rowgroup">
          <tr role="row">
            <th role="columnheader" scope="col">Tên</th>
            <th role="columnheader" scope="col">Tình trạng</th>
            <th role="columnheader" scope="col">30 ngày qua</th>
            <th role="columnheader" scope="col" class="is-num">Request/phút</th>
            <th role="columnheader" scope="col" class="is-num">Lỗi 5xx</th>
            <th role="columnheader" scope="col" class="is-num">Phản hồi</th>
            <th role="columnheader" scope="col" class="is-num">CPU</th>
            <th role="columnheader" scope="col" class="is-num">RAM</th>
          </tr>
        </thead>
        <tbody role="rowgroup">
          <template v-if="items">
            <tr v-for="r in rows" :key="`${r.i.kind}-${r.i.name}`" role="row" class="row-link" @click="router.push(r.to)">
              <td role="cell" class="is-name">
                <span class="who">
                  <AppIcon :name="r.i.kind === 'site' ? 'globe' : 'box'" :size="16" :aria-label="r.i.kind === 'site' ? 'Website' : 'Project'" />
                  <span class="who-text">
                    <RouterLink class="name" :to="r.to" @click.stop>{{ r.i.title }}</RouterLink>
                    <span class="cell-sub">{{ sub(r.i) }}</span>
                  </span>
                </span>
              </td>
              <td role="cell" class="is-state">
                <BaseBadge :tone="r.state.tone"><AppIcon :name="r.state.icon" :size="13" />{{ r.state.label }}</BaseBadge>
                <span v-if="r.why" class="cell-sub why" :title="r.why">{{ r.why }}</span>
              </td>
              <td role="cell" class="is-days" data-label="30 ngày qua">
                <span class="days">
                  <DayStrip :days="r.i.days" :up="r.i.up" />
                  <span class="up">{{ r.i.up < 0 ? '–' : `${num(r.i.up, 2)}%` }}</span>
                </span>
              </td>
              <td role="cell" class="is-num" data-label="Request/phút">{{ r.req < 0 ? '–' : num(r.req, r.req < 10 ? 1 : 0) }}</td>
              <td role="cell" class="is-num" :class="{ bad: r.req >= 1 && r.err >= 5 }" data-label="Lỗi 5xx">{{ r.req > 0 ? `${num(r.err, 1)}%` : '–' }}</td>
              <td role="cell" class="is-num" data-label="Phản hồi">{{ r.req > 0 && r.ms >= 0 ? `${num(r.ms)} ms` : '–' }}</td>
              <td role="cell" class="is-num" :class="{ 'is-empty': r.i.cpu < 0 }" data-label="CPU">{{ r.i.cpu < 0 ? '–' : `${num(r.i.cpu, 1)}%` }}</td>
              <td role="cell" class="is-num" :class="{ 'is-empty': r.i.mem_mb <= 0 }" data-label="RAM">
                {{ r.i.mem_mb > 0 ? fromMB(r.i.mem_mb) : '–' }}
                <span v-if="r.i.mem_mb > 0 && r.i.mem_max_mb > 0" class="cell-sub">/ {{ fromMB(r.i.mem_max_mb) }}</span>
              </td>
            </tr>
            <tr v-if="!rows.length" role="row">
              <td role="cell" colspan="8" class="none">
                <template v-if="!items.length">
                  Chưa có gì để theo dõi. <RouterLink :to="{ name: 'websites' }">Thêm website</RouterLink> hoặc
                  <RouterLink :to="{ name: 'projects' }">tạo project</RouterLink>.
                </template>
                <template v-else>{{ filter === 'bad' && !query ? 'Không có website hay project nào gặp vấn đề.' : 'Không có mục nào khớp.' }}</template>
              </td>
            </tr>
          </template>
          <SkeletonRows v-else :cols="8" :rows="5" />
        </tbody>
      </table>
    </div>
    <p v-if="matching.length > SHOWN" class="more">
      <BaseButton size="sm" @click="all = !all">{{ all ? 'Thu gọn' : `Xem tất cả ${num(matching.length)}` }}</BaseButton>
    </p>
  </section>
</template>

<style scoped>
.bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 14px;
  padding: 12px 16px;
}
.title {
  font-size: var(--fs-md);
  font-weight: 600;
}
.count {
  margin-left: 2px;
  color: var(--text-3);
  font-variant-numeric: tabular-nums;
}
.find {
  flex: 0 1 260px;
  margin-left: auto;
}
.row-link {
  cursor: pointer;
}
.who {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  min-width: 0;
}
.who > .icon {
  flex: none;
  margin-top: 2px;
  color: var(--text-2);
}
.who-text {
  min-width: 0;
}
.name {
  font-weight: 600;
  color: var(--text);
  overflow-wrap: anywhere;
}
.why {
  display: block;
  max-width: 230px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.days {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}
.up {
  min-width: 52px;
  font-size: var(--fs-sm);
  font-variant-numeric: tabular-nums;
}
.bad {
  font-weight: 600;
  color: var(--danger);
}
.none {
  color: var(--text-2);
}
.more {
  padding: 10px 16px;
  border-top: 1px solid var(--border);
}
@container page (max-width: 760px) {
  /* one row that scrolls sideways */
  .bar .seg {
    flex-wrap: nowrap;
    max-width: 100%;
    overflow-x: auto;
    scrollbar-width: none;
  }
  .bar .seg-btn {
    flex: none;
    padding: 4px 11px;
    white-space: nowrap;
  }
  /* nothing to tell: no cell */
  .btable .is-empty {
    display: none;
  }
  .find {
    flex: 1 1 100%;
    margin-left: 0;
  }
  .btable,
  .btable tbody,
  .btable :deep(td) {
    display: block;
  }
  .btable thead {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
  }
  .btable tbody :deep(tr) {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 10px 12px;
    padding: 14px 16px;
    border-bottom: 1px solid var(--border);
  }
  .btable :deep(td),
  .btable :deep(td:first-child),
  .btable :deep(td:last-child) {
    width: auto;
    padding: 0;
    border: 0;
    text-align: left;
  }
  .btable td[data-label]::before {
    content: attr(data-label);
    display: block;
    font-size: var(--fs-xs);
    font-weight: 400;
    color: var(--text-2);
  }
  .btable .is-name,
  .btable .is-state,
  .btable .is-days,
  .btable .none {
    grid-column: 1 / -1;
  }
  .btable .cell-sub {
    display: inline;
  }
  .who-text .cell-sub,
  .btable .why {
    display: block;
    max-width: none;
    white-space: normal;
  }
}
</style>
