<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { FileEntry, FileExtractResp, FileMade } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { num } from '../../utils/format'
import FilePicker from './FilePicker.vue'
import { baseName, cleanPath, FILE_ROOT, isInRoot, joinPath, nameError, shownPath } from './paths'

// "Nén" (pack the given entries into a new .zip / .tar.gz in the current
// folder) and "Giải nén" (unpack one archive into a folder).
const props = defineProps<{
  open: boolean
  mode: 'compress' | 'extract'
  /** compress: what goes into the archive; extract: the archive (one entry) */
  entries: FileEntry[]
  /** the folder being shown: where a new archive goes, default target of an extraction */
  dir: string
}>()
const emit = defineEmits<{ close: []; done: [message: string, dir: string, made: FileMade[]] }>()

const FORMATS = ['.zip', '.tar.gz']

const name = ref('')
const format = ref('.zip')
const dest = ref('')
const overwrite = ref(false)
const busy = ref(false)
const error = ref('')
const fieldError = ref('')
const picking = ref(false)
/** extract: where to */
const into = ref('')
/** extract: the outcome, shown when some files were left alone */
const result = ref<FileExtractResp | null>(null)
const form = ref<HTMLFormElement | null>(null)

const archive = computed(() => props.entries[0])

watch(
  () => props.open,
  (open) => {
    if (!open) return
    const first = props.entries[0]
    // one entry: its own name; several: the name of the folder they are in
    const stem = props.entries.length === 1 && first ? first.name : baseName(props.dir) || 'archive'
    name.value = stem.replace(/\.(zip|tar\.gz|tgz)$/i, '')
    format.value = '.zip'
    dest.value = props.dir
    overwrite.value = false
    busy.value = false
    error.value = ''
    fieldError.value = ''
    result.value = null
  },
)

async function fail(message: string): Promise<void> {
  fieldError.value = message
  await nextTick()
  form.value?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
}

async function submit(): Promise<void> {
  if (busy.value) return
  error.value = ''
  fieldError.value = ''
  if (props.mode === 'compress') {
    const stem = name.value.trim().replace(/\.(zip|tar\.gz|tgz)$/i, '')
    const bad = nameError(stem)
    if (bad) return fail(bad)
    busy.value = true
    try {
      const made = await api.fileCompress(
        props.entries.map((e) => e.path),
        joinPath(props.dir, stem + format.value),
      )
      emit('done', `Đã tạo ${made.name}`, props.dir, [{ path: made.path, kind: 'new' }])
    } catch (e) {
      if (!isHandled(e)) error.value = errorMessage(e)
    } finally {
      busy.value = false
    }
    return
  }

  const target = cleanPath(dest.value)
  if (!target.startsWith('/') || !isInRoot(target)) return fail(`Thư mục đích phải nằm trong ${FILE_ROOT}.`)
  busy.value = true
  try {
    const r = await api.fileExtract(archive.value?.path ?? '', target, overwrite.value)
    into.value = target
    if (r.skipped.length) result.value = r
    else emit('done', `Đã giải nén ${num(r.written)} tệp vào ${shownPath(target)}`, target, r.made)
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

function close(): void {
  if (busy.value) return
  // the skipped list is the result of a finished extraction: the listing must refresh
  const r = result.value
  if (r) emit('done', `Đã giải nén ${num(r.written)} tệp, bỏ qua ${num(r.files - r.written || r.skipped.length)} tệp`, into.value, r.made)
  else emit('close')
}

function onPick(path: string): void {
  dest.value = path
  picking.value = false
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="mode === 'compress' ? 'Nén thành gói' : `Giải nén “${archive?.name ?? ''}”`"
    size="md"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="close"
  >
    <!-- extraction finished, some files were kept -->
    <div v-if="result" class="skipped">
      <AlertBox tone="warn">
        Đã giải nén {{ num(result.written) }} tệp. {{ num(result.skipped.length) }} tệp đã có sẵn nên được giữ nguyên (không ghi
        đè):
      </AlertBox>
      <ul class="skipped-list" aria-label="Các tệp bị bỏ qua">
        <li v-for="s in result.skipped" :key="s">{{ s }}</li>
      </ul>
    </div>

    <form v-else ref="form" novalidate @submit.prevent="submit">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>

      <template v-if="mode === 'compress'">
        <p class="modal-text">
          Nén {{ entries.length === 1 ? `“${entries[0].name}”` : `${entries.length} mục đã chọn` }} thành một gói trong
          <code class="where">{{ shownPath(dir) }}</code>
        </p>
        <div class="arc-row">
          <FormField v-slot="f" label="Tên gói" :error="fieldError">
            <input
              :id="f.id"
              v-model="name"
              class="input arc-mono"
              type="text"
              maxlength="240"
              autocomplete="off"
              autocapitalize="none"
              spellcheck="false"
              :aria-invalid="f.invalid || undefined"
              :aria-describedby="f.describedby"
            />
          </FormField>
          <FormField v-slot="f" label="Định dạng">
            <select :id="f.id" v-model="format" class="input">
              <option v-for="x in FORMATS" :key="x" :value="x">{{ x }}</option>
            </select>
          </FormField>
        </div>
      </template>

      <template v-else>
        <FormField
          v-slot="f"
          label="Giải nén vào thư mục"
          :error="fieldError"
          hint="Mặc định là thư mục đang mở. Thư mục chưa có sẽ được tạo."
        >
          <div class="pick">
            <input
              :id="f.id"
              v-model="dest"
              class="input arc-mono"
              type="text"
              autocomplete="off"
              autocapitalize="none"
              spellcheck="false"
              :aria-invalid="f.invalid || undefined"
              :aria-describedby="f.describedby"
            />
            <BaseButton aria-label="Chọn thư mục đích" @click="picking = true">Chọn…</BaseButton>
          </div>
        </FormField>
        <div class="field">
          <label class="check">
            <input v-model="overwrite" type="checkbox" />
            <span>Ghi đè tệp đã có</span>
          </label>
          <p class="field-hint">Không chọn: tệp đã có được giữ nguyên và liệt kê lại sau khi giải nén.</p>
        </div>
      </template>
    </form>

    <template #footer>
      <BaseButton v-if="result" variant="primary" @click="close">Đóng</BaseButton>
      <template v-else>
        <BaseButton :disabled="busy" @click="close">Huỷ</BaseButton>
        <BaseButton variant="primary" :loading="busy" @click="submit">
          {{ mode === 'compress' ? 'Nén' : 'Giải nén' }}
        </BaseButton>
      </template>
    </template>

    <FilePicker :open="picking" mode="dir" :start="dest" title="Chọn thư mục đích" @close="picking = false" @pick="onPick" />
  </BaseModal>
</template>

<style scoped>
.where,
.arc-mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.where {
  color: var(--text);
  overflow-wrap: anywhere;
}
.arc-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 110px;
  gap: 12px;
  align-items: start;
}
.pick {
  display: flex;
  gap: 6px;
}
.pick .input {
  flex: 1;
  min-width: 0;
}
.skipped-list {
  max-height: 220px;
  margin: 0;
  padding: 8px 10px 8px 28px;
  overflow-y: auto;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--surface-2);
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
</style>
