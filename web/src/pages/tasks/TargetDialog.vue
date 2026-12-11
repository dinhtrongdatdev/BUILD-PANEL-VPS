<script setup lang="ts">
import { computed, reactive, ref, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { BackupTarget } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import CopyValue from '../database/CopyValue.vue'

// Add or change a storage. Secrets are never sent back: left empty, the
// stored one is kept. With SSH key login the panel makes the key pair and
// shows the public key to put on the server.
const props = defineProps<{ open: boolean; target: BackupTarget | null }>()
const emit = defineEmits<{ close: []; saved: [target: BackupTarget] }>()

const formId = useId()
const kindName = useId()
const authName = useId()

function blank(): BackupTarget {
  return {
    id: 0, name: '', kind: 's3', endpoint: '', region: '', bucket: '', prefix: '', access_key: '', secret_key: '',
    path_style: false, host: '', port: 22, user: '', dir: 'backups', auth: 'key', password: '', public_key: '',
    host_fingerprint: '', has_secret: false, created: 0, reset_host_key: false,
  }
}

const form = reactive<BackupTarget>(blank())
const busy = ref(false)
const error = ref('')
/** a new key-login SFTP target, just saved: show its public key */
const saved = ref<BackupTarget | null>(null)

const PROVIDERS = [
  { label: 'AWS S3', endpoint: '', region: 'ap-southeast-1', path: false, hint: 'Để trống endpoint: panel dùng https://s3.<region>.amazonaws.com' },
  { label: 'Cloudflare R2', endpoint: 'https://<account-id>.r2.cloudflarestorage.com', region: 'auto', path: true, hint: 'Region là auto.' },
  { label: 'Backblaze B2', endpoint: 'https://s3.<region>.backblazeb2.com', region: 'us-west-004', path: false, hint: 'Dùng Application Key làm access/secret key.' },
  { label: 'MinIO', endpoint: 'https://minio.example.com', region: 'us-east-1', path: true, hint: 'MinIO cần kiểu đường dẫn (path style).' },
]

watch(
  () => props.open,
  (open) => {
    if (!open) return
    Object.assign(form, blank(), props.target ? { ...props.target, secret_key: '', password: '', reset_host_key: false } : {})
    if (props.target?.kind === 'sftp' && !form.auth) form.auth = 'key'
    error.value = ''
    busy.value = false
    saved.value = null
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
    const t = await api.saveBackupTarget({ ...form, port: Number(form.port) || 22 })
    if (t.kind === 'sftp' && t.auth === 'key' && (!props.target || props.target.auth !== 'key')) {
      saved.value = t // show the key before closing
    } else {
      emit('saved', t)
    }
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
    :title="saved ? `Đã thêm ${saved.name}` : target ? `Sửa ${target.name}` : 'Thêm nơi lưu trữ'"
    size="md"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="saved ? emit('saved', saved) : emit('close')"
  >
    <div v-if="saved" class="tform">
      <p class="modal-text">
        Thêm dòng dưới đây vào <code>~/.ssh/authorized_keys</code> của user <strong>{{ saved.user }}</strong> trên
        {{ saved.host }}, rồi bấm Kiểm tra ở danh sách nơi lưu trữ.
      </p>
      <CopyValue label="Khóa công khai" :value="saved.public_key" />
    </div>

    <form v-else :id="formId" class="tform" novalidate @submit.prevent="submit">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>

      <FormField v-slot="f" label="Tên">
        <input :id="f.id" v-model="form.name" class="input" type="text" maxlength="64" placeholder="Ví dụ: R2 sao lưu" />
      </FormField>

      <div v-if="!editing" class="field">
        <span :id="`${kindName}-l`" class="field-label">Loại</span>
        <div class="seg" role="radiogroup" :aria-labelledby="`${kindName}-l`">
          <label class="seg-opt" :class="{ 'is-on': form.kind === 's3' }">
            <input v-model="form.kind" type="radio" :name="kindName" value="s3" /> S3 / tương thích S3
          </label>
          <label class="seg-opt" :class="{ 'is-on': form.kind === 'sftp' }">
            <input v-model="form.kind" type="radio" :name="kindName" value="sftp" /> SFTP
          </label>
        </div>
      </div>

      <!-- S3 -->
      <template v-if="form.kind === 's3'">
        <div class="presets">
          <span class="muted">Điền nhanh:</span>
          <button v-for="p in PROVIDERS" :key="p.label" type="button" class="link-btn" :title="p.hint" @click="usePreset(p)">
            {{ p.label }}
          </button>
        </div>
        <FormField v-slot="f" label="Endpoint" hint="Ví dụ https://s3.ap-southeast-1.amazonaws.com. Để trống với AWS: tính từ region.">
          <input :id="f.id" v-model.trim="form.endpoint" class="input is-mono" type="url" spellcheck="false" :aria-describedby="f.describedby" />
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
          <input :id="f.id" v-model.trim="form.prefix" class="input is-mono" type="text" placeholder="vpanel/vps1" spellcheck="false" :aria-describedby="f.describedby" />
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
        <p class="field-hint">Nên dùng key chỉ có quyền ghi/đọc/xóa trên bucket này, không dùng key gốc của tài khoản.</p>
      </template>

      <!-- SFTP -->
      <template v-else>
        <div class="row2 row-host">
          <FormField v-slot="f" label="Máy chủ">
            <input :id="f.id" v-model.trim="form.host" class="input is-mono" type="text" placeholder="backup.example.com" spellcheck="false" />
          </FormField>
          <FormField v-slot="f" label="Port">
            <input :id="f.id" v-model.number="form.port" class="input" type="number" min="1" max="65535" />
          </FormField>
        </div>
        <div class="row2">
          <FormField v-slot="f" label="User">
            <input :id="f.id" v-model.trim="form.user" class="input is-mono" type="text" autocomplete="off" spellcheck="false" />
          </FormField>
          <FormField v-slot="f" label="Thư mục" hint="Tương đối với thư mục nhà của user, hoặc đường dẫn tuyệt đối.">
            <input :id="f.id" v-model.trim="form.dir" class="input is-mono" type="text" spellcheck="false" :aria-describedby="f.describedby" />
          </FormField>
        </div>
        <div class="field">
          <span :id="`${authName}-l`" class="field-label">Đăng nhập bằng</span>
          <div class="seg" role="radiogroup" :aria-labelledby="`${authName}-l`">
            <label class="seg-opt" :class="{ 'is-on': form.auth === 'key' }">
              <input v-model="form.auth" type="radio" :name="authName" value="key" /> Khóa SSH (khuyên dùng)
            </label>
            <label class="seg-opt" :class="{ 'is-on': form.auth === 'password' }">
              <input v-model="form.auth" type="radio" :name="authName" value="password" /> Mật khẩu
            </label>
          </div>
          <p v-if="form.auth === 'key'" class="field-hint">
            Panel tạo một cặp khóa ed25519 riêng; khóa riêng không bao giờ rời khỏi VPS.
          </p>
        </div>
        <FormField v-if="form.auth === 'password'" v-slot="f" label="Mật khẩu" :hint="secretHint">
          <input :id="f.id" v-model="form.password" class="input" type="password" autocomplete="new-password" :aria-describedby="f.describedby" />
        </FormField>
        <template v-if="editing && target?.auth === 'key' && target.public_key">
          <CopyValue label="Khóa công khai (thêm vào authorized_keys)" :value="target.public_key" />
        </template>
        <template v-if="editing && target?.host_fingerprint">
          <p class="field-hint">Khóa máy chủ đã xác nhận: <code>{{ target.host_fingerprint }}</code></p>
          <label class="check">
            <input v-model="form.reset_host_key" type="checkbox" />
            <span>Xác nhận lại khóa máy chủ <span class="muted">— chỉ khi chính bạn vừa cài lại máy chủ SFTP</span></span>
          </label>
        </template>
      </template>
    </form>

    <template #footer>
      <template v-if="saved">
        <BaseButton variant="primary" @click="emit('saved', saved)">Xong</BaseButton>
      </template>
      <template v-else>
        <BaseButton :disabled="busy" @click="emit('close')">Huỷ</BaseButton>
        <BaseButton type="submit" :form="formId" variant="primary" :loading="busy">{{ editing ? 'Lưu' : 'Thêm' }}</BaseButton>
      </template>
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
.row-host {
  grid-template-columns: minmax(0, 3fr) minmax(0, 1fr);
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
.seg-opt {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 5px 10px;
  border-radius: var(--radius-sm);
  font-size: var(--fs-sm);
  cursor: pointer;
}
.seg-opt input {
  position: absolute;
  opacity: 0;
  pointer-events: none;
}
.seg-opt.is-on {
  background: var(--surface);
  color: var(--accent);
  font-weight: 600;
  box-shadow: 0 0 0 1px var(--border-strong);
}
.seg-opt:has(input:focus-visible) {
  outline: 2px solid var(--focus);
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
code {
  font-size: var(--fs-xs);
}
</style>
