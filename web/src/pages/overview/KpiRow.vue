<script setup lang="ts">
import { computed } from 'vue'
import type { Board, BoardFigures } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import { level } from '../../utils/format'
import { before, figure, METRICS, type Metric, type MetricId } from './metrics'
import Sparkline from './Sparkline.vue'

// The six figures. Pressing one draws it in the big chart below. A figure in
// trouble has an icon beside it, not only a colour.
const props = defineProps<{ board: Board | null; now: BoardFigures; picked: MetricId }>()
const emit = defineEmits<{ pick: [id: MetricId] }>()

function tone(m: Metric, v: number | null): '' | 'warn' | 'danger' {
  if (v === null) return ''
  if (m.id === 'err') return (props.now.req ?? 0) < 1 || v < 1 ? '' : v >= 5 ? 'danger' : 'warn'
  if (!m.percent) return ''
  const l = level(v)
  return l === 'ok' ? '' : l
}

const tiles = computed(() =>
  METRICS.map((m) => {
    const v = props.now[m.id]
    const was = before(props.board, m)
    return { m, value: figure(m, v), was: was === null ? '' : figure(m, was), tone: tone(m, v), series: props.board?.[m.id] ?? [] }
  }),
)
</script>

<template>
  <section class="card kpis" aria-label="Chỉ số chính, bấm để xem biểu đồ">
    <button
      v-for="t in tiles"
      :key="t.m.id"
      type="button"
      class="kpi"
      :aria-pressed="picked === t.m.id"
      @click="emit('pick', t.m.id)"
    >
      <span class="label">{{ t.m.label }}</span>
      <span class="value" :class="t.tone && `is-${t.tone}`">
        {{ t.value }}
        <AppIcon v-if="t.tone" name="alert" :size="15" />
      </span>
      <Sparkline :data="t.series" :max="t.m.percent ? 100 : undefined" />
      <span class="was">{{ t.was ? `Hôm qua giờ này ${t.was}` : 'Chưa có số hôm qua' }}</span>
    </button>
  </section>
</template>

<style scoped>
.kpis {
  display: grid;
  grid-template-columns: repeat(6, minmax(0, 1fr));
  overflow: hidden;
}
.kpi {
  position: relative;
  display: grid;
  gap: 2px;
  min-width: 0;
  padding: 14px 16px 12px;
  border: 0;
  border-left: 1px solid var(--border);
  background: transparent;
  color: var(--text);
  text-align: left;
}
.kpi:first-child {
  border-left: 0;
}
.kpi:hover {
  background: var(--surface-2);
}
.kpi[aria-pressed='true'] {
  background: var(--accent-soft);
}
.kpi:focus-visible {
  outline-offset: -3px;
}
.label {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.value {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: var(--fs-2xl);
  font-weight: 650;
  line-height: 1.3;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.value.is-warn {
  color: var(--warn);
}
.value.is-danger {
  color: var(--danger);
}
.was {
  overflow: hidden;
  font-size: var(--fs-xs);
  color: var(--text-2);
  text-overflow: ellipsis;
  white-space: nowrap;
}
@container page (max-width: 1060px) {
  .kpis {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
  .kpi:nth-child(4) {
    border-left: 0;
  }
  .kpi:nth-child(n + 4) {
    border-top: 1px solid var(--border);
  }
}
@container page (max-width: 560px) {
  .kpis {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .kpi:nth-child(n) {
    border-left: 1px solid var(--border);
    padding: 12px 14px 10px;
  }
  .kpi:nth-child(odd) {
    border-left: 0;
  }
  .kpi:nth-child(n + 3) {
    border-top: 1px solid var(--border);
  }
}
</style>
