<script setup lang="ts">
import { computed, defineAsyncComponent, onBeforeUnmount, ref, watch } from 'vue'
import { api } from '../../api'
import { ApiError, errorMessage, isHandled } from '../../api/http'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import { confirmDialog } from '../../state/confirm'
import { toast } from '../../state/toast'
import { bytes } from '../../utils/format'
import { baseName, shownPath } from './paths'

// The text editor: a window-filling dialog around CodeMirror (loaded on first
// use). Ctrl+S saves; a save is refused by the server when the file changed
// on disk since it was opened, and the user then chooses which version wins.
const props = defineProps<{ path: string }>()
const emit = defineEmits<{ close: []; saved: [path: string] }>()

const CodeEditor = defineAsyncComponent(() => import('./CodeEditor.vue'))
type EditorHandle = { getValue: () => string; markSaved: () => void; setValue: (text: string) => void; focus: () => void }

const editor = ref<EditorHandle | null>(null)
const open = computed(() => props.path !== '')
const filename = computed(() => baseName(props.path))

/** null while loading */
const doc = ref<string | null>(null)
const size = ref(0)
/** modification time the server reported for the text we hold; 0 = unknown, save without the check */
let mtimeMs = 0
const loadError = ref('')
/** why it cannot be edited here: not text, or too large */
const unsuitable = ref<'' | 'binary' | 'too_large'>('')
const dirty = ref(false)
const saving = ref(false)
const saveError = ref('')
const conflict = ref(false)
let generation = 0

async function load(): Promise<void> {
  const mine = ++generation
  const path = props.path
  doc.value = null
  loadError.value = ''
  unsuitable.value = ''
  saveError.value = ''
  conflict.value = false
  dirty.value = false
  try {
    const r = await api.fileRead(path)
    if (mine !== generation) return
    size.value = r.size
    mtimeMs = r.mtime_ms
    doc.value = r.content
  } catch (e) {
    if (mine !== generation) return
    if (isHandled(e)) emit('close')
    else if (e instanceof ApiError && (e.code === 'binary' || e.code === 'too_large')) unsuitable.value = e.code
    else loadError.value = errorMessage(e)
  }
}

watch(
  () => props.path,
  (path) => {
    if (path) void load()
    else generation++
  },
  { immediate: true },
)

