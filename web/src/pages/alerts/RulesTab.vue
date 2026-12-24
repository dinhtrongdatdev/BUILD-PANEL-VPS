<script setup lang="ts">
import { onMounted, ref } from 'vue'
import type { AlertRule } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import { healthCounts, useHealth } from '../../composables/useHealth'
import { confirmDialog } from '../../state/confirm'
import { levelMeta } from '../health/levels'
import RuleDialog from './RuleDialog.vue'
import { CHANNELS, channelText, metricOf, ruleTail, ruleText, scopeText, type Plan } from './plan'

// "Ngưỡng riêng": the administrator's own thresholds, on top of what the
// panel watches by itself.
const props = defineProps<{ p: Plan; add: string }>()
const emit = defineEmits<{ added: [] }>()
const { plan, items, saving, change } = props.p
const { health } = useHealth()

const open = ref(false)
const editing = ref<AlertRule | null>(null)
function edit(r: AlertRule | null): void {
  editing.value = r
  open.value = true
}
onMounted(() => {
  if (props.add) edit(null)
})
function close(): void {
  open.value = false
  if (props.add) emit('added')
}

async function save(r: AlertRule): Promise<void> {
  const ok = await change(
    (p) => {
      const i = p.rules.findIndex((x) => x.id === r.id)
      if (i >= 0) p.rules[i] = r
      else p.rules.push(r)
    },
    r.id ? 'Đã lưu ngưỡng' : 'Đã thêm ngưỡng, panel bắt đầu theo dõi',
  )
  if (ok) close()
}
const toggle = (r: AlertRule): Promise<boolean> =>
  change((p) => {
    for (const x of p.rules) if (x.id === r.id) x.on = !r.on
  }, r.on ? 'Đã tắt ngưỡng' : 'Đã bật ngưỡng')
async function remove(r: AlertRule): Promise<void> {
  const ok = await confirmDialog({ title: 'Xóa ngưỡng này?', message: `${scopeText(r.scope, items.value)}: ${ruleTail(r)}.`, confirmText: 'Xóa', danger: true })
  if (ok) await change((p) => void (p.rules = p.rules.filter((x) => x.id !== r.id)), 'Đã xóa ngưỡng')
}
/** how many places are over it now */
const over = (r: AlertRule): number => (healthCounts.value.problems, health.value?.checks.filter((c) => c.key.startsWith(`rule:${r.id}:`)).length ?? 0)
</script>

<template>
  <BaseCard v-if="plan" title="Ngưỡng của bạn" subtitle="Ngoài các sự cố panel tự phát hiện, vượt ngưỡng ở đây cũng tính là sự cố và được báo" flush>
    <template #actions>
      <BaseButton variant="primary" @click="edit(null)">
        <template #icon><AppIcon name="plus" :size="14" /></template>
        Thêm ngưỡng
      </BaseButton>
    </template>
    <EmptyState v-if="!plan.rules.length" icon="bell" title="Chưa có ngưỡng nào">
      Ví dụ: website phản hồi chậm hơn 2 giây, project dùng quá 85% RAM, 30 phút không có ai truy cập.
    </EmptyState>
    <div v-else class="table-wrap">
      <table class="table folds" role="table">
        <thead role="rowgroup">
          <tr role="row">
            <th role="columnheader" scope="col">Theo dõi</th>
            <th role="columnheader" scope="col">Báo khi</th>
            <th role="columnheader" scope="col">Mức độ</th>
            <th role="columnheader" scope="col">Gửi qua</th>
            <th role="columnheader" scope="col">Bật</th>
            <th role="columnheader" scope="col"><span class="sr-only">Thao tác</span></th>
          </tr>
        </thead>
        <tbody role="rowgroup">
          <tr v-for="r in plan.rules" :key="r.id" role="row" :class="{ 'is-off': !r.on }">
            <td role="cell" class="is-wrap"><span class="is-strong">{{ scopeText(r.scope, items) }}</span></td>
            <td role="cell" class="is-wrap" data-label="Báo khi">
              {{ metricOf(r).label }}
              <span class="cell-sub">{{ ruleText(r) }}</span>
              <RouterLink v-if="over(r)" class="over" :to="{ name: 'health' }"><AppIcon name="alert" :size="13" />Đang vượt ở {{ over(r) }} nơi</RouterLink>
            </td>
            <td role="cell" data-label="Mức độ"><BaseBadge :tone="levelMeta(r.level).tone"><AppIcon :name="levelMeta(r.level).icon" :size="13" />{{ levelMeta(r.level).label }}</BaseBadge></td>
            <td role="cell" data-label="Gửi qua">{{ r.channel ? CHANNELS[r.channel] : channelText(plan.channels) || 'Chưa có nơi nhận' }}</td>
            <td role="cell" data-label="Bật">
              <label class="switch">
                <input type="checkbox" :checked="r.on" :disabled="saving" :aria-label="`Bật ngưỡng ${scopeText(r.scope, items)}, ${metricOf(r).label}`" @change="toggle(r)" />
                <span class="switch-track"><span class="switch-thumb" /></span>
              </label>
            </td>
            <td role="cell" class="is-action">
              <div class="acts">
                <BaseButton size="sm" @click="edit(r)"><template #icon><AppIcon name="edit" :size="13" /></template>Sửa</BaseButton>
                <BaseButton size="sm" @click="remove(r)"><template #icon><AppIcon name="trash" :size="13" /></template>Xóa</BaseButton>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <RuleDialog :open="open" :rule="editing" :scope="add" :items="items" :channels="plan.channels" :saving="saving" @close="close" @save="save" />
  </BaseCard>
</template>

<style scoped>
.is-off td:not(.is-action),
.is-off .cell-sub {
  color: var(--text-3);
}
.acts {
  display: flex;
  justify-content: flex-end;
  gap: 6px;
}
.over {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  margin-top: 3px;
  font-size: var(--fs-xs);
  color: var(--warn);
}
</style>
