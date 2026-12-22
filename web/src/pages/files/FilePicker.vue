<script setup lang="ts">
import { computed, nextTick, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { FileEntry } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { bytes } from '../../utils/format'
import { cleanPath, crumbs, FILE_ROOT, isInRoot, joinPath, nameError, shownPath } from './paths'
import FileIcon from './FileIcon.vue'

// A small browser over /api/files for choosing one file or one directory
// (the program of a project, a working directory, an extract target).
const props = withDefaults(
  defineProps<{
    open: boolean
    /** what may be picked */
    mode: 'file' | 'dir'
    /** directory to start in; anything outside the root starts at the root */
    start?: string
    title?: string
  }>(),
  { start: '' },
)
const emit = defineEmits<{ close: []; pick: [path: string] }>()

const path = ref(FILE_ROOT)
const entries = shallowRef<FileEntry[] | null>(null)
const error = ref('')
const selected = ref('')
let generation = 0

const trail = computed(() => crumbs(path.value))
const heading = computed(() => props.title ?? (props.mode === 'file' ? 'Chọn file' : 'Chọn thư mục'))

async function load(dir: string): Promise<void> {
  const mine = ++generation
  path.value = dir
  selected.value = ''
  entries.value = null
  error.value = ''
  try {
    const r = await api.files(dir === FILE_ROOT ? '' : dir)
    if (mine !== generation) return
    path.value = r.path || dir
    entries.value = r.entries
  } catch (e) {
    if (mine !== generation || isHandled(e)) return
    error.value = errorMessage(e)
    entries.value = []
  }
}

watch(
  () => props.open,
  (open) => {
    if (!open) return
    const start = cleanPath(props.start)
    void load(start && isInRoot(start) ? start : FILE_ROOT)
  },
  { immediate: true },
)

function activate(e: FileEntry): void {
  if (e.type === 'dir') void load(e.path)
  else if (props.mode === 'file') selected.value = e.path
}

function choose(e: FileEntry): void {
  if (e.type !== 'dir' && props.mode === 'file') emit('pick', e.path)
}

// ---- a new folder, made where the picker is and then opened ----

const making = ref(false)
const newName = ref('')
const newError = ref('')
const newBusy = ref(false)
const newInput = ref<HTMLInputElement | null>(null)
watch(
  () => props.open,
  () => (making.value = false),
)

async function startNew(): Promise<void> {
  making.value = true
  newName.value = ''
  newError.value = ''
  await nextTick()
  newInput.value?.focus()
}

async function makeDir(): Promise<void> {
  const name = newName.value.trim()
  newError.value = nameError(name)
  if (newError.value || newBusy.value) return
  newBusy.value = true
  try {
    const e = await api.fileMkdir(joinPath(path.value, name))
    making.value = false
    await load(e?.path || joinPath(path.value, name))
  } catch (e) {
    if (!isHandled(e)) newError.value = errorMessage(e)
  } finally {
    newBusy.value = false
  }
}

function confirm(): void {
  if (props.mode === 'dir') emit('pick', path.value)
  else if (selected.value) emit('pick', selected.value)
}
</script>

<template>
  <BaseModal :open="open" :title="heading" size="md" @close="emit('close')">
    <div class="picker-bar">
    <nav class="picker-crumbs" aria-label="Vị trí">
      <template v-for="(c, i) in trail" :key="c.path">
        <AppIcon v-if="i > 0" name="chevron-right" :size="14" />
        <button
          type="button"
          class="link"
          :aria-current="i === trail.length - 1 ? 'location' : undefined"
          @click="load(c.path)"
        >
          {{ c.label }}
        </button>
      </template>
    </nav>
    <BaseButton v-if="!making" size="sm" variant="ghost" @click="startNew">
      <template #icon><AppIcon name="plus" :size="14" /></template>
      Thư mục mới
    </BaseButton>
    </div>

    <form v-if="making" class="picker-new" novalidate @submit.prevent="makeDir">
      <AppIcon name="folder" :size="16" />
      <input ref="newInput" v-model="newName" class="input" :aria-invalid="!!newError || undefined"
        :aria-label="`Tên thư mục mới trong ${shownPath(path)}`" placeholder="Tên thư mục mới" autocomplete="off"
        spellcheck="false" @keydown.esc.stop.prevent="making = false" @input="newError = ''" />
      <BaseButton type="submit" size="sm" variant="primary" :loading="newBusy">Tạo</BaseButton>
      <BaseButton size="sm" variant="ghost" :disabled="newBusy" @click="making = false">Hủy</BaseButton>
    </form>
    <p v-if="making && newError" class="field-error" role="alert">{{ newError }}</p>

    <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>

    <div class="picker-list" :aria-busy="!entries">
      <div v-if="!entries" class="picker-loading" aria-hidden="true">
        <SkeletonBlock v-for="i in 5" :key="i" :width="`${80 - i * 9}%`" />
      </div>
      <p v-else-if="entries.length === 0 && !error" class="picker-empty">Thư mục này trống.</p>
      <ul v-else class="picker-items">
        <li v-for="e in entries" :key="e.path">
          <button
            type="button"
            class="picker-item"
            :class="{ 'is-selected': selected === e.path }"
            :disabled="mode === 'dir' && e.type !== 'dir'"
            :aria-pressed="mode === 'file' && e.type !== 'dir' ? selected === e.path : undefined"
            @click="activate(e)"
            @dblclick="choose(e)"
          >
            <FileIcon :name="e.name" :type="e.type" :executable="e.executable" />
            <span class="picker-name">{{ e.name }}</span>
            <span v-if="e.type === 'dir'" class="picker-meta"><AppIcon name="chevron-right" :size="14" /></span>
            <span v-else class="picker-meta">{{ bytes(e.size) }}</span>
          </button>
        </li>
      </ul>
    </div>

    <p class="picker-current">
      {{ mode === 'dir' ? 'Thư mục sẽ chọn:' : 'File sẽ chọn:' }}
      <code>{{ mode === 'dir' ? shownPath(path) : selected ? shownPath(selected) : '(chưa chọn)' }}</code>
    </p>

    <template #footer>
      <BaseButton @click="emit('close')">Huỷ</BaseButton>
      <BaseButton variant="primary" :disabled="mode === 'file' && !selected" @click="confirm">
        {{ mode === 'dir' ? 'Chọn thư mục này' : 'Chọn file này' }}
      </BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.picker-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.picker-new {
  display: flex;
  align-items: center;
  gap: 6px;
}
.picker-new > .icon {
  flex: none;
  color: var(--text-3);
}
.picker-new .input {
  flex: 1;
  min-width: 0;
}
.picker-crumbs {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 2px 4px;
  font-size: var(--fs-sm);
  color: var(--text-3);
}
.picker-crumbs .link[aria-current] {
  color: var(--text);
  font-weight: 600;
  text-decoration: none;
}
.picker-list {
  height: min(46vh, 340px);
  overflow-y: auto;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--surface);
}
.picker-loading {
  display: grid;
  gap: 12px;
  padding: 14px;
}
.picker-empty {
  padding: 24px 14px;
  font-size: var(--fs-sm);
  color: var(--text-2);
  text-align: center;
}
.picker-items {
  margin: 0;
  padding: 4px;
  list-style: none;
}
.picker-item {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 6px 8px;
  border: 0;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--text);
  font-size: var(--fs-sm);
  text-align: left;
}
.picker-item .icon {
  color: var(--text-3);
}
.picker-item:hover:not(:disabled) {
  background: var(--surface-3);
}
.picker-item.is-selected {
  background: var(--accent-soft);
  color: var(--accent);
}
.picker-item.is-selected .icon {
  color: var(--accent);
}
.picker-item:disabled {
  opacity: 0.5;
  cursor: default;
}
.picker-name {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}
.picker-meta {
  flex: none;
  font-size: var(--fs-xs);
  color: var(--text-3);
  font-variant-numeric: tabular-nums;
}
.picker-current {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.picker-current code {
  font-size: var(--fs-xs);
  color: var(--text);
  overflow-wrap: anywhere;
}
</style>
