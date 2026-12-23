<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { TrafficApi } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { num } from '../../utils/format'
import { rpm } from '../health/traffic'
import { ms } from './apiLevels'

// The numbers of "Ưu tiên" or "Giới hạn" for one API, filled in with values
// that suit what it gets now.
const props = defineProps<{
  site: string
  row: TrafficApi | null
  level: 'first' | 'limit'
  window: number
  others: number
  othersDefault: number
}>()
const emit = defineEmits<{ close: []; done: [] }>()

const perMin = ref('')
const conns = ref('')
const others = ref('')
const errors = ref<Record<string, string>>({})
const error = ref('')
const saving = ref(false)

watch(
  () => props.row,
  (r) => {
    if (!r) return
    errors.value = {}
    error.value = ''
    const old = r.level === 'limit'
    perMin.value = String(old ? r.per_min || '' : 60)
    conns.value = String(old ? r.conns || '' : Math.max(5, Math.ceil(r.at_once * 1.5)))
    others.value = String(props.others || props.othersDefault)
  },
)

const limit = computed(() => props.level === 'limit')

function whole(text: string, max: number, key: string, empty: boolean): number {
  const t = text.trim()
  if (!t && empty) return 0
  if (/^\d+$/.test(t) && Number(t) >= 1 && Number(t) <= max) return Number(t)
  errors.value[key] = `Nhập số từ 1 đến ${num(max)}`
  return 0
}

async function save(): Promise<void> {
  const r = props.row
  if (!r) return
  errors.value = {}
  const body = { name: props.site, path: r.path, level: props.level, per_min: 0, conns: 0, others: 0, cache_sec: r.cache_sec }
  if (limit.value) {
    body.per_min = whole(perMin.value, 600_000, 'perMin', true)
    body.conns = whole(conns.value, 100_000, 'conns', true)
    if (!Object.keys(errors.value).length && !body.per_min && !body.conns) errors.value.perMin = 'Đặt ít nhất một giới hạn'
  } else {
    body.others = whole(others.value, 100_000, 'others', false)
  }
  if (Object.keys(errors.value).length) return
  saving.value = true
  error.value = ''
  try {
    await api.siteApiRule(body)
    emit('done')
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <BaseModal :open="!!row" :title="limit ? 'Giới hạn API' : 'Ưu tiên API'" size="md" :dismissible="!saving" @close="emit('close')">
    <form v-if="row" id="api-rule" class="form" novalidate @submit.prevent="save">
      <p class="path">{{ row.path }}</p>
      <p v-if="row.n" class="now">
        Hiện tại: {{ rpm(row.n, window) }} request/phút, phản hồi {{ ms(row.avg_ms) }}, trung bình
        {{ num(row.at_once, row.at_once < 10 ? 1 : 0) }} request chạy cùng lúc.
      </p>
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <template v-if="limit">
        <FormField v-slot="{ id, describedby, invalid }" label="Mỗi khách (IP), số request mỗi phút" :error="errors.perMin"
          hint="Chặn một người gọi quá nhiều. Khách dùng chung mạng (công ty, 4G) có thể chung một IP. Để trống: không giới hạn.">
          <input :id="id" v-model="perMin" class="input" inputmode="numeric" :aria-describedby="describedby" :aria-invalid="invalid" />
        </FormField>
        <FormField v-slot="{ id, describedby, invalid }" label="Tất cả khách, số request chạy cùng lúc" :error="errors.conns"
          hint="Giữ API nặng không chiếm hết máy chủ. Đặt thấp hơn mức hiện tại thì một phần khách bị từ chối ngay. Để trống: không giới hạn.">
          <input :id="id" v-model="conns" class="input" inputmode="numeric" :aria-describedby="describedby" :aria-invalid="invalid" />
        </FormField>
      </template>
      <template v-else>
        <p class="text">
          Khi website đông, các API khác bị giữ ở mức dưới đây nên API này luôn còn chỗ để chạy. Ảnh, CSS, JS và kết nối
          WebSocket không bị tính.
        </p>
        <FormField v-slot="{ id, describedby, invalid }" label="Phần còn lại, số request chạy cùng lúc" :error="errors.others"
          hint="Dùng chung cho mọi API ưu tiên của website. Đặt quá thấp thì khách của các trang khác bị từ chối.">
          <input :id="id" v-model="others" class="input" inputmode="numeric" :aria-describedby="describedby" :aria-invalid="invalid" />
        </FormField>
      </template>
      <p class="now">Request vượt mức nhận lỗi 429 (thử lại sau), không ai bị cấm IP.</p>
    </form>
    <template #footer>
      <BaseButton :disabled="saving" @click="emit('close')">Hủy</BaseButton>
      <BaseButton type="submit" form="api-rule" variant="primary" :loading="saving">{{ limit ? 'Giới hạn' : 'Ưu tiên' }}</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.form {
  display: grid;
  gap: 12px;
}
.path {
  margin: 0;
  font-family: var(--font-mono);
  font-weight: 600;
  overflow-wrap: anywhere;
}
.text,
.now {
  margin: 0;
}
.now {
  color: var(--text-2);
  font-size: var(--fs-sm);
}
</style>
