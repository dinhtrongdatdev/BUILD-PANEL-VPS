<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import type { BoardItem, Maintenance } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { dateTime, num } from '../../utils/format'
import { found } from '../../utils/search'
import { useSorted } from './plan'

// "Đặt bảo trì": what is worked on, from when and for how long. Meanwhile
// nothing about it is sent and it does not count as down.
const props = defineProps<{ open: boolean; target: string; items: BoardItem[]; saving: boolean }>()
const emit = defineEmits<{ close: []; save: [m: Maintenance] }>()

const LONG = [
  { v: 30, label: '30 phút' },
  { v: 60, label: '1 giờ' },
  { v: 120, label: '2 giờ' },
  { v: 240, label: '4 giờ' },
  { v: 480, label: '8 giờ' },
  { v: 1440, label: '1 ngày' },
  { v: 4320, label: '3 ngày' },
  { v: 10080, label: '7 ngày' },
]
const { sites, projects } = useSorted(() => props.items)
const form = reactive({ all: false, targets: [] as string[], later: false, from: '', minutes: 60, note: '' })
const query = ref('')
const error = ref('')

const p2 = (n: number): string => String(n).padStart(2, '0')
function local(d: Date): string {
  return `${d.getFullYear()}-${p2(d.getMonth() + 1)}-${p2(d.getDate())}T${p2(d.getHours())}:${p2(d.getMinutes())}`
}
watch(
  () => props.open,
  (open) => {
    if (!open) return
    error.value = query.value = ''
    Object.assign(form, { all: false, targets: props.target ? [props.target] : [], later: false, from: local(new Date(Date.now() + 3600_000)), minutes: 60, note: '' })
  },
  { immediate: true },
)
const list = computed(() =>
  [
    ...projects.value.map((p) => ({ id: `project:${p.name}`, label: `Project ${p.name}`, sub: p.domains.length ? `gồm ${p.domains.join(', ')}` : '' })),
    ...sites.value.map((s) => ({ id: `site:${s.name}`, label: s.title, sub: s.project ? `project ${s.project}` : '' })),
  ].filter((x) => !query.value.trim() || found(`${x.label} ${x.sub}`, query.value.trim())),
)
const from = computed(() => (form.later ? Math.floor(new Date(form.from).getTime() / 1000) : Math.floor(Date.now() / 1000)))
const until = computed(() => from.value + form.minutes * 60)

function save(): void {
  error.value = !form.all && !form.targets.length ? 'Chọn ít nhất một website hoặc project, hoặc cả VPS' : form.later && !Number.isFinite(from.value) ? 'Chọn giờ bắt đầu' : until.value * 1000 <= Date.now() ? 'Khoảng thời gian này đã qua' : ''
  if (error.value) return
  emit('save', { id: '', targets: form.all ? [] : form.targets, from: form.later ? from.value : 0, until: until.value, note: form.note.trim() })
}
</script>

<template>
  <BaseModal :open="open" title="Đặt bảo trì" size="md" :dismissible="!saving" @close="emit('close')">
    <form id="maint-form" class="form" novalidate @submit.prevent="save">
      <p class="modal-text">Trong lúc bảo trì panel không gửi cảnh báo về phần đã chọn và không tính là gián đoạn. Hết giờ mà vẫn còn lỗi thì panel báo ngay. Website vẫn mở bình thường.</p>
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <fieldset class="pick">
        <legend class="field-label">Bảo trì gì</legend>
        <label class="check"><input v-model="form.all" type="radio" :value="true" /> Cả VPS, mọi website và project</label>
        <label class="check"><input v-model="form.all" type="radio" :value="false" /> Chỉ những mục chọn dưới đây{{ form.targets.length ? ` (${num(form.targets.length)})` : '' }}</label>
        <div v-if="!form.all" class="targets">
          <input v-if="list.length > 8 || query" v-model="query" class="input" type="search" aria-label="Tìm website, project" placeholder="Tìm website, project…" />
          <div class="list">
            <label v-for="x in list" :key="x.id" class="check">
              <input v-model="form.targets" type="checkbox" :value="x.id" />
              <span>{{ x.label }} <span v-if="x.sub" class="muted">{{ x.sub }}</span></span>
            </label>
            <p v-if="!list.length" class="muted">Không có mục nào khớp.</p>
          </div>
        </div>
      </fieldset>
      <fieldset class="pick">
        <legend class="field-label">Bắt đầu</legend>
        <label class="check"><input v-model="form.later" type="radio" :value="false" /> Ngay bây giờ</label>
        <label class="check"><input v-model="form.later" type="radio" :value="true" /> Hẹn giờ</label>
        <input v-if="form.later" v-model="form.from" class="input when" type="datetime-local" aria-label="Giờ bắt đầu" />
      </fieldset>
      <FormField v-slot="f" label="Kéo dài" :hint="Number.isFinite(until) ? `Đến ${dateTime(until)}` : ''">
        <select :id="f.id" v-model.number="form.minutes" class="input when" :aria-describedby="f.describedby">
          <option v-for="l in LONG" :key="l.v" :value="l.v">{{ l.label }}</option>
        </select>
      </FormField>
      <FormField v-slot="f" label="Ghi chú (không bắt buộc)">
        <input :id="f.id" v-model="form.note" class="input" maxlength="200" placeholder="Ví dụ: nâng cấp phiên bản mới" />
      </FormField>
    </form>
    <template #footer>
      <BaseButton :disabled="saving" @click="emit('close')">Hủy</BaseButton>
      <BaseButton type="submit" form="maint-form" variant="primary" :loading="saving">Đặt bảo trì</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.form {
  display: grid;
  gap: 16px;
}
.pick {
  display: grid;
  gap: 8px;
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}
.pick legend {
  padding: 0;
  margin-bottom: 6px;
}
.targets {
  display: grid;
  gap: 8px;
}
.list {
  display: grid;
  gap: 8px;
  max-height: 200px;
  padding: 10px 12px;
  overflow: auto;
  border: 1px solid var(--border);
  border-radius: var(--radius);
}
.list .check {
  align-items: flex-start;
  font-weight: 400;
  overflow-wrap: anywhere;
}
.list .check input {
  flex: none;
  margin-top: 2px;
}
.muted {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.when {
  max-width: 260px;
}
</style>
