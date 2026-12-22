<script setup lang="ts">
import { ref } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Site } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import { toast } from '../../state/toast'
import RateLimitFields from './RateLimitFields.vue'
import { fromForm, rateText, toForm } from './rateLimit'

// "Giới hạn tốc độ" of a website: how fast one address may send, and banning
// the addresses that keep going over it.
const props = defineProps<{ site: Site }>()
const emit = defineEmits<{ changed: [] }>()

const editing = ref(false)
const form = ref(toForm(props.site.rate_limit))
const errors = ref<Record<string, string>>({})
const saving = ref(false)
const error = ref('')

function edit(): void {
  form.value = toForm(props.site.rate_limit)
  errors.value = {}
  error.value = ''
  editing.value = true
}

async function save(): Promise<void> {
  const { rule, errors: e } = fromForm(form.value)
  errors.value = e
  if (!rule) return
  saving.value = true
  error.value = ''
  try {
    const r = await api.sitesRateLimit([props.site.name], rule)
    if (r.skipped) toast.success('Đã lưu, nhưng website dùng file nginx tự viết: giới hạn chỉ có tác dụng khi về lại cấu hình của panel')
    else toast.success(rule.rate ? 'Đã đặt giới hạn tốc độ' : 'Đã tắt giới hạn tốc độ')
    editing.value = false
    emit('changed')
  } catch (err) {
    if (!isHandled(err)) error.value = errorMessage(err)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <BaseCard title="Giới hạn tốc độ" subtitle="Chống một IP gửi dồn dập làm quá tải website">
    <template v-if="!editing" #actions>
      <BaseButton size="sm" @click="edit">{{ site.rate_limit.rate ? 'Sửa' : 'Bật' }}</BaseButton>
    </template>
    <template v-if="!editing">
      <p class="now" :class="{ off: !site.rate_limit.rate }">{{ rateText(site.rate_limit) }}</p>
      <p class="muted">
        Xem IP nào đang gửi nhiều nhất ở
        <RouterLink :to="{ name: 'health-traffic', query: { site: site.name } }">Giám sát → Lưu lượng</RouterLink>.
      </p>
    </template>
    <form v-else class="form" novalidate @submit.prevent="save">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <RateLimitFields v-model="form" :errors="errors" />
      <div class="foot">
        <BaseButton :disabled="saving" @click="editing = false">Hủy</BaseButton>
        <BaseButton type="submit" variant="primary" :loading="saving">Lưu</BaseButton>
      </div>
    </form>
  </BaseCard>
</template>

<style scoped>
.now {
  margin: 0 0 6px;
  font-weight: 600;
}
.now.off {
  color: var(--text-2);
  font-weight: 400;
}
.muted {
  margin: 0;
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.form {
  display: grid;
  gap: 12px;
}
.foot {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>
