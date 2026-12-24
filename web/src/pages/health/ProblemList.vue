<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../../api'
import type { HealthCheck, Job } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import { dateTime } from '../../utils/format'
import JobDialog from '../database/JobDialog.vue'
import { groupProblems, matches } from './groups'
import IgnoreButton from './IgnoreButton.vue'
import { levelMeta, panelRoute, since } from './levels'

// The same problem of several websites is one row that opens. "Bỏ qua" takes
// a known one out of the list.
// "Cần xử lý": every check at warn or crit (the server sends them worst
// first), with what was measured, what to do and a way to the page that fixes it.
// A check the panel can repair itself carries a fix: its command is shown
// and "Chạy ngay" runs it as a job (only its id goes to the server, which
// keeps the list of repairs), then the checks are read again.
const props = defineProps<{ checks: HealthCheck[]; now: number }>()
const emit = defineEmits<{ changed: [] }>()

const PAGE = 15
const query = ref('')
const shown = ref(PAGE)

const all = computed(() => groupProblems(props.checks.filter((c) => matches(c, query.value))))
/** the text all have in common; each member shows its own when they differ */
const same = (cs: HealthCheck[], k: 'detail' | 'hint'): string => (cs.every((c) => c[k] === cs[0][k]) ? cs[0][k] : '')

const rows = computed(() =>
  all.value.slice(0, shown.value).map((g) => ({
    id: g.id,
    c: g.first,
    many: g.checks.length > 1 ? g.checks : null,
    checks: g.checks,
    unit: g.first.group === 'web' ? 'website' : 'nơi',
    detail: same(g.checks, 'detail'),
    hint: same(g.checks, 'hint'),
    meta: levelMeta(g.first.level),
    to: g.checks.length > 1 ? null : panelRoute(g.first.link, g.first.key),
  })),
)

const starting = ref('')
const job = ref<Job | null>(null)

async function runFix(c: HealthCheck): Promise<void> {
  const fix = c.fix
  if (!fix || starting.value) return
  if (
    fix.confirm &&
    !(await confirmDialog({ title: `${c.where}: chạy lệnh sửa?`, message: fix.confirm, confirmText: 'Chạy ngay' }))
  )
    return
  starting.value = c.key
  try {
    job.value = await api.healthFix(fix.id)
  } catch (e) {
    toastError(e)
  } finally {
    starting.value = ''
  }
}

function onFinished(j: Job): void {
  if (j.state === 'done') toast.success(`${j.title || 'Sửa lỗi'}: hoàn tất`)
  emit('changed')
}

function closeJob(): void {
  job.value = null
  emit('changed')
}
</script>

<template>
  <BaseCard
    title="Cần xử lý"
    :subtitle="checks.length ? `${checks.length} mục, nghiêm trọng nhất ở trên` : undefined"
    flush
  >
    <template v-if="checks.length > 8" #actions>
      <input v-model="query" class="input find" type="search" aria-label="Tìm trong các mục cần xử lý" placeholder="Tìm website, vấn đề…" />
    </template>
    <ul v-if="rows.length" class="problems">
      <li v-for="{ id, c, many, unit, detail, hint, checks: members, meta, to } in rows" :key="id" class="problem" :class="`is-${meta.tone}`">
        <div class="problem-head">
          <BaseBadge :tone="meta.tone">
            <AppIcon :name="meta.icon" :size="13" />
            {{ meta.label }}
          </BaseBadge>
          <h3 class="problem-title">
            <span class="problem-where">{{ many ? `${many.length} ${unit}` : c.where }}</span>
            <span v-if="many || (c.where && c.title)" aria-hidden="true"> · </span>
            <span>{{ c.title }}</span>
          </h3>
          <span v-if="!many && c.value" class="problem-value">{{ c.value }}</span>
        </div>
        <details v-if="many" class="members">
          <summary>Xem {{ many.length }} {{ unit }}: {{ many.slice(0, 3).map((m) => m.where).join(', ') }}{{ many.length > 3 ? '…' : '' }}</summary>
          <ul>
            <li v-for="m in many" :key="m.key">
              <span class="member-text">
                <RouterLink v-if="panelRoute(m.link, m.key)" :to="panelRoute(m.link, m.key)!">{{ m.where }}</RouterLink>
                <strong v-else>{{ m.where }}</strong>
                <span v-if="m.value" class="member-value">{{ m.value }}</span>
                <span v-if="m.since" class="problem-time">{{ since(m.since, now) }}</span>
                <RouterLink v-if="m.incident" class="problem-time" :to="{ name: 'incident', params: { id: m.incident } }">Diễn biến</RouterLink>
                <span v-if="!detail && m.detail" class="member-more">{{ m.detail }}</span>
                <span v-if="!hint && m.hint" class="member-more">{{ m.hint }}</span>
              </span>
              <IgnoreButton :checks="[m]" @changed="emit('changed')" />
            </li>
          </ul>
        </details>
        <p v-if="detail" class="problem-detail">{{ detail }}</p>
        <div v-if="hint || c.fix" class="problem-hint">
          <AppIcon name="info" :size="14" />
          <div class="problem-hint-body">
            <span><strong>Cách xử lý:</strong> {{ hint }}</span>
            <div v-if="c.fix" class="problem-fix">
              <code class="problem-cmd">{{ c.fix.command }}</code>
              <BaseButton size="sm" variant="primary" :loading="starting === c.key" :disabled="!!starting && starting !== c.key" @click="runFix(c)">
                <template #icon><AppIcon name="play" :size="13" /></template>
                Chạy ngay
                <span class="sr-only">: {{ c.fix.command }}</span>
              </BaseButton>
            </div>
          </div>
        </div>
        <div class="problem-foot">
          <span v-if="!many && c.since" class="problem-since">
            <AppIcon name="clock" :size="13" />
            Bắt đầu: {{ since(c.since, now) }}
            <time class="problem-time" :datetime="new Date(c.since * 1000).toISOString()">({{ dateTime(c.since) }})</time>
          </span>
          <IgnoreButton class="problem-go" :checks="members" @changed="emit('changed')" />
          <RouterLink v-if="!many && c.incident" class="btn btn-secondary btn-sm" :to="{ name: 'incident', params: { id: c.incident } }">
            <span class="btn-label">Xem diễn biến</span>
            <span class="sr-only">của {{ c.where }}, {{ c.title }}</span>
          </RouterLink>
          <RouterLink v-if="to" class="btn btn-secondary btn-sm" :to="to">
            <span class="btn-label">Đi tới</span>
            <span class="sr-only">trang xử lý: {{ c.where }}, {{ c.title }}</span>
            <AppIcon name="chevron-right" :size="14" />
          </RouterLink>
        </div>
      </li>
    </ul>
    <p v-else-if="checks.length" class="none">Không có mục nào khớp “{{ query }}”.</p>
    <EmptyState v-else icon="check-circle" title="Không có vấn đề nào">
      Mọi kiểm tra đều bình thường. Trang tự kiểm tra lại mỗi phút.
    </EmptyState>
    <p v-if="all.length > shown" class="more">
      <BaseButton size="sm" @click="shown += PAGE">Hiện thêm ({{ all.length - shown }})</BaseButton>
    </p>
    <JobDialog :job="job" @finished="onFinished" @close="closeJob" />
  </BaseCard>
