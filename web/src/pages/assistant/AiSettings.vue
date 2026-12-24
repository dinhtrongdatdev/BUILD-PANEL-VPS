<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { AIConf, AIProvider } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import FormField from '../../components/ui/FormField.vue'
import { toast } from '../../state/toast'
import { PROVIDERS } from './areas'

// The provider, the key (never comes back from the server: an empty field
// keeps it), the model, and how much may be used a day.
const props = defineProps<{ conf: AIConf }>()
const emit = defineEmits<{ saved: [c: AIConf] }>()

const form = reactive<AIConf>({ ...props.conf, key: '' })
const error = ref('')
const busy = ref<'' | 'save' | 'models' | 'off'>('')
const models = ref<string[]>([])

const prov = computed(() => PROVIDERS.find((p) => p.id === form.provider)!)
/** the stored key belongs to the provider and address it was typed for */
const keeps = computed(() => props.conf.has_key && form.provider === props.conf.provider && (form.provider !== 'other' || form.base.replace(/\/+$/, '') === props.conf.base))

function choose(id: AIProvider): void {
  if (form.provider === id) return
  form.provider = id
  form.key = ''
  form.model = id === props.conf.provider ? props.conf.model : ''
}
watch(() => [form.provider, form.base], () => (models.value = []))

async function run(what: 'save' | 'models' | 'off', fn: () => Promise<void>): Promise<void> {
  if (busy.value) return
  busy.value = what
  error.value = ''
  try {
    await fn()
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    busy.value = ''
  }
}

const findModels = (): Promise<void> =>
  run('models', async () => {
    models.value = await api.aiModels({ ...form })
    if (!models.value.length) error.value = 'Khóa này chưa dùng được model nào'
  })

const save = (on: boolean): Promise<void> =>
  run(on ? 'save' : 'off', async () => {
    const c = await api.aiSet({ ...form, on })
    Object.assign(form, c, { key: '' })
    toast.success(on ? 'Đã kết nối AI' : 'Đã tắt trợ lý AI')
    emit('saved', c)
  })

const NEVER = [
  'Chạy lệnh Terminal hay câu lệnh SQL',
  'Đổi cài đặt, xóa hay sửa bất cứ gì trên VPS',
  'Đọc file .env và giá trị trong Biến môi trường',
  'Đọc mã nguồn và dữ liệu trong các bảng',
]
</script>

