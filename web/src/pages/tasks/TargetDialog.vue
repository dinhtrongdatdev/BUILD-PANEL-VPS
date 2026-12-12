<script setup lang="ts">
import { computed, reactive, ref, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { BackupTarget } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'

// Add or change an S3 bucket (or a compatible service). The secret key is
// never sent back: left empty, the stored one is kept.
const props = defineProps<{ open: boolean; target: BackupTarget | null }>()
const emit = defineEmits<{ close: []; saved: [target: BackupTarget] }>()

const formId = useId()

function blank(): BackupTarget {
  return {
    id: 0,
    name: '',
    kind: 's3',
    endpoint: '',
    region: '',
    bucket: '',
    prefix: '',
    access_key: '',
    secret_key: '',
    path_style: false,
    has_secret: false,
    created: 0,
  }
}

const form = reactive<BackupTarget>(blank())
const busy = ref(false)
const error = ref('')

const PROVIDERS = [
  { label: 'AWS S3', endpoint: '', region: 'ap-southeast-1', path: false, hint: 'Để trống endpoint: panel dùng https://s3.<region>.amazonaws.com' },
  { label: 'Cloudflare R2', endpoint: 'https://<account-id>.r2.cloudflarestorage.com', region: 'auto', path: true, hint: 'Region là auto.' },
  { label: 'Backblaze B2', endpoint: 'https://s3.<region>.backblazeb2.com', region: 'us-west-004', path: false, hint: 'Dùng Application Key làm access/secret key.' },
  { label: 'Wasabi', endpoint: 'https://s3.<region>.wasabisys.com', region: 'ap-southeast-1', path: false, hint: '' },
  { label: 'MinIO', endpoint: 'https://minio.example.com', region: 'us-east-1', path: true, hint: 'MinIO cần kiểu đường dẫn (path style).' },
]

watch(
  () => props.open,
  (open) => {
    if (!open) return
    Object.assign(form, blank(), props.target ? { ...props.target, secret_key: '' } : {})
    error.value = ''
    busy.value = false
  },
)

function usePreset(p: (typeof PROVIDERS)[number]): void {
  form.endpoint = p.endpoint
  form.region = p.region
  form.path_style = p.path
}

const editing = computed(() => !!props.target)
const secretHint = computed(() => (editing.value && props.target?.has_secret ? 'Để trống = giữ nguyên' : ''))

async function submit(): Promise<void> {
  if (busy.value) return
  error.value = ''
  busy.value = true
  try {
    emit('saved', await api.saveBackupTarget({ ...form, kind: 's3' }))
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="target ? `Sửa ${target.name}` : 'Thêm nơi lưu trữ S3'"
    size="md"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="emit('close')"
  >
    <form :id="formId" class="tform" novalidate @submit.prevent="submit">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>

      <FormField v-slot="f" label="Tên">
        <input :id="f.id" v-model="form.name" class="input" type="text" maxlength="64" placeholder="Ví dụ: R2 sao lưu" />
      </FormField>

      <div class="presets">
        <span class="muted">Điền nhanh:</span>
        <button v-for="p in PROVIDERS" :key="p.label" type="button" class="link-btn" :title="p.hint" @click="usePreset(p)">
          {{ p.label }}
        </button>
      </div>
      <FormField
        v-slot="f"
        label="Endpoint"
        hint="Ví dụ https://s3.ap-southeast-1.amazonaws.com. Với AWS có thể để trống: panel tính từ region."
      >
        <input
          :id="f.id"
          v-model.trim="form.endpoint"
          class="input is-mono"
          type="url"
          spellcheck="false"
          :aria-describedby="f.describedby"
        />
      </FormField>
      <div class="row2">
        <FormField v-slot="f" label="Region">
          <input :id="f.id" v-model.trim="form.region" class="input is-mono" type="text" placeholder="us-east-1" spellcheck="false" />
        </FormField>
        <FormField v-slot="f" label="Bucket">
          <input :id="f.id" v-model.trim="form.bucket" class="input is-mono" type="text" spellcheck="false" />
        </FormField>
      </div>
      <FormField v-slot="f" label="Thư mục trong bucket" hint="Nên đặt riêng cho mỗi VPS, ví dụ vpanel/vps1.">
        <input
          :id="f.id"
          v-model.trim="form.prefix"
          class="input is-mono"
          type="text"
          placeholder="vpanel/vps1"
          spellcheck="false"
          :aria-describedby="f.describedby"
        />
      </FormField>
      <div class="row2">
        <FormField v-slot="f" label="Access key">
          <input :id="f.id" v-model.trim="form.access_key" class="input is-mono" type="text" autocomplete="off" spellcheck="false" />
        </FormField>
        <FormField v-slot="f" label="Secret key" :hint="secretHint">
          <input
            :id="f.id"
            v-model="form.secret_key"
            class="input is-mono"
            type="password"
            autocomplete="new-password"
            :placeholder="secretHint ? '••••••••' : ''"
            :aria-describedby="f.describedby"
          />
        </FormField>
      </div>
      <label class="check">
        <input v-model="form.path_style" type="checkbox" />
        <span>Kiểu đường dẫn (path style) <span class="muted">— bật cho MinIO và Cloudflare R2</span></span>
      </label>
      <p class="field-hint">Nên dùng key chỉ có quyền ghi, đọc, xóa trên bucket này, không dùng key gốc của tài khoản.</p>
    </form>

    <template #footer>
      <BaseButton :disabled="busy" @click="emit('close')">Huỷ</BaseButton>
      <BaseButton type="submit" :form="formId" variant="primary" :loading="busy">{{ editing ? 'Lưu' : 'Thêm' }}</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.tform {
  display: grid;
  gap: 12px;
  container-type: inline-size;
}
.row2 {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
  align-items: start;
}
@container (max-width: 420px) {
  .row2 {
    grid-template-columns: minmax(0, 1fr);
  }
}
.is-mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.presets {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 10px;
  font-size: var(--fs-sm);
}
.link-btn {
  padding: 0;
  border: 0;
  background: none;
  color: var(--accent);
  font: inherit;
  cursor: pointer;
}
.link-btn:hover {
  text-decoration: underline;
}
.check {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  font-size: var(--fs-sm);
  cursor: pointer;
}
.check input {
  margin-top: 3px;
}
.muted {
  color: var(--text-2);
  font-size: var(--fs-xs);
}
</style>
