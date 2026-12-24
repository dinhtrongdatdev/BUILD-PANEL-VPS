<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import type { Maintenance } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import FormField from '../../components/ui/FormField.vue'
import { useNow } from '../../composables/useNow'
import { confirmDialog } from '../../state/confirm'
import { dateTime, duration } from '../../utils/format'
import MaintenanceDialog from './MaintenanceDialog.vue'
import { targetText, type Plan } from './plan'

// "Giờ yên lặng và bảo trì": when the panel keeps quiet.
const props = defineProps<{ p: Plan; add: string }>()
const emit = defineEmits<{ added: [] }>()
const { plan, items, saving, change } = props.p
const tick = useNow(15_000)
// one just set starts at the server's now, which the tick may not have reached
const now = computed(() => Math.max(tick.value, plan.value?.now ?? 0))

const quiet = reactive({ on: false, from: '23:00', to: '06:00' })
watch(plan, (p) => p && Object.assign(quiet, p.quiet), { immediate: true })
const dirty = computed(() => !!plan.value && (['on', 'from', 'to'] as const).some((k) => quiet[k] !== plan.value!.quiet[k]))
const wrong = computed(() => quiet.on && (!quiet.from || !quiet.to || quiet.from === quiet.to))
const saveQuiet = (): Promise<boolean> => change((p) => void (p.quiet = { ...quiet }), quiet.on ? `Từ ${quiet.from} đến ${quiet.to} chỉ báo sự cố nghiêm trọng` : 'Đã tắt giờ yên lặng')

const open = ref(false)
onMounted(() => {
  if (props.add) open.value = true
})
function close(): void {
  open.value = false
  if (props.add) emit('added')
}
async function add(m: Maintenance): Promise<void> {
  if (await change((p) => void p.maintenance.push(m), 'Đã đặt bảo trì')) close()
}
async function end(m: Maintenance): Promise<void> {
  const live = m.from <= now.value
  const ok = await confirmDialog({
    title: live ? 'Kết thúc bảo trì?' : 'Hủy lịch bảo trì?',
    message: live ? 'Panel theo dõi và gửi cảnh báo lại như bình thường ngay bây giờ.' : 'Panel vẫn gửi cảnh báo như bình thường vào khoảng đó.',
    confirmText: live ? 'Kết thúc' : 'Hủy lịch',
    cancelText: 'Để nguyên',
  })
  if (ok) await change((p) => void (p.maintenance = p.maintenance.filter((x) => x.id !== m.id)), live ? 'Đã kết thúc bảo trì' : 'Đã hủy lịch bảo trì')
}
const rows = computed(() => (plan.value?.maintenance ?? []).filter((m) => m.until > now.value).sort((a, b) => a.from - b.from))
const what = (m: Maintenance): string => (m.targets.length ? m.targets.map((t) => targetText(t, items.value)).join(', ') : 'Cả VPS')
</script>

<template>
  <div v-if="plan" class="stack">
    <BaseCard title="Giờ yên lặng" :subtitle="`Tính theo giờ của VPS (${plan.zone}), bây giờ ở đó là ${plan.clock}`">
      <form class="form" @submit.prevent="saveQuiet">
        <label class="switch">
          <input v-model="quiet.on" type="checkbox" />
          <span class="switch-track"><span class="switch-thumb" /></span>
          <span class="switch-text">
            <span class="switch-label">Chỉ báo sự cố nghiêm trọng trong giờ này</span>
            <span class="switch-hint">Cảnh báo thường đợi đến hết giờ yên lặng, lúc đó vẫn còn thì mới gửi.</span>
          </span>
        </label>
        <div v-if="quiet.on" class="hours">
          <FormField v-slot="f" label="Từ"><input :id="f.id" v-model="quiet.from" class="input" type="time" required /></FormField>
          <FormField v-slot="f" label="Đến"><input :id="f.id" v-model="quiet.to" class="input" type="time" required /></FormField>
        </div>
        <div v-if="dirty"><BaseButton type="submit" variant="primary" :loading="saving" :disabled="wrong">Lưu giờ yên lặng</BaseButton></div>
      </form>
    </BaseCard>

    <BaseCard title="Bảo trì" subtitle="Báo trước cho panel khi bạn sắp nâng cấp hoặc sửa chữa, để không bị nhắn tin liên tục" flush>
      <template #actions>
        <BaseButton variant="primary" @click="open = true">
          <template #icon><AppIcon name="plus" :size="14" /></template>
          Đặt bảo trì
        </BaseButton>
      </template>
      <EmptyState v-if="!rows.length" icon="clock" title="Không có gì đang bảo trì">Website vẫn mở bình thường khi bảo trì; muốn hiện trang thông báo cho khách thì tạm dừng website.</EmptyState>
      <div v-else class="table-wrap">
        <table class="table folds" role="table">
          <thead role="rowgroup">
            <tr role="row">
              <th role="columnheader" scope="col">Bảo trì</th>
              <th role="columnheader" scope="col">Tình trạng</th>
              <th role="columnheader" scope="col">Thời gian</th>
              <th role="columnheader" scope="col"><span class="sr-only">Thao tác</span></th>
            </tr>
          </thead>
          <tbody role="rowgroup">
            <tr v-for="m in rows" :key="m.id" role="row">
              <td role="cell" class="is-wrap"><span class="is-strong">{{ what(m) }}</span><span v-if="m.note" class="cell-sub">{{ m.note }}</span></td>
              <td role="cell" data-label="Tình trạng">
                <BaseBadge v-if="m.from <= now" tone="warn"><AppIcon name="clock" :size="13" />Đang bảo trì</BaseBadge>
                <BaseBadge v-else tone="neutral"><AppIcon name="clock" :size="13" />Đã hẹn</BaseBadge>
              </td>
              <td role="cell" data-label="Thời gian">
                {{ dateTime(m.from) }}<span class="cell-sub">đến {{ dateTime(m.until) }}{{ m.from <= now ? `, còn ${duration(m.until - now)}` : '' }}</span>
              </td>
              <td role="cell" class="is-action"><div><BaseButton size="sm" :disabled="saving" @click="end(m)">{{ m.from <= now ? 'Kết thúc' : 'Hủy lịch' }}</BaseButton></div></td>
            </tr>
          </tbody>
        </table>
      </div>
    </BaseCard>
    <MaintenanceDialog :open="open" :target="props.add" :items="items" :saving="saving" @close="close" @save="add" />
  </div>
</template>

<style scoped>
.form {
  display: grid;
  gap: 14px;
}
.hours {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 150px));
  gap: 14px;
}
</style>
