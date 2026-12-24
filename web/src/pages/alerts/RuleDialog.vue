<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import type { AlertRule, BoardItem, RuleMetric } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { CHANNELS, METRICS, kindOf, metricOf, ruleTail, scopeText, useSorted } from './plan'

// One threshold: about what, which figure, how much for how long, and how it
// is told. The sentence at the end says what was chosen.
const props = defineProps<{ open: boolean; rule: AlertRule | null; scope: string; items: BoardItem[]; channels: string[]; saving: boolean }>()
const emit = defineEmits<{ close: []; save: [rule: AlertRule] }>()

const MINUTES = [1, 3, 5, 10, 15, 30, 60]
const { sites, projects } = useSorted(() => props.items)
const form = reactive({ scope: 'sites', metric: 'ms' as RuleMetric, value: 2 as number | '', minutes: 5, level: 'warn' as AlertRule['level'], channel: '' as AlertRule['channel'] })
const error = ref('')
const editing = computed(() => !!props.rule)

const metrics = computed(() => METRICS[kindOf(form.scope)])
const metric = computed(() => metrics.value.find((m) => m.id === form.metric) ?? metrics.value[0])

function preset(): void {
  form.metric = metric.value.id
  form.value = metric.value.preset
  form.minutes = metric.value.minutes
}

watch(
  () => props.open,
  (open) => {
    if (!open) return
    error.value = ''
    const r = props.rule
    if (r) {
      Object.assign(form, { scope: r.scope, metric: r.metric, minutes: r.minutes, level: r.level, channel: r.channel, value: r.value / metricOf(r).times })
    } else {
      Object.assign(form, { scope: props.scope || 'sites', level: 'warn', channel: '' })
      form.metric = METRICS[kindOf(form.scope)][0].id
      preset()
    }
  },
  { immediate: true },
)

const rule = computed<AlertRule>(() => ({
  id: props.rule?.id ?? '',
  on: props.rule?.on ?? true,
  metric: metric.value.id,
  scope: form.scope,
  value: Number(form.value) * metric.value.times,
  minutes: form.minutes,
  level: form.level,
  channel: form.channel,
}))
const valid = computed(() => {
  const m = metric.value
  return m.id === 'none' || (form.value !== '' && Number(form.value) >= m.min && Number(form.value) <= m.max)
})

function save(): void {
  error.value = valid.value ? '' : `Nhập một số từ ${metric.value.min} đến ${metric.value.max.toLocaleString('vi-VN')}`
  if (!error.value) emit('save', rule.value)
}
</script>

<template>
  <BaseModal :open="open" :title="editing ? 'Sửa ngưỡng' : 'Thêm ngưỡng'" size="md" :dismissible="!saving" @close="emit('close')">
    <form id="rule-form" class="form" novalidate @submit.prevent="save">
      <FormField v-slot="f" label="Theo dõi ở đâu">
        <select :id="f.id" v-model="form.scope" class="input" @change="metrics.some((m) => m.id === form.metric) ? undefined : preset()">
          <optgroup label="Tất cả">
            <option value="sites">Mọi website</option>
            <option value="projects">Mọi project</option>
            <option value="vps">VPS</option>
          </optgroup>
          <optgroup v-if="sites.length" label="Một website">
            <option v-for="s in sites" :key="s.name" :value="`site:${s.name}`">{{ s.title }}</option>
          </optgroup>
          <optgroup v-if="projects.length" label="Một project">
            <option v-for="p in projects" :key="p.name" :value="`project:${p.name}`">{{ p.name }}</option>
          </optgroup>
        </select>
      </FormField>
      <FormField v-slot="f" label="Báo khi" :hint="metric.hint">
        <select :id="f.id" v-model="form.metric" class="input" :aria-describedby="f.describedby" @change="preset">
          <option v-for="m in metrics" :key="m.id" :value="m.id">{{ m.label }}</option>
        </select>
      </FormField>
      <div class="two">
        <FormField v-if="metric.id !== 'none'" v-slot="f" :label="metric.above" :error="error">
          <span class="with-unit">
            <input :id="f.id" v-model.number="form.value" class="input" type="number" inputmode="decimal" :min="metric.min" :max="metric.max" :step="metric.step" :aria-invalid="f.invalid || undefined" :aria-describedby="f.describedby" />
            <span>{{ metric.unit }}</span>
          </span>
        </FormField>
        <FormField v-if="metric.id !== 'disk'" v-slot="f" label="Liên tục trong">
          <select :id="f.id" v-model.number="form.minutes" class="input">
            <option v-for="m in MINUTES" :key="m" :value="m">{{ m }} phút</option>
          </select>
        </FormField>
      </div>
      <fieldset class="pick">
        <legend class="field-label">Mức độ</legend>
        <label class="check"><input v-model="form.level" type="radio" value="warn" /> Cảnh báo</label>
        <label class="check"><input v-model="form.level" type="radio" value="crit" /> Nghiêm trọng: báo cả trong giờ yên lặng</label>
      </fieldset>
      <FormField v-if="channels.length > 1 || form.channel" v-slot="f" label="Gửi qua">
        <select :id="f.id" v-model="form.channel" class="input">
          <option value="">Mọi nơi nhận đang bật</option>
          <option v-for="(label, c) in CHANNELS" :key="c" :value="c">Chỉ {{ label }}</option>
        </select>
      </FormField>
      <AlertBox v-if="valid"><strong>{{ scopeText(form.scope, items) }}:</strong> {{ ruleTail(rule) }} thì báo.</AlertBox>
    </form>
    <template #footer>
      <BaseButton :disabled="saving" @click="emit('close')">Hủy</BaseButton>
      <BaseButton type="submit" form="rule-form" variant="primary" :loading="saving">{{ editing ? 'Lưu' : 'Thêm ngưỡng' }}</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.form {
  display: grid;
  gap: 14px;
}
.two {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 200px), 1fr));
  gap: 14px;
}
.with-unit {
  display: flex;
  align-items: center;
  gap: 8px;
}
.with-unit .input {
  flex: 0 1 120px;
  min-width: 80px;
}
.with-unit > span {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.pick {
  display: grid;
  gap: 8px;
  margin: 0;
  padding: 0;
  border: 0;
}
.pick legend {
  padding: 0;
  margin-bottom: 6px;
}
</style>
