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
import { levelMeta, panelRoute, since } from './levels'

// "Cần xử lý": every check at warn or crit (the server sends them worst
// first), with what was measured, what to do and a way to the page that fixes it.
// A check the panel can repair itself carries a fix: its command is shown
// and "Chạy ngay" runs it as a job (only its id goes to the server, which
// keeps the list of repairs), then the checks are read again.
const props = defineProps<{ checks: HealthCheck[]; now: number }>()
const emit = defineEmits<{ changed: [] }>()

const rows = computed(() => props.checks.map((c) => ({ c, meta: levelMeta(c.level), to: panelRoute(c.link, c.key) })))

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
    <ul v-if="rows.length" class="problems">
      <li v-for="{ c, meta, to } in rows" :key="c.key" class="problem" :class="`is-${meta.tone}`">
        <div class="problem-head">
          <BaseBadge :tone="meta.tone">
            <AppIcon :name="meta.icon" :size="13" />
            {{ meta.label }}
          </BaseBadge>
          <h3 class="problem-title">
            <span class="problem-where">{{ c.where }}</span>
            <span v-if="c.where && c.title" aria-hidden="true"> · </span>
            <span>{{ c.title }}</span>
          </h3>
          <span v-if="c.value" class="problem-value">{{ c.value }}</span>
        </div>
        <p v-if="c.detail" class="problem-detail">{{ c.detail }}</p>
        <div v-if="c.hint || c.fix" class="problem-hint">
          <AppIcon name="info" :size="14" />
          <div class="problem-hint-body">
            <span><strong>Cách xử lý:</strong> {{ c.hint }}</span>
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
        <div v-if="c.since || to" class="problem-foot">
          <span v-if="c.since" class="problem-since">
            <AppIcon name="clock" :size="13" />
            Bắt đầu: {{ since(c.since, now) }}
            <time class="problem-time" :datetime="new Date(c.since * 1000).toISOString()">({{ dateTime(c.since) }})</time>
          </span>
          <RouterLink v-if="to" class="btn btn-secondary btn-sm problem-go" :to="to">
            <span class="btn-label">Đi tới</span>
            <span class="sr-only">trang xử lý: {{ c.where }}, {{ c.title }}</span>
            <AppIcon name="chevron-right" :size="14" />
          </RouterLink>
        </div>
      </li>
    </ul>
    <EmptyState v-else icon="check-circle" title="Không có vấn đề nào">
      Mọi kiểm tra đều bình thường. Trang tự kiểm tra lại mỗi phút.
    </EmptyState>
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
