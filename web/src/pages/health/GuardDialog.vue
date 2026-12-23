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

// What websites do by themselves when they are attacked, for many at once.
const props = defineProps<{ open: boolean; sites: TrafficSite[]; preselect?: string[] }>()
const emit = defineEmits<{ close: []; done: [] }>()

const picked = ref<string[]>([])
const auto = ref(true)
const attack = ref(false)
const error = ref('')
const saving = ref(false)

watch(
  () => props.open,
  (o) => {
    if (!o) return
    picked.value = props.preselect?.length ? [...props.preselect] : props.sites.map((s) => s.name)
    const one = props.preselect?.length === 1 ? props.sites.find((s) => s.name === props.preselect?.[0]) : undefined
    auto.value = one ? one.auto : true
    attack.value = one ? one.attack : false
    error.value = ''
  },
)

const all = computed(() => picked.value.length === props.sites.length)
function toggleAll(): void {
  picked.value = all.value ? [] : props.sites.map((s) => s.name)
}
const chosen = computed(() => props.sites.filter((s) => picked.value.includes(s.name)))
const young = computed(() => chosen.value.filter((s) => s.learned < 24).length)
const noCF = computed(() => chosen.value.filter((s) => !s.cloudflare).length)
const now = (s: TrafficSite): string => [s.auto ? 'tự chặn' : 'chỉ báo', ...(s.attack ? ['Under Attack'] : [])].join(', ')

async function apply(): Promise<void> {
  if (!picked.value.length) {
    error.value = 'Chọn ít nhất một website.'
    return
  }
  saving.value = true
  error.value = ''
  try {
    await api.trafficGuard(picked.value, auto.value, attack.value)
    toast.success(`Đã áp dụng cho ${num(picked.value.length)} website`)
    emit('done')
  } catch (err) {
    if (!isHandled(err)) error.value = errorMessage(err)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <BaseModal :open="open" title="Khi website bị tấn công" size="lg" :dismissible="!saving" @close="emit('close')">
    <form class="form" novalidate @submit.prevent="apply">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <div class="opts" role="radiogroup" aria-label="Với IP nghi tấn công">
        <label class="opt" :class="{ on: !auto }">
          <input v-model="auto" type="radio" name="guard-auto" :value="false" />
          <span><strong>Chỉ báo</strong><span class="hint">Hiện trong danh sách, bạn tự bấm Chặn.</span></span>
        </label>
        <label class="opt" :class="{ on: auto }">
          <input v-model="auto" type="radio" name="guard-auto" :value="true" />
          <span>
            <strong>Tự chặn</strong>
            <span class="hint">
              Chặn khi dấu hiệu rõ: dồn vào một đường dẫn, bị trả lỗi 4xx nhiều, hoặc gửi gấp 5 lần ngưỡng. Lần đầu 1 giờ, tái
              phạm 6 giờ, 1 ngày, 7 ngày. Báo qua Telegram hoặc email nếu đã bật cảnh báo.
            </span>
          </span>
        </label>
      </div>
      <label class="opt" :class="{ on: attack }">
        <input v-model="attack" type="checkbox" />
        <span>
          <strong>Tự bật Under Attack của Cloudflare</strong>
          <span class="hint">
            Dùng khi bị tấn công từ quá nhiều IP. Khi cả website vượt ngưỡng 3 phút liền, Cloudflare kiểm tra mọi khách khoảng 5
            giây trước khi vào, rồi tự tắt sau 30 phút yên ổn. App di động và API gọi vào cùng tên miền có thể bị lỗi trong lúc đó.
          </span>
        </span>
      </label>
      <AlertBox v-if="attack && noCF" tone="warn">
        {{ num(noCF) }} website đã chọn chưa có token Cloudflare quản lý tên miền, nên Under Attack chưa có tác dụng ở đó.
      </AlertBox>
      <AlertBox v-if="(auto || attack) && young" tone="info">
        {{ num(young) }} website còn đang học mức bình thường: đủ 24 giờ có số liệu mới bắt đầu tự xử lý.
      </AlertBox>

      <fieldset class="sites">
        <legend class="field-label">
          Áp dụng cho {{ num(picked.length) }}/{{ num(sites.length) }} website
          <button type="button" class="link" @click="toggleAll">{{ all ? 'Bỏ chọn tất cả' : 'Chọn tất cả' }}</button>
        </legend>
        <div class="list">
          <label v-for="s in sites" :key="s.name" class="site">
            <input v-model="picked" type="checkbox" :value="s.name" />
            <span>{{ s.domain || s.name }}</span>
            <span class="muted">{{ now(s) }}</span>
          </label>
        </div>
      </fieldset>

      <div class="foot">
        <BaseButton :disabled="saving" @click="emit('close')">Hủy</BaseButton>
        <BaseButton type="submit" variant="primary" :loading="saving">Áp dụng</BaseButton>
      </div>
    </form>
  </BaseModal>
</template>

<style scoped>
.form,
.opts {
  display: grid;
  gap: 12px;
}
.opts {
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
}
.opt {
  display: flex;
  gap: 10px;
  align-items: flex-start;
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  cursor: pointer;
}
.opt.on {
  border-color: var(--accent);
}
.opt input {
  margin-top: 3px;
}
.hint {
  display: block;
  margin-top: 2px;
  color: var(--text-2);
  font-size: var(--fs-sm);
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
  max-height: 200px;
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
.foot {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>
