<script setup lang="ts">
import { useId } from 'vue'
import FormField from '../../components/ui/FormField.vue'
import { RATE_PRESETS, toForm, type RateForm } from './rateLimit'

// The fields of a rate limit, shared by a website's card and the dialog that
// sets one rule on many websites.
const f = defineModel<RateForm>({ required: true })
defineProps<{ errors: Record<string, string> }>()
const ids = { presets: useId() }

function preset(i: number): void {
  f.value = toForm(RATE_PRESETS[i].rule)
}
</script>

<template>
  <div class="rl">
    <label class="check">
      <input v-model="f.on" type="checkbox" />
      <span>
        Giới hạn số request mỗi IP
        <span class="check-hint">IP gửi nhanh hơn mức này nhận lỗi 429 thay vì trang web; khách bình thường không bị ảnh hưởng.</span>
      </span>
    </label>

    <template v-if="f.on">
      <div>
        <span :id="ids.presets" class="field-label">Mẫu</span>
        <div class="chips" role="group" :aria-labelledby="ids.presets">
          <button v-for="(p, i) in RATE_PRESETS" :key="p.label" type="button" class="chip" :title="p.hint" @click="preset(i)">
            {{ p.label }}
          </button>
        </div>
      </div>
      <div class="grid2">
        <FormField v-slot="{ id, describedby, invalid }" label="Request mỗi giây" :error="errors.rate"
          hint="Mức đều đặn một IP được gửi.">
          <input :id="id" v-model="f.rate" class="input" inputmode="numeric" :aria-describedby="describedby" :aria-invalid="invalid" />
        </FormField>
        <FormField v-slot="{ id, describedby, invalid }" label="Cho vượt cùng lúc" :error="errors.burst"
          hint="Một lần mở trang tải cả ảnh, CSS, JS: nên từ 50 trở lên.">
          <input :id="id" v-model="f.burst" class="input" inputmode="numeric" :aria-describedby="describedby" :aria-invalid="invalid" />
        </FormField>
      </div>

      <label class="check">
        <input v-model="f.ban" type="checkbox" />
        <span>
          Tự chặn IP bị từ chối liên tục
          <span class="check-hint">Chặn mọi cổng của VPS, lần sau tái phạm chặn lâu hơn. Chặn được cả IP đi qua Cloudflare. Không chặn IP của quản trị viên (đã đăng nhập panel trong 30 ngày), Google, Bing và danh sách không bao giờ chặn. Gỡ chặn ở Bảo mật.</span>
        </span>
      </label>
      <div v-if="f.ban" class="grid2">
        <FormField v-slot="{ id, describedby, invalid }" label="Chặn sau số lần bị từ chối trong 1 phút" :error="errors.banAfter">
          <input :id="id" v-model="f.banAfter" class="input" inputmode="numeric" :aria-describedby="describedby" :aria-invalid="invalid" />
        </FormField>
        <FormField v-slot="{ id, describedby, invalid }" label="Chặn trong (giờ)" :error="errors.banHours">
          <input :id="id" v-model="f.banHours" class="input" inputmode="numeric" :aria-describedby="describedby" :aria-invalid="invalid" />
        </FormField>
      </div>
    </template>
  </div>
</template>

<style scoped>
.rl {
  display: grid;
  gap: 12px;
}
.grid2 {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 220px), 1fr));
  gap: 12px;
}
.check {
  display: flex;
  gap: 8px;
  align-items: flex-start;
  font-size: var(--fs-sm);
}
.check input {
  margin-top: 3px;
}
.check-hint {
  display: block;
  color: var(--text-2);
  font-size: var(--fs-xs);
}
.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 4px;
}
.chip {
  padding: 3px 10px;
  border: 1px solid var(--border-strong);
  border-radius: 999px;
  background: var(--surface);
  color: var(--text-2);
  font-size: var(--fs-xs);
  cursor: pointer;
}
.chip:hover {
  border-color: var(--accent);
  color: var(--accent);
}
</style>
