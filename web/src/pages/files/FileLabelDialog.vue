<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { FileEntry } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { useLabel } from './labels'

// "Tag và ghi chú": the administrator's own tags and note on a file or
// folder. What the panel finds itself (the projects and websites in a
// folder) is shown above them and cannot be edited.
const props = defineProps<{
  open: boolean
  entry: FileEntry | null
  /** tags used elsewhere in this folder, offered as suggestions */
  known: string[]
}>()
const emit = defineEmits<{ close: []; done: [] }>()

const TAGS_MAX = 8
const TAG_MAX = 24
const NOTE_MAX = 500

const tags = ref<string[]>([])
const draft = ref('')
const note = ref('')
const busy = ref(false)
const error = ref('')
const tagError = ref('')

watch(
  () => props.open,
  (open) => {
    if (!open || !props.entry) return
    tags.value = [...(props.entry.tags ?? [])]
    note.value = props.entry.note ?? ''
    draft.value = ''
    busy.value = false
    error.value = ''
    tagError.value = ''
  },
)

const suggestions = computed(() => {
  const have = new Set(tags.value.map((t) => t.toLowerCase()))
  return props.known.filter((t) => !have.has(t.toLowerCase())).slice(0, 12)
})

/** Adds the typed tag; false (with the reason shown) when it cannot be added. */
function add(raw: string): boolean {
  const t = raw.replace(/\s+/g, ' ').trim()
  tagError.value = ''
  if (!t) return true
  if (t.length > TAG_MAX) tagError.value = `Một tag tối đa ${TAG_MAX} ký tự.`
  else if (/[<>"]/.test(t)) tagError.value = 'Tag không được có < > hay ".'
  else if (tags.value.some((x) => x.toLowerCase() === t.toLowerCase())) return true
  else if (tags.value.length >= TAGS_MAX) tagError.value = `Tối đa ${TAGS_MAX} tag.`
  else {
    tags.value.push(t)
    return true
  }
  return false
}

function onDraftKey(e: KeyboardEvent): void {
  if (e.key === 'Enter' || e.key === ',') {
    e.preventDefault()
    if (add(draft.value)) draft.value = ''
  } else if (e.key === 'Backspace' && !draft.value && tags.value.length) {
    tags.value.pop()
  }
}

/** a comma typed or pasted in the middle splits the text into tags */
function onDraftInput(): void {
  if (!draft.value.includes(',')) return
  const parts = draft.value.split(',')
  const last = parts.pop() ?? ''
  for (const p of parts) if (!add(p)) return
  draft.value = last
}

function remove(i: number): void {
  tags.value.splice(i, 1)
  tagError.value = ''
}

async function submit(): Promise<void> {
  const e = props.entry
  if (busy.value || !e) return
  if (!add(draft.value)) return
  draft.value = ''
  if (note.value.trim().length > NOTE_MAX) {
    error.value = `Ghi chú tối đa ${NOTE_MAX} ký tự.`
    return
  }
  busy.value = true
  error.value = ''
  try {
    await api.fileLabel(e.path, tags.value, note.value.trim())
    emit('done')
  } catch (err) {
    if (!isHandled(err)) error.value = errorMessage(err)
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
    :title="`Tag và ghi chú “${entry?.name ?? ''}”`"
    size="md"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="close"
  >
    <form novalidate @submit.prevent="submit">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>

      <div v-if="entry?.uses?.length" class="field">
        <span class="field-label">Panel tự gắn</span>
        <div class="tag-list">
          <span v-for="u in entry.uses" :key="u.kind + u.name" :class="['ftag', `is-${u.kind}`]" :title="u.path">
            {{ useLabel(u) }}
          </span>
        </div>
        <p class="field-hint">Theo project và website dùng thư mục này; tự đổi khi bạn thêm hoặc xóa chúng.</p>
      </div>

      <FormField v-slot="f" label="Tag" :error="tagError" :hint="`Enter hoặc dấu phẩy để thêm. Tối đa ${TAGS_MAX} tag.`">
        <div class="tag-input input" @click="($event.currentTarget as HTMLElement).querySelector('input')?.focus()">
          <span v-for="(t, i) in tags" :key="t" class="ftag">
            {{ t }}
            <button type="button" class="ftag-x" :aria-label="`Bỏ tag ${t}`" @click.stop="remove(i)">
              <AppIcon name="close" :size="12" />
            </button>
          </span>
          <input
            :id="f.id"
            v-model="draft"
            type="text"
            :maxlength="TAG_MAX + 1"
            autocomplete="off"
            spellcheck="false"
            data-autofocus
            :placeholder="tags.length ? '' : 'vd: khách A, production, cần sao lưu'"
            :aria-invalid="f.invalid || undefined"
            :aria-describedby="f.describedby"
            @keydown="onDraftKey"
            @input="onDraftInput"
          />
        </div>
      </FormField>
      <div v-if="suggestions.length" class="suggest">
        <span class="suggest-label">Đã dùng trong thư mục này:</span>
        <button v-for="t in suggestions" :key="t" type="button" class="ftag is-suggest" @click="add(t)">+ {{ t }}</button>
      </div>

      <FormField v-slot="f" label="Ghi chú" :hint="`${note.trim().length}/${NOTE_MAX} ký tự`">
        <textarea
          :id="f.id"
          v-model="note"
          class="input"
          rows="3"
          :maxlength="NOTE_MAX + 20"
          placeholder="vd: Code của shop, deploy bằng git pull mỗi thứ Sáu."
          :aria-describedby="f.describedby"
        />
      </FormField>
    </form>
    <template #footer>
      <BaseButton :disabled="busy" @click="close">Hủy</BaseButton>
      <BaseButton variant="primary" :loading="busy" @click="submit">Lưu</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.tag-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.tag-input {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  min-height: 38px;
  height: auto;
  padding: 4px 8px;
  cursor: text;
}
.tag-input input {
  flex: 1 1 120px;
  min-width: 120px;
  border: 0;
  outline: 0;
  background: none;
  color: inherit;
  font: inherit;
}
.ftag-x {
  display: inline-grid;
  place-items: center;
  margin: 0 -2px 0 2px;
  padding: 0;
  border: 0;
  border-radius: 2px;
  background: none;
  color: inherit;
  opacity: 0.7;
}
.ftag-x:hover {
  opacity: 1;
}
.suggest {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin: -6px 0 14px;
  font-size: var(--fs-sm);
  color: var(--text-3);
}
.ftag.is-suggest {
  border-style: dashed;
  cursor: pointer;
}
</style>
