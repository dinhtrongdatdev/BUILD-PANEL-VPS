<script setup lang="ts">
import { onBeforeUnmount, ref, shallowRef, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { ScheduleSpec, TaskPreview } from '../../api/types'
import FormField from '../../components/ui/FormField.vue'
import { HOUR_STEPS, MINUTE_STEPS, WEEKDAYS } from './shared'

// When a task runs. The parent owns `schedule` (edited in place); the server
// checks every change and answers with the schedule in words and the next
// run times, so what is shown is exactly what the core will do.
const props = defineProps<{ schedule: ScheduleSpec }>()
const emit = defineEmits<{ valid: [ok: boolean] }>()

const ids = useId()
const preview = shallowRef<TaskPreview | null>(null)
const error = ref('')
let timer: ReturnType<typeof setTimeout> | undefined
let ctl: AbortController | null = null

const TYPES: { value: ScheduleSpec['type']; label: string }[] = [
  { value: 'minutes', label: 'Mỗi N phút' },
  { value: 'hourly', label: 'Mỗi N giờ' },
  { value: 'daily', label: 'Hằng ngày' },
  { value: 'weekly', label: 'Hằng tuần' },
  { value: 'monthly', label: 'Hằng tháng' },
  { value: 'cron', label: 'Biểu thức cron' },
]

// Keep `every` meaningful for the type that was just picked.
watch(
  () => props.schedule.type,
  (t) => {
    const s = props.schedule
    if (t === 'minutes' && !MINUTE_STEPS.includes(s.every)) s.every = 5
    if (t === 'hourly' && !HOUR_STEPS.includes(s.every)) s.every = 1
    if (t === 'weekly' && s.weekdays.length === 0) s.weekdays = [1]
  },
)

async function check(): Promise<void> {
  ctl?.abort()
  const mine = (ctl = new AbortController())
  try {
    const p = await api.taskPreview({ ...props.schedule, weekdays: [...props.schedule.weekdays] }, { signal: mine.signal })
    if (mine.signal.aborted) return
    preview.value = p
    error.value = ''
    emit('valid', true)
  } catch (e) {
    if (mine.signal.aborted || isHandled(e)) return
    preview.value = null
    error.value = errorMessage(e)
    emit('valid', false)
  }
}

watch(
  () => JSON.stringify(props.schedule),
  () => {
    clearTimeout(timer)
    timer = setTimeout(() => void check(), 300)
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  clearTimeout(timer)
  ctl?.abort()
})

function toggleDay(d: number): void {
  const s = props.schedule
  s.weekdays = s.weekdays.includes(d) ? s.weekdays.filter((x) => x !== d) : [...s.weekdays, d]
}

const hours = Array.from({ length: 24 }, (_, i) => i)
const minutes = Array.from({ length: 60 }, (_, i) => i)
const days = Array.from({ length: 28 }, (_, i) => i + 1)
const p2 = (n: number): string => String(n).padStart(2, '0')
</script>

<template>
  <div class="sched">
    <div class="sched-row">
      <FormField v-slot="f" label="Lặp lại">
        <select :id="f.id" v-model="schedule.type" class="input">
          <option v-for="t in TYPES" :key="t.value" :value="t.value">{{ t.label }}</option>
        </select>
      </FormField>

      <FormField v-if="schedule.type === 'minutes'" v-slot="f" label="Cách nhau">
        <select :id="f.id" v-model.number="schedule.every" class="input">
          <option v-for="n in MINUTE_STEPS" :key="n" :value="n">{{ n }} phút</option>
        </select>
      </FormField>

      <div v-else-if="schedule.type === 'hourly'" class="pair">
        <FormField v-slot="f" label="Cách nhau">
          <select :id="f.id" v-model.number="schedule.every" class="input">
            <option v-for="n in HOUR_STEPS" :key="n" :value="n">{{ n }} giờ</option>
          </select>
        </FormField>
        <FormField v-slot="f" label="Vào phút">
          <select :id="f.id" v-model.number="schedule.minute" class="input">
            <option v-for="m in minutes" :key="m" :value="m">:{{ p2(m) }}</option>
          </select>
        </FormField>
      </div>

      <div v-else-if="schedule.type !== 'cron'" class="pair">
        <FormField v-slot="f" label="Giờ">
          <select :id="f.id" v-model.number="schedule.hour" class="input">
            <option v-for="h in hours" :key="h" :value="h">{{ p2(h) }}</option>
          </select>
        </FormField>
        <FormField v-slot="f" label="Phút">
          <select :id="f.id" v-model.number="schedule.minute" class="input">
            <option v-for="m in minutes" :key="m" :value="m">{{ p2(m) }}</option>
          </select>
        </FormField>
      </div>
    </div>

    <div v-if="schedule.type === 'weekly'" class="field">
      <span :id="`${ids}-days`" class="field-label">Vào các ngày</span>
      <div class="days" role="group" :aria-labelledby="`${ids}-days`">
        <button
          v-for="d in WEEKDAYS"
          :key="d.value"
          type="button"
          class="day"
          :class="{ 'is-on': schedule.weekdays.includes(d.value) }"
          :aria-pressed="schedule.weekdays.includes(d.value)"
          @click="toggleDay(d.value)"
        >
          {{ d.label }}
        </button>
      </div>
    </div>

    <FormField v-if="schedule.type === 'monthly'" v-slot="f" label="Vào ngày">
      <select :id="f.id" v-model.number="schedule.day" class="input">
        <option v-for="d in days" :key="d" :value="d">Ngày {{ d }}</option>
        <option :value="0">Ngày cuối tháng</option>
      </select>
    </FormField>

    <FormField
      v-if="schedule.type === 'cron'"
      v-slot="f"
      label="Biểu thức cron"
      hint="5 trường: phút giờ ngày tháng thứ (0 hoặc 7 là Chủ nhật). Ví dụ: */10 * * * * (mỗi 10 phút), 30 2 * * 1-5 (02:30 các ngày thường)."
    >
      <input
        :id="f.id"
        v-model.trim="schedule.expr"
        class="input is-mono"
        type="text"
        placeholder="0 3 * * *"
        autocomplete="off"
        autocapitalize="none"
        spellcheck="false"
        :aria-invalid="!!error || undefined"
        :aria-describedby="f.describedby"
      />
    </FormField>

    <div class="preview" role="status" aria-live="polite">
      <p v-if="error" class="preview-error">{{ error }}</p>
      <template v-else-if="preview">
        <p class="preview-say">{{ preview.describe }}</p>
        <p class="preview-next">
          Các lần chạy tới: <span v-for="(n, i) in preview.next.slice(0, 3)" :key="n">{{ i ? ' · ' : '' }}{{ n }}</span>
        </p>
        <p class="preview-tz">Theo giờ máy chủ: {{ preview.timezone }}</p>
      </template>
      <p v-else class="preview-next">Đang kiểm tra lịch…</p>
    </div>
  </div>
</template>

<style scoped>
.sched {
  display: grid;
  gap: 12px;
  container-type: inline-size;
}
.sched-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1.4fr);
  gap: 12px;
  align-items: start;
}
.pair {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}
@container (max-width: 420px) {
  .sched-row {
    grid-template-columns: minmax(0, 1fr);
  }
}
.is-mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.days {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.day {
  min-width: 44px;
  padding: 6px 10px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius);
  background: var(--surface);
  color: var(--text-2);
  font: inherit;
  font-size: var(--fs-sm);
  cursor: pointer;
}
.day:hover {
  border-color: var(--text-3);
}
.day.is-on {
  border-color: var(--accent);
  background: var(--accent-soft);
  color: var(--accent);
  font-weight: 600;
}
.day:focus-visible {
  outline: 2px solid var(--focus);
  outline-offset: 2px;
}
.preview {
  display: grid;
  gap: 2px;
  padding: 10px 12px;
  border-radius: var(--radius);
  background: var(--surface-2);
  font-size: var(--fs-sm);
}
.preview-say {
  font-weight: 600;
  color: var(--text);
}
.preview-next,
.preview-tz {
  color: var(--text-2);
}
.preview-tz {
  font-size: var(--fs-xs);
}
.preview-error {
  color: var(--danger);
}
</style>
