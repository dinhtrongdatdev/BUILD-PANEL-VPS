<script setup lang="ts">
import { computed, onBeforeUnmount, ref, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isAbort, isHandled } from '../../api/http'
import type { Job } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import { bytes, pct } from '../../utils/format'
import { MAX_UPLOAD_BYTES } from '../files/paths'

// "Nhập file .sql": sends a .sql or .sql.gz dump as the raw request body, with
// progress; the server then runs it into the database as a background job.
const props = defineProps<{ database: string | null }>()
const emit = defineEmits<{ close: []; started: [job: Job] }>()

const file = ref<File | null>(null)
const error = ref('')
const sending = ref(false)
const sent = ref(0)
const total = ref(0)
const picker = ref<HTMLInputElement | null>(null)
const pickerId = useId()
let controller: AbortController | null = null

watch(
  () => props.database,
  (db) => {
    if (!db) return
    file.value = null
    error.value = ''
    sending.value = false
    sent.value = 0
    total.value = 0
    if (picker.value) picker.value.value = ''
  },
)

function check(f: File): string {
  const n = f.name.toLowerCase()
  if (!n.endsWith('.sql') && !n.endsWith('.sql.gz')) return 'Chỉ nhận tệp .sql hoặc .sql.gz.'
  if (f.size === 0) return 'Tệp rỗng.'
  if (f.size > MAX_UPLOAD_BYTES) return `Tệp nặng ${bytes(f.size)}, vượt giới hạn ${bytes(MAX_UPLOAD_BYTES)}.`
  return ''
}

function onPicked(e: Event): void {
  const f = (e.target as HTMLInputElement).files?.[0] ?? null
  file.value = f
  error.value = f ? check(f) : ''
}

const percent = computed(() => (total.value > 0 ? (sent.value / total.value) * 100 : 0))

async function start(): Promise<void> {
  const db = props.database
  const f = file.value
  if (!db || !f || sending.value) return
  error.value = check(f)
  if (error.value) return
  sending.value = true
  sent.value = 0
  total.value = f.size
  controller = new AbortController()
  try {
    const job = await api.mariadbImport(db, f, {
      signal: controller.signal,
      onProgress(s, t) {
        sent.value = s
        total.value = t
      },
    })
    emit('started', job)
  } catch (e) {
    if (isAbort(e)) error.value = 'Đã huỷ tải lên.'
    else if (isHandled(e)) error.value = 'Đã huỷ xác nhận 2FA.'
    else error.value = errorMessage(e)
  } finally {
    sending.value = false
    controller = null
  }
}

function cancel(): void {
  if (controller) controller.abort()
  else emit('close')
}

onBeforeUnmount(() => controller?.abort())
</script>

<template>
  <BaseModal
    :open="!!database"
    :title="`Nhập file .sql vào ${database ?? ''}`"
    size="md"
    :dismissible="!sending"
    :close-on-backdrop="false"
    @close="emit('close')"
  >
    <div class="imp">
      <AlertBox tone="warn">
        Các lệnh trong tệp được chạy trên database <code>{{ database }}</code>. Bảng trùng tên có thể bị ghi đè. Nên
        sao lưu database trước khi nhập.
      </AlertBox>

      <div class="imp-pick">
        <input
          :id="pickerId"
          ref="picker"
          class="sr-only"
          type="file"
          accept=".sql,.gz,application/sql,application/gzip"
          tabindex="-1"
          aria-hidden="true"
          @change="onPicked"
        />
        <BaseButton :disabled="sending" @click="picker?.click()">
          <template #icon><AppIcon name="file" :size="14" /></template>
          {{ file ? 'Chọn tệp khác…' : 'Chọn tệp…' }}
        </BaseButton>
        <span v-if="file" class="imp-file">
          <span class="imp-name">{{ file.name }}</span>
          <span class="imp-size">{{ bytes(file.size) }}</span>
        </span>
        <span v-else class="imp-none">Tệp .sql hoặc .sql.gz, tối đa {{ bytes(MAX_UPLOAD_BYTES) }}.</span>
      </div>

      <div v-if="sending" class="imp-progress">
        <div
          class="imp-bar"
          role="progressbar"
          :aria-label="`Tải lên ${file?.name ?? ''}`"
          aria-valuemin="0"
          aria-valuemax="100"
          :aria-valuenow="Math.round(percent)"
        >
          <div class="imp-fill" :style="{ width: `${percent}%` }" />
        </div>
        <span class="imp-note">Đang tải lên {{ bytes(sent) }} / {{ bytes(total) }} ({{ pct(percent) }})</span>
      </div>

      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
    </div>
    <template #footer>
      <BaseButton @click="cancel">{{ sending ? 'Huỷ tải lên' : 'Đóng' }}</BaseButton>
      <BaseButton variant="primary" :loading="sending" :disabled="!file || !!check(file)" @click="start">
        <template #icon><AppIcon name="upload" :size="14" /></template>
        Tải lên và nhập
      </BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.imp {
  display: grid;
  gap: 14px;
}
.imp code {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.imp-pick {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
}
.imp-file {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 8px;
  min-width: 0;
}
.imp-name {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
.imp-size,
.imp-none,
.imp-note {
  font-size: var(--fs-sm);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.imp-progress {
  display: grid;
  gap: 6px;
}
.imp-bar {
  height: 6px;
  border-radius: 3px;
  background: color-mix(in srgb, var(--meter-ok) 17%, var(--surface));
  overflow: hidden;
}
.imp-fill {
  height: 100%;
  min-width: 2px;
  border-radius: 3px;
  background: var(--meter-ok);
  transition: width 0.2s ease;
}
</style>
