<script setup lang="ts">
import { ref, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Site } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'

// "Tải lên chứng chỉ": a certificate bought elsewhere (or made by hand), as
// PEM text pasted in or read from files in the browser (nothing is uploaded
// until "Cài chứng chỉ"). The server checks the pair and the dates.
const props = defineProps<{ open: boolean; site: Site }>()
const emit = defineEmits<{ close: []; saved: [site: Site] }>()

/** what the server accepts */
const MAX_CERT = 64 * 1024
const MAX_KEY = 16 * 1024

const formId = useId()
const cert = ref('')
const key = ref('')
const certError = ref('')
const keyError = ref('')
const error = ref('')
const busy = ref(false)
const certFile = ref<HTMLInputElement | null>(null)
const keyFile = ref<HTMLInputElement | null>(null)

watch(
  () => props.open,
  (open) => {
    if (!open) return
    cert.value = ''
    key.value = ''
    certError.value = ''
    keyError.value = ''
    error.value = ''
    busy.value = false
  },
)

async function readFile(e: Event, which: 'cert' | 'key'): Promise<void> {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  const max = which === 'cert' ? MAX_CERT : MAX_KEY
  const err = which === 'cert' ? certError : keyError
  if (file.size > max) {
    err.value = `File quá lớn (tối đa ${max / 1024} KB): có lẽ không phải file PEM.`
    return
  }
  try {
    const text = await file.text()
    if (which === 'cert') cert.value = text
    else key.value = text
    err.value = ''
  } catch {
    err.value = 'Không đọc được file.'
  }
}

function check(): boolean {
  const c = cert.value.trim()
  const k = key.value.trim()
  certError.value = !c
    ? 'Dán chứng chỉ (PEM) hoặc chọn file.'
    : !c.includes('-----BEGIN CERTIFICATE-----')
      ? 'Cần chứng chỉ dạng PEM, bắt đầu bằng -----BEGIN CERTIFICATE-----.'
      : c.length > MAX_CERT
        ? `Chứng chỉ quá dài (tối đa ${MAX_CERT / 1024} KB).`
        : ''
  keyError.value = !k
    ? 'Dán khoá riêng (PEM) hoặc chọn file.'
    : !/-----BEGIN [A-Z ]*PRIVATE KEY-----/.test(k)
      ? 'Cần khoá riêng dạng PEM, bắt đầu bằng -----BEGIN … PRIVATE KEY-----.'
      : k.includes('ENCRYPTED')
        ? 'Khoá riêng đang được mã hoá bằng mật khẩu; cần bản không mã hoá.'
        : k.length > MAX_KEY
          ? `Khoá riêng quá dài (tối đa ${MAX_KEY / 1024} KB).`
          : ''
  return !certError.value && !keyError.value
}

async function save(): Promise<void> {
  if (busy.value) return
  error.value = ''
  if (!check()) return
  busy.value = true
  try {
    const r = await api.siteSsl(props.site.name, { mode: 'custom', cert: cert.value.trim(), key: key.value.trim() })
    if (r.site) emit('saved', r.site)
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

function close(): void {
  if (!busy.value) emit('close')
}
</script>

<template>
  <BaseModal
    :open="open"
    title="Tải lên chứng chỉ"
    size="md"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="close"
  >
    <form :id="formId" novalidate @submit.prevent="save">
      <p class="modal-text">
        Dùng chứng chỉ mua ở nơi khác (hoặc của Cloudflare Origin…). Panel kiểm tra chứng chỉ khớp với khoá riêng và còn
        hạn. Chứng chỉ tải lên <strong>không tự gia hạn</strong>: hãy tải bản mới lên trước khi nó hết hạn.
      </p>
      <AlertBox v-if="site.cert.mode === 'letsencrypt'" tone="warn">
        Chứng chỉ Let's Encrypt hiện tại sẽ được thay thế và panel thôi tự gia hạn cho website này.
      </AlertBox>

      <FormField
        v-slot="f"
        label="Chứng chỉ (PEM)"
        :error="certError"
        hint="Chứng chỉ của website đứng đầu, sau đó là các chứng chỉ trung gian (thường là file fullchain.pem hoặc .crt)."
      >
        <textarea
          :id="f.id"
          v-model="cert"
          class="input pem"
          rows="6"
          placeholder="-----BEGIN CERTIFICATE-----&#10;…&#10;-----END CERTIFICATE-----"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @input="certError = ''"
        />
        <div class="pem-tools">
          <BaseButton size="sm" @click="certFile?.click()">
            <template #icon><AppIcon name="file" :size="14" /></template>
            Chọn file…
          </BaseButton>
          <input
            ref="certFile"
            class="sr-only"
            type="file"
            accept=".pem,.crt,.cer,.txt"
            tabindex="-1"
            aria-hidden="true"
            @change="readFile($event, 'cert')"
          />
        </div>
      </FormField>

      <FormField
        v-slot="f"
        label="Khoá riêng (PEM)"
        :error="keyError"
        hint="Khoá không mã hoá đi cùng chứng chỉ (thường là privkey.pem hoặc .key). Chỉ được gửi tới máy chủ của bạn."
      >
        <textarea
          :id="f.id"
          v-model="key"
          class="input pem"
          rows="5"
          placeholder="-----BEGIN PRIVATE KEY-----&#10;…&#10;-----END PRIVATE KEY-----"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @input="keyError = ''"
        />
        <div class="pem-tools">
          <BaseButton size="sm" @click="keyFile?.click()">
            <template #icon><AppIcon name="key" :size="14" /></template>
            Chọn file…
          </BaseButton>
          <input
            ref="keyFile"
            class="sr-only"
            type="file"
            accept=".pem,.key,.txt"
            tabindex="-1"
            aria-hidden="true"
            @change="readFile($event, 'key')"
          />
        </div>
      </FormField>

      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
    </form>
    <template #footer>
      <BaseButton :disabled="busy" @click="close">Huỷ</BaseButton>
      <BaseButton type="submit" :form="formId" variant="primary" :loading="busy">
        <template #icon><AppIcon name="upload" :size="14" /></template>
        Cài chứng chỉ
      </BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.pem {
  display: block;
  min-height: 96px;
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  line-height: 1.45;
  resize: vertical;
  white-space: pre;
  overflow-wrap: normal;
}
.pem-tools {
  display: flex;
  gap: 6px;
}
</style>
