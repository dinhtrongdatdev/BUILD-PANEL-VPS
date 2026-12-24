<script setup lang="ts">
import { computed, defineAsyncComponent } from 'vue'
import type { AIFinding } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import { num } from '../../utils/format'
import { levelMeta } from '../health/levels'
import { whereOf } from './areas'

// One problem the assistant points at. The words are its own; the chart is
// drawn from the panel's numbers.
const TimeChart = defineAsyncComponent(() => import('../../components/charts/TimeChart.vue'))

const props = defineProps<{ f: AIFinding; active: boolean }>()
const emit = defineEmits<{ open: [] }>()

const meta = computed(() => levelMeta(props.f.level))
const max = computed(() => Math.max(1, ...(props.f.chart?.rows ?? []).map((r) => r.value)))
</script>

<template>
  <article class="find" :class="{ 'is-active': active }">
    <div class="top">
      <AppIcon :name="meta.icon" :size="18" class="mark" :class="`is-${meta.tone}`" />
      <div>
        <h3><span class="sr-only">{{ meta.label }}: </span>{{ f.title }}</h3>
        <p class="where">{{ whereOf(f) }}</p>
        <p>{{ f.detail }}</p>
      </div>
    </div>
    <figure v-if="f.chart" class="vis">
      <figcaption>{{ f.chart.title }}</figcaption>
      <dl v-if="f.chart.rows" class="bars">
        <div v-for="r in f.chart.rows" :key="r.label">
          <dt>{{ r.label }}</dt>
          <dd>
            <i :style="{ width: `${Math.max(1, (100 * r.value) / max)}%` }" aria-hidden="true" />
            <span>{{ num(r.value, r.value < 10 ? 1 : 0) }}{{ f.chart.unit }}</span>
          </dd>
        </div>
      </dl>
      <TimeChart
        v-else-if="f.chart.t && f.chart.v"
        :time="f.chart.t"
        :series="[{ label: f.chart.title.split(',')[0], color: '--chart-1', data: f.chart.v }]"
        :kind="f.chart.unit === '%' ? 'percent' : 'number'"
        :unit="f.chart.unit"
        :label="`Biểu đồ ${f.chart.title}`"
      />
    </figure>
    <button type="button" class="go" @click="emit('open')">
      <span>Xem cách xử lý</span>
      <AppIcon name="chevron-right" :size="16" />
    </button>
  </article>
</template>

<style scoped>
.find {
  min-width: 0;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  overflow: clip;
}
.find.is-active {
  border-color: var(--accent);
}
.top {
  display: grid;
  grid-template-columns: 18px minmax(0, 1fr);
  gap: 10px;
  padding: 12px 14px;
  overflow-wrap: anywhere;
}
.top p {
  margin-top: 4px;
  color: var(--text-2);
}
.top .where {
  margin-top: 0;
  font-size: var(--fs-sm);
}
h3 {
  font-size: var(--fs-md);
  font-weight: 600;
}
.mark {
  margin-top: 2px;
}
.is-danger {
  color: var(--danger);
}
.is-warn {
  color: var(--warn);
}
.is-neutral {
  color: var(--accent);
}
.is-ok {
  color: var(--ok);
}
.vis {
  min-width: 0;
  margin: 0;
  padding: 0 14px 12px 42px;
}
figcaption {
  margin-bottom: 6px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.bars {
  display: grid;
  gap: 6px;
  margin: 0;
  font-size: var(--fs-sm);
}
.bars > div {
  display: grid;
  grid-template-columns: minmax(0, 150px) minmax(0, 1fr);
  gap: 10px;
  align-items: center;
}
.bars dt {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
.bars dd {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0;
}
.bars i {
  flex: 0 1 auto;
  height: 8px;
  border-radius: 0 4px 4px 0;
  background: var(--chart-1);
}
.bars dd span {
  flex: none;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
.go {
  display: flex;
  align-items: center;
  justify-content: space-between;
  width: 100%;
  min-height: var(--tap);
  padding: 6px 14px 6px 42px;
  border: 0;
  border-top: 1px solid var(--border);
  background: var(--surface-2);
  color: var(--accent);
  font-size: var(--fs-sm);
  font-weight: 500;
  text-align: left;
}
.go:hover {
  background: var(--surface-3);
}
@container page (max-width: 600px) {
  .vis {
    padding-left: 14px;
  }
  .go {
    padding-left: 14px;
  }
}
</style>
