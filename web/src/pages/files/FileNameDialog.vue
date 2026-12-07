<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { FileEntry } from '../../api/types'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { joinPath, nameError, shownPath } from './paths'

// One prompt for the three operations that only need a name: new folder,
// new (empty) file, rename.
export type NameKind = 'mkdir' | 'newfile' | 'rename'

const props = defineProps<{
  open: boolean
  kind: NameKind
  /** directory the new entry goes into */
  dir: string
  /** the entry being renamed */
  entry?: FileEntry | null
}>()
const emit = defineEmits<{ close: []; done: [entry: FileEntry, kind: NameKind] }>()

const TEXT: Record<NameKind, { title: string; label: string; action: string; placeholder: string }> = {
  mkdir: { title: 'Thư mục mới', label: 'Tên thư mục', action: 'Tạo thư mục', placeholder: 'myapp' },
  newfile: { title: 'File mới', label: 'Tên file', action: 'Tạo file', placeholder: 'config.yaml' },
  rename: { title: 'Đổi tên', label: 'Tên mới', action: 'Đổi tên', placeholder: '' },
}

const name = ref('')
const error = ref('')
const busy = ref(false)
const field = ref<HTMLInputElement | null>(null)
const text = computed(() => TEXT[props.kind])

watch(
  () => props.open,
  async (open) => {
    if (!open) return
    name.value = props.kind === 'rename' ? (props.entry?.name ?? '') : ''
    error.value = ''
    busy.value = false
    await nextTick()
    const el = field.value
    if (!el) return
    el.focus()
    // renaming: preselect the name without its extension
    const dot = name.value.lastIndexOf('.')
    el.setSelectionRange(0, props.kind === 'rename' && dot > 0 ? dot : name.value.length)
  },
)

async function submit(): Promise<void> {
  if (busy.value) return
  const value = name.value.trim()
  error.value = nameError(value)
  if (error.value) {
    field.value?.focus()
    return
  }
  if (props.kind === 'rename' && value === props.entry?.name) {
    emit('close')
    return
  }
  busy.value = true
  try {
    let entry: FileEntry
    if (props.kind === 'mkdir') entry = await api.fileMkdir(joinPath(props.dir, value))
    else if (props.kind === 'newfile') {
      entry = await api.fileWrite({ path: joinPath(props.dir, value), content: '', create: true, expect_mtime_ms: 0 })
    } else entry = await api.fileRename(props.entry?.path ?? '', value)
    emit('done', entry, props.kind)
  } catch (e) {
    if (isHandled(e)) return
    error.value = errorMessage(e)
    await nextTick()
    field.value?.focus()
  } finally {
    busy.value = false
  }
}

function close(): void {
  if (!busy.value) emit('close')
}
</script>

<template>
  <BaseModal :open="open" :title="text.title" :dismissible="!busy" :close-on-backdrop="false" @close="close">
    <form novalidate @submit.prevent="submit">
      <p class="modal-text">
        {{ kind === 'rename' ? 'Đổi tên' : 'Tạo trong' }}
        <code class="where">{{ kind === 'rename' ? entry?.name : shownPath(dir) }}</code>
      </p>
      <FormField v-slot="f" :label="text.label" :error="error">
        <input
          :id="f.id"
          ref="field"
          v-model="name"
          class="input name-input"
          type="text"
          :placeholder="text.placeholder"
          maxlength="255"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
        />
      </FormField>
    </form>
    <template #footer>
      <BaseButton :disabled="busy" @click="close">Huỷ</BaseButton>
      <BaseButton variant="primary" :loading="busy" @click="submit">{{ text.action }}</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.where,
.name-input {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.where {
  color: var(--text);
  overflow-wrap: anywhere;
}
</style>