</template>

<style scoped>
.problems {
  margin: 0;
  padding: 0;
  list-style: none;
}
.problem {
  --stripe: var(--border-strong);
  display: grid;
  gap: 6px;
  padding: 12px 16px 12px 19px;
  border-top: 1px solid var(--border);
  box-shadow: inset 3px 0 0 var(--stripe);
}
.problem:first-child {
  border-top: 0;
}
/* the stripe follows the card's rounded corner */
.problem:last-child {
  border-bottom-left-radius: calc(var(--radius-lg) - 1px);
}
.problem.is-warn {
  --stripe: var(--meter-warn);
}
.problem.is-danger {
  --stripe: var(--danger-solid);
}
.problem-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 10px;
}
.problem-head .badge {
  align-self: center;
}
.problem-title {
  flex: 1 1 220px;
  min-width: 0;
  font-size: var(--fs-md);
  font-weight: 400;
  line-height: 1.4;
  overflow-wrap: anywhere;
}
.problem-where {
  font-weight: 650;
}
.problem-value {
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}
.problem.is-danger .problem-value {
  color: var(--danger);
}
.problem.is-warn .problem-value {
  color: var(--warn);
}
.problem-detail {
  font-size: var(--fs-sm);
  color: var(--text-2);
  overflow-wrap: anywhere;
}
.problem-hint {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  padding: 7px 10px;
  border-radius: var(--radius);
  background: var(--surface-2);
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
.problem-hint > .icon {
  flex: none;
  margin-top: 2px;
  color: var(--accent);
}
.problem-hint-body {
  display: grid;
  gap: 6px;
  min-width: 0;
}
.problem-fix {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 10px;
}
.problem-cmd {
  padding: 2px 7px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--surface);
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
.find {
  width: min(260px, 60vw);
}
.members {
  font-size: var(--fs-sm);
}
.members summary {
  color: var(--accent);
  cursor: pointer;
  overflow-wrap: anywhere;
}
.members ul {
  max-height: 340px;
  margin: 6px 0 0;
  padding: 0;
  overflow-y: auto;
  list-style: none;
}
.members li {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 5px 4px 5px 0;
  border-top: 1px solid var(--border);
}
.member-text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-wrap: wrap;
  gap: 0 10px;
  overflow-wrap: anywhere;
}
.member-value {
  color: var(--text-2);
}
.member-more {
  flex-basis: 100%;
  color: var(--text-2);
}
.none,
.more {
  margin: 0;
  padding: 12px 16px;
  border-top: 1px solid var(--border);
  text-align: center;
}
.problem-foot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 6px 12px;
}
.problem-since {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0 5px;
  font-size: var(--fs-xs);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.problem-time {
  color: var(--text-3);
}
.problem-go {
  margin-left: auto;
}
</style>