<template>
  <form class="stack" novalidate @submit.prevent="save(true)">
    <BaseCard title="Nhà cung cấp AI" subtitle="Dùng khóa API của bạn, bạn trả tiền thẳng cho nơi cung cấp">
      <div class="prov" role="group" aria-label="Nhà cung cấp">
        <button v-for="p in PROVIDERS" :key="p.id" type="button" :aria-pressed="form.provider === p.id" @click="choose(p.id)">
          <strong>{{ p.label }}</strong>
          <span>{{ p.note }}</span>
        </button>
      </div>
      <div class="fields">
        <FormField v-if="form.provider === 'other'" v-slot="f" label="Địa chỉ API" hint="Phần đứng trước /chat/completions. Ứng dụng chạy ngay trên VPS dùng được http://127.0.0.1:port/v1.">
          <input :id="f.id" v-model="form.base" class="input is-mono" type="url" autocomplete="off" spellcheck="false" placeholder="https://api.example.com/v1" :aria-describedby="f.describedby" />
        </FormField>
        <div>
          <FormField v-slot="f" label="Khóa API" hint="Panel mã hóa khóa khi lưu và không hiện lại.">
            <input
              :id="f.id"
              v-model="form.key"
              class="input is-mono"
              type="password"
              autocomplete="off"
              spellcheck="false"
              :placeholder="keeps ? 'Đã lưu, để trống nếu không đổi' : 'Dán khóa vào đây'"
              :aria-describedby="f.describedby"
            />
          </FormField>
          <p v-if="prov.keys" class="hint">Chưa có khóa? Tạo ở <a :href="prov.keys" target="_blank" rel="noopener noreferrer">{{ prov.host }}</a>.</p>
        </div>
        <FormField v-slot="f" label="Model" hint="Cần model biết dùng công cụ (tool calling). Model lớn phân tích đúng hơn, model nhỏ rẻ và nhanh hơn.">
          <span class="line">
            <input :id="f.id" v-model="form.model" class="input is-mono" list="ai-models" autocomplete="off" spellcheck="false" placeholder="Tên model" :aria-describedby="f.describedby" />
            <BaseButton :loading="busy === 'models'" :disabled="!form.key && !keeps && form.provider !== 'other'" @click="findModels">Tải danh sách</BaseButton>
          </span>
          <datalist id="ai-models"><option v-for="m in models" :key="m" :value="m" /></datalist>
        </FormField>
        <p v-if="models.length" class="hint" role="status">Có {{ models.length }} model. Bấm vào ô Model rồi gõ vài chữ để lọc.</p>
      </div>
    </BaseCard>

    <BaseCard title="Giới hạn mỗi ngày" subtitle="Hết giới hạn thì AI dừng tới hôm sau">
      <div class="two">
        <FormField v-slot="f" label="Số token" hint="Một lần rà soát toàn bộ thường tốn vài chục nghìn token, tùy số website.">
          <input :id="f.id" v-model.number="form.limit" class="input" type="number" inputmode="numeric" min="1000" step="1000" :aria-describedby="f.describedby" />
        </FormField>
        <FormField v-if="form.provider === 'openrouter'" v-slot="f" label="Số tiền (USD)" hint="0 là không giới hạn theo tiền.">
          <input :id="f.id" v-model.number="form.limit_usd" class="input" type="number" inputmode="decimal" min="0" step="0.5" :aria-describedby="f.describedby" />
        </FormField>
      </div>
      <p v-if="form.provider !== 'openrouter'" class="hint">Nơi này không báo giá từng câu cho panel. Muốn chặn theo tiền, hãy đặt thêm hạn mức ở trang của họ.</p>
    </BaseCard>

    <BaseCard title="AI được xem gì">
      <label class="switch">
        <input v-model="form.logs" type="checkbox" />
        <span class="switch-track"><span class="switch-thumb" /></span>
        <span class="switch-text">
          <span class="switch-label">Cho AI đọc nhật ký</span>
          <span class="switch-hint">Nhật ký truy cập, lỗi của website, project và dịch vụ. Tắt đi thì AI khó tìm ra nguyên nhân hơn.</span>
        </span>
      </label>
      <p class="hint">
        Số liệu, tên website, IP khách và nhật ký được gửi tới {{ prov.id === 'other' ? 'địa chỉ API ở trên' : prov.label }}. Trước khi gửi, panel che mật khẩu, khóa, token, cookie, email và số thẻ mà nó nhận ra.
        <template v-if="prov.id === 'openrouter'"> Panel yêu cầu OpenRouter chỉ dùng những nơi không giữ dữ liệu để huấn luyện.</template>
      </p>
      <h3>AI không bao giờ</h3>
      <ul class="never">
        <li v-for="n in NEVER" :key="n"><AppIcon name="ban" :size="16" />{{ n }}</li>
      </ul>
    </BaseCard>

    <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
    <div class="line">
      <BaseButton variant="primary" type="submit" :loading="busy === 'save'">{{ conf.on ? 'Lưu và kiểm tra' : 'Kết nối' }}</BaseButton>
      <BaseButton v-if="conf.on" :loading="busy === 'off'" @click="save(false)">Tắt trợ lý AI</BaseButton>
    </div>
  </form>
</template>

<style scoped>
.prov {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 10px;
}
.prov button {
  display: grid;
  align-content: start;
  gap: 2px;
  padding: 12px 14px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius);
  background: var(--surface);
  text-align: left;
}
.prov button[aria-pressed='true'] {
  border-color: var(--accent);
  background: var(--accent-soft);
  box-shadow: inset 0 0 0 1px var(--accent);
}
.prov span,
.hint {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.fields {
  display: grid;
  gap: 14px;
  max-width: 640px;
  margin-top: 16px;
}
.two {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px;
  max-width: 640px;
}
.line {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.line .input {
  flex: 1 1 220px;
  width: auto;
  min-width: 0;
}
.hint {
  margin-top: 6px;
  max-width: 75ch;
}
h3 {
  margin: 16px 0 8px;
  font-size: var(--fs-md);
  font-weight: 600;
}
.never {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px 20px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.never li {
  display: grid;
  grid-template-columns: 16px minmax(0, 1fr);
  gap: 8px;
}
.never .icon {
  margin-top: 2px;
  color: var(--danger);
}
@container page (max-width: 760px) {
  .prov {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .never,
  .two {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