async function save(force = false): Promise<void> {
  if (saving.value || doc.value === null || !editor.value) return
  if (!dirty.value && !force) return
  const path = props.path
  const content = editor.value.getValue()
  saving.value = true
  saveError.value = ''
  try {
    await api.fileWrite({ path, content, create: false, expect_mtime_ms: force ? 0 : mtimeMs })
    conflict.value = false
    editor.value?.markSaved()
    size.value = new Blob([content]).size
    emit('saved', path)
    toast.success(`Đã lưu ${baseName(path)}`)
    // The reply does not carry the new modification time in milliseconds:
    // read it back, so that the next save is checked against this one.
    try {
      const fresh = await api.fileRead(path)
      if (fresh.content === content) mtimeMs = fresh.mtime_ms
      else if (props.path === path) conflict.value = true
    } catch {
      mtimeMs = 0
    }
  } catch (e) {
    if (isHandled(e)) return
    if (e instanceof ApiError && e.code === 'conflict') conflict.value = true
    else saveError.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

/** Conflict, "take the version on disk": drops the edits made here. */
async function reload(): Promise<void> {
  if (saving.value) return
  saving.value = true
  try {
    const r = await api.fileRead(props.path)
    mtimeMs = r.mtime_ms
    size.value = r.size
    editor.value?.setValue(r.content)
    conflict.value = false
    saveError.value = ''
  } catch (e) {
    if (!isHandled(e)) saveError.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

async function close(): Promise<void> {
  if (saving.value) return
  if (dirty.value) {
    const ok = await confirmDialog({
      title: 'Đóng mà không lưu?',
      message: `“${filename.value}” có thay đổi chưa lưu. Đóng bây giờ sẽ mất các thay đổi đó.`,
      confirmText: 'Bỏ thay đổi và đóng',
      cancelText: 'Sửa tiếp',
      danger: true,
    })
    if (!ok) {
      editor.value?.focus()
      return
    }
  }
  emit('close')
}

// Ctrl+S / Cmd+S anywhere in the dialog (key events leave the editor's shadow root).
function onKeydown(e: KeyboardEvent): void {
  if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === 's') {
    e.preventDefault()
    void save()
  }
}

// Closing or reloading the tab with unsaved text asks first.
function onBeforeUnload(e: BeforeUnloadEvent): void {
  if (dirty.value) e.preventDefault()
}

watch(open, (isOpen) => {
  if (isOpen) {
    document.addEventListener('keydown', onKeydown)
    window.addEventListener('beforeunload', onBeforeUnload)
  } else {
    document.removeEventListener('keydown', onKeydown)
    window.removeEventListener('beforeunload', onBeforeUnload)
  }
}, { immediate: true })

onBeforeUnmount(() => {
  document.removeEventListener('keydown', onKeydown)
  window.removeEventListener('beforeunload', onBeforeUnload)
})
</script>

<template>
  <BaseModal
    :open="open"
    :title="dirty ? `● ${filename}` : filename"
    size="full"
    :dismissible="!saving"
    :close-on-backdrop="false"
    :close-on-esc="false"
    @close="close"
  >
    <div class="editor">
      <div v-if="conflict" class="editor-note">
        <AlertBox tone="warn">
          <p><strong>Tệp đã thay đổi trên máy chủ</strong> sau khi bạn mở nó. Chọn bản nào được giữ:</p>
          <div class="conflict-actions">
            <BaseButton size="sm" :disabled="saving" @click="reload">Tải lại từ máy chủ (bỏ bản đang sửa)</BaseButton>
            <BaseButton size="sm" variant="danger" :disabled="saving" @click="save(true)">Ghi đè bằng bản đang sửa</BaseButton>
          </div>
        </AlertBox>
      </div>
      <div v-else-if="saveError" class="editor-note">
        <AlertBox tone="danger">{{ saveError }}</AlertBox>
      </div>

      <EmptyState v-if="unsuitable" icon="file" :title="unsuitable === 'binary' ? 'Không phải tệp văn bản' : 'Tệp quá lớn để sửa ở đây'">
        {{
          unsuitable === 'binary'
            ? 'Tệp này chứa dữ liệu nhị phân nên không mở được trong trình soạn thảo.'
            : 'Trình soạn thảo chỉ mở tệp văn bản tối đa 2 MB.'
        }}
        Bạn có thể tải nó về máy.
        <template #actions>
          <a class="btn btn-secondary btn-md" :href="api.fileDownloadUrl(path)" download>
            <AppIcon name="download" :size="14" />
            Tải xuống
          </a>
        </template>
      </EmptyState>
      <EmptyState v-else-if="loadError" icon="alert" title="Không mở được tệp">
        {{ loadError }}
        <template #actions><BaseButton @click="load">Thử lại</BaseButton></template>
      </EmptyState>
      <div v-else-if="doc === null" class="editor-loading" role="status">
        <span class="spinner spinner-lg" aria-hidden="true" />
        <span class="sr-only">Đang mở tệp…</span>
      </div>
      <CodeEditor v-else ref="editor" :key="path" class="editor-code" :doc="doc" :filename="filename" @dirty="dirty = $event" />
    </div>

    <template #footer>
      <span class="editor-info">
        <code>{{ shownPath(path) }}</code>
        <template v-if="doc !== null">
          · {{ bytes(size) }} ·
          <span :class="{ 'is-dirty': dirty }">{{ dirty ? 'Chưa lưu' : 'Đã lưu' }}</span>
        </template>
      </span>
      <BaseButton :disabled="saving" @click="close">Đóng</BaseButton>
      <BaseButton variant="primary" :loading="saving" :disabled="doc === null || !dirty" title="Ctrl+S" @click="save()">
        Lưu
      </BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.editor {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 0;
  min-height: 0;
  margin: 0 -18px -18px;
  border-top: 1px solid var(--border);
}
.editor-note {
  padding: 10px 14px;
  border-bottom: 1px solid var(--border);
}
.conflict-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 8px;
}
.editor-code {
  flex: 1;
  min-height: 0;
}
.editor-loading {
  flex: 1;
  display: grid;
  place-items: center;
  color: var(--text-3);
}
.editor-info {
  flex: 1 1 200px;
  min-width: 0;
  margin-right: auto;
  align-self: center;
  font-size: var(--fs-xs);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}
.editor-info code {
  color: var(--text);
}
.editor-info .is-dirty {
  font-weight: 600;
  color: var(--warn);
}
</style>
