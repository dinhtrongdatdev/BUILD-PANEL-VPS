<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { TrafficSite } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import { toast } from '../../state/toast'
import { num } from '../../utils/format'
import RateLimitFields from '../websites/RateLimitFields.vue'
import { fromForm, RATE_DEFAULT, toForm } from '../websites/rateLimit'

// One rate limit for many websites at once (all by default), in one checked
// change of nginx.
const props = defineProps<{ open: boolean; sites: TrafficSite[]; preselect?: string[] }>()
const emit = defineEmits<{ close: []; done: [] }>()

const picked = ref<string[]>([])
const form = ref(toForm(RATE_DEFAULT))
const errors = ref<Record<string, string>>({})
const error = ref('')
const saving = ref(false)

watch(
  () => props.open,
  (o) => {
    if (!o) return
    picked.value = props.preselect?.length ? [...props.preselect] : props.sites.map((s) => s.name)
    form.value = toForm(RATE_DEFAULT)
    errors.value = {}
    error.value = ''
  },
)

const all = computed(() => picked.value.length === props.sites.length)
function toggleAll(): void {
  picked.value = all.value ? [] : props.sites.map((s) => s.name)
}

async function apply(): Promise<void> {
  const { rule, errors: e } = fromForm(form.value)
  errors.value = e
  if (!rule) return
  if (!picked.value.length) {
    error.value = 'Chọn ít nhất một website.'
    return
  }
  saving.value = true
  error.value = ''
  try {
    const r = await api.sitesRateLimit(picked.value, rule)
    toast.success(`Đã áp dụng cho ${num(r.done)} website${r.skipped ? ` (${num(r.skipped)} dùng file nginx tự viết chưa có tác dụng)` : ''}`)
    emit('done')
  } catch (err) {
    if (!isHandled(err)) error.value = errorMessage(err)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <BaseModal :open="open" title="Giới hạn tốc độ cho nhiều website" size="lg" :dismissible="!saving" @close="emit('close')">
    <form class="form" novalidate @submit.prevent="apply">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <RateLimitFields v-model="form" :errors="errors" />

      <fieldset class="sites">
        <legend class="field-label">
          Áp dụng cho {{ num(picked.length) }}/{{ num(sites.length) }} website
          <button type="button" class="link" @click="toggleAll">{{ all ? 'Bỏ chọn tất cả' : 'Chọn tất cả' }}</button>
        </legend>
        <div class="list">
          <label v-for="s in sites" :key="s.name" class="site">
            <input v-model="picked" type="checkbox" :value="s.name" />
            <span>{{ s.domain || s.name }}</span>
            <span class="muted">{{ s.rate ? `đang ${num(s.rate)}/giây` : '' }}</span>
          </label>
        </div>
        <p class="muted small">Luật mới thay luật cũ của các website đã chọn.</p>
      </fieldset>

      <div class="foot">
        <BaseButton :disabled="saving" @click="emit('close')">Hủy</BaseButton>
        <BaseButton type="submit" variant="primary" :loading="saving">Áp dụng</BaseButton>
      </div>
    </form>
  </BaseModal>
</template>

<style scoped>
.form {
  display: grid;
  gap: 14px;
}
.sites {
  border: 0;
  margin: 0;
  padding: 0;
  min-width: 0;
}
.sites legend {
  display: flex;
  gap: 10px;
  align-items: baseline;
}
.list {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(240px, 1fr));
  gap: 4px 12px;
  max-height: 220px;
  overflow: auto;
  margin-top: 6px;
  padding: 8px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
}
.site {
  display: flex;
  gap: 6px;
  align-items: center;
  font-size: var(--fs-sm);
  min-width: 0;
}
.site span:nth-child(2) {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.muted {
  color: var(--text-2);
  font-size: var(--fs-xs);
}
.small {
  margin: 4px 0 0;
}
.foot {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>
