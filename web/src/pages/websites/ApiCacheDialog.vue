<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { SiteApiResp, TrafficApi } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import { CACHE_CHOICES, cacheLabel, ruleOf } from './apiLevels'

// How long the answer of one API is kept and given to the next visitors.
const props = defineProps<{ site: string; row: TrafficApi | null; others: number }>()
const emit = defineEmits<{ close: []; done: [] }>()

const sec = ref(0)
const saving = ref(false)
const error = ref('')
const result = ref<SiteApiResp | null>(null)

watch(
  () => props.row,
  (r) => {
    if (!r) return
    sec.value = r.cache_sec || 5
    error.value = ''
    result.value = null
  },
)

const choices = computed(() =>
  CACHE_CHOICES.includes(sec.value) ? CACHE_CHOICES : [...CACHE_CHOICES, sec.value].sort((a, b) => a - b),
)

async function save(to: number): Promise<void> {
  const r = props.row
  if (!r || saving.value) return
  saving.value = true
  error.value = ''
  result.value = null
  try {
    const out = await api.siteApiRule({ ...ruleOf(props.site, r, props.others), cache_sec: to })
    emit('done')
    if (to && out.kept) result.value = out
    else emit('close')
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <BaseModal :open="!!row" title="Đệm kết quả API" size="md" :dismissible="!saving" @close="emit('close')">
    <div v-if="row" class="form">
      <p class="path">{{ row.path }}</p>
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <template v-if="result">
        <AlertBox v-if="result.kept === 'yes'" tone="ok">
          Đã bật và đang hoạt động: panel vừa gọi thử, lần sau nhận ngay kết quả đã giữ lại mà không cần tới app.
        </AlertBox>
        <AlertBox v-else tone="warn">
          Đã bật, nhưng kết quả chưa được giữ lại: {{ result.why }}. Website vẫn chạy bình thường, chỉ là chưa nhanh hơn. Sửa
          phía app rồi mở lại đây bấm Lưu để thử lại.
        </AlertBox>
      </template>
      <template v-else>
        <p class="text">
          Kết quả của API được giữ lại vài giây và trả ngay cho những khách gọi sau. Trong 5 giây có 1.000 lượt gọi thì app chỉ
          phải xử lý 1 lượt.
        </p>
        <fieldset class="choices" :disabled="saving">
          <legend>Giữ kết quả trong</legend>
          <label v-for="c in choices" :key="c" class="choice" :class="{ 'is-on': sec === c }">
            <input v-model="sec" type="radio" name="cache-sec" :value="c" />
            {{ cacheLabel(c) }}
          </label>
        </fieldset>
        <AlertBox tone="warn">
          Chỉ bật cho API trả kết quả giống nhau cho mọi người: danh sách sản phẩm, bài viết, cấu hình. Không bật cho giỏ hàng,
          tài khoản, đơn hàng.
        </AlertBox>
        <p class="now">
          Để tránh lẫn dữ liệu, khách đã đăng nhập (có cookie hoặc token), lệnh gửi dữ liệu (POST, PUT, DELETE) và câu trả lời
          lỗi luôn đi thẳng tới app.
        </p>
      </template>
    </div>
    <template #footer>
      <template v-if="result">
        <BaseButton variant="primary" @click="emit('close')">Xong</BaseButton>
      </template>
      <template v-else>
        <BaseButton v-if="row?.cache_sec" class="off" :disabled="saving" @click="save(0)">Tắt đệm</BaseButton>
        <BaseButton :disabled="saving" @click="emit('close')">Hủy</BaseButton>
        <BaseButton variant="primary" :loading="saving" @click="save(sec)">{{ row?.cache_sec ? 'Lưu' : 'Bật đệm' }}</BaseButton>
      </template>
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
.choices {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin: 0;
  padding: 0;
  border: 0;
}
.choices legend {
  margin-bottom: 6px;
  padding: 0;
  font-weight: 500;
}
.choice {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-height: 36px;
  padding: 0 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  cursor: pointer;
}
.choice.is-on {
  border-color: var(--accent);
  background: var(--accent-soft);
}
.off {
  margin-right: auto;
}
</style>
