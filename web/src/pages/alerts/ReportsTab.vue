<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { ReportKind } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import FormField from '../../components/ui/FormField.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { toast, toastError } from '../../state/toast'
import { channelText, type Plan } from './plan'

// "Báo cáo": a summary of the day or the week, sent by itself, and how it
// would read right now.
const props = defineProps<{ p: Plan }>()
const { plan, saving, change } = props.p

const DAYS = [
  { v: 1, label: 'Thứ Hai' },
  { v: 2, label: 'Thứ Ba' },
  { v: 3, label: 'Thứ Tư' },
  { v: 4, label: 'Thứ Năm' },
  { v: 5, label: 'Thứ Sáu' },
  { v: 6, label: 'Thứ Bảy' },
  { v: 0, label: 'Chủ nhật' },
]
const KEYS = ['daily', 'weekly', 'weekday', 'hour'] as const
const form = reactive({ daily: false, weekly: false, weekday: 1, hour: 8 })
watch(plan, (p) => p && KEYS.forEach((k) => Object.assign(form, { [k]: p[k] })), { immediate: true })
const dirty = computed(() => !!plan.value && KEYS.some((k) => form[k] !== plan.value![k]))
const save = (): Promise<boolean> => change((p) => void Object.assign(p, { ...form }), form.daily || form.weekly ? 'Đã lưu lịch gửi báo cáo' : 'Đã tắt báo cáo')

const kind = ref<ReportKind>('daily')
const text = ref('')
const error = ref('')
const sending = ref(false)
let seq = 0
async function preview(): Promise<void> {
  const mine = ++seq
  text.value = error.value = ''
  try {
    const r = await api.report(kind.value)
    if (mine === seq) text.value = r.text
  } catch (e) {
    if (mine === seq && !isHandled(e)) error.value = errorMessage(e)
  }
}
onMounted(preview)
watch(kind, preview)
async function send(): Promise<void> {
  sending.value = true
  try {
    await api.reportSend(kind.value)
    toast.success(`Đã gửi báo cáo qua ${channelText(plan.value?.channels ?? [])}`)
  } catch (e) {
    toastError(e)
  } finally {
    sending.value = false
  }
}
</script>

<template>
  <div v-if="plan" class="stack">
    <AlertBox v-if="!plan.channels.length" tone="warn">
      Chưa có nơi nhận nên báo cáo chưa gửi được. <RouterLink :to="{ name: 'alerts' }">Bật Telegram hoặc email</RouterLink>
    </AlertBox>
    <BaseCard title="Gửi báo cáo" :subtitle="`Tính theo giờ của VPS (${plan.zone}), bây giờ ở đó là ${plan.clock}`">
      <form class="form" @submit.prevent="save">
        <label class="switch">
          <input v-model="form.daily" type="checkbox" />
          <span class="switch-track"><span class="switch-thumb" /></span>
          <span class="switch-text"><span class="switch-label">Mỗi ngày</span><span class="switch-hint">24 giờ vừa qua, so với hôm trước</span></span>
        </label>
        <label class="switch">
          <input v-model="form.weekly" type="checkbox" />
          <span class="switch-track"><span class="switch-thumb" /></span>
          <span class="switch-text"><span class="switch-label">Mỗi tuần</span><span class="switch-hint">7 ngày vừa qua, so với tuần trước</span></span>
        </label>
        <div v-if="form.daily || form.weekly" class="when">
          <FormField v-slot="f" label="Lúc">
            <select :id="f.id" v-model.number="form.hour" class="input"><option v-for="h in 24" :key="h" :value="h - 1">{{ String(h - 1).padStart(2, '0') }}:00</option></select>
          </FormField>
          <FormField v-if="form.weekly" v-slot="f" label="Báo cáo tuần gửi vào">
            <select :id="f.id" v-model.number="form.weekday" class="input"><option v-for="d in DAYS" :key="d.v" :value="d.v">{{ d.label }}</option></select>
          </FormField>
        </div>
        <div v-if="dirty"><BaseButton type="submit" variant="primary" :loading="saving">Lưu lịch gửi</BaseButton></div>
      </form>
    </BaseCard>

    <BaseCard title="Xem trước" subtitle="Nội dung nếu gửi ngay bây giờ">
      <template #actions>
        <div class="seg" role="group" aria-label="Loại báo cáo">
          <button type="button" class="seg-btn" :aria-pressed="kind === 'daily'" @click="kind = 'daily'">Ngày</button>
          <button type="button" class="seg-btn" :aria-pressed="kind === 'weekly'" @click="kind = 'weekly'">Tuần</button>
        </div>
        <BaseButton size="sm" :loading="sending" :disabled="!plan.channels.length || !text" @click="send">Gửi ngay cho tôi</BaseButton>
      </template>
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <div v-else-if="!text" class="skeleton-stack" aria-hidden="true"><SkeletonBlock v-for="i in 5" :key="i" :width="`${90 - i * 10}%`" /></div>
      <div v-else class="report">{{ text }}</div>
    </BaseCard>
  </div>
</template>

<style scoped>
.form {
  display: grid;
  gap: 14px;
}
.when {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(150px, 200px));
  gap: 14px;
}
.report {
  max-width: 640px;
  padding: 14px 16px;
  border-radius: var(--radius);
  background: var(--surface-2);
  line-height: 1.6;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
