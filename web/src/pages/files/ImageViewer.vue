<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { api } from '../../api'
import type { FileEntry } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import { bytes, num } from '../../utils/format'
import { MAX_VIEW_BYTES } from './paths'

// Shows an image of the folder, and the others in it with ← and →. Fitted to
// the window; a click shows it at its real size. The server sends images
// only, under a policy that lets an SVG run nothing.
const props = defineProps<{ entry: FileEntry | null; images: FileEntry[] }>()
const emit = defineEmits<{ close: []; go: [entry: FileEntry]; edit: [entry: FileEntry] }>()

const index = computed(() => props.images.findIndex((e) => e.path === props.entry?.path))
const tooBig = computed(() => (props.entry?.size ?? 0) > MAX_VIEW_BYTES)
const src = computed(() => (props.entry && !tooBig.value ? api.fileViewUrl(props.entry.path, props.entry.mtime) : ''))
const isSvg = computed(() => /\.svg$/i.test(props.entry?.name ?? ''))

const actual = ref(false)
const failed = ref(false)
const loading = ref(false)
const dims = ref('')

watch(
  src,
  (s) => {
    actual.value = false
    failed.value = false
    dims.value = ''
    loading.value = !!s
  },
  { immediate: true },
)

function onLoad(ev: Event): void {
  const img = ev.target as HTMLImageElement
  loading.value = false
  // an SVG without a size of its own has none to tell
  dims.value = img.naturalWidth ? `${num(img.naturalWidth)} × ${num(img.naturalHeight)}` : ''
}
function onError(): void {
  loading.value = false
  failed.value = true
}

function step(d: number): void {
  const n = props.images.length
  if (n < 2 || index.value < 0) return
  emit('go', props.images[(index.value + d + n) % n])
}

function onKey(e: KeyboardEvent): void {
  if (e.ctrlKey || e.metaKey || e.altKey) return
  if (e.key === 'ArrowLeft') step(-1)
  else if (e.key === 'ArrowRight') step(1)
  else return
  e.preventDefault()
}
watch(
  () => !!props.entry,
  (open) => {
    if (open) window.addEventListener('keydown', onKey)
    else window.removeEventListener('keydown', onKey)
  },
  { immediate: true },
)
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))
</script>

<template>
  <BaseModal :open="!!entry" :title="entry?.name ?? ''" size="full" @close="emit('close')">
    <div v-if="entry" class="viewer">
      <div class="stage" :class="{ actual }">
        <p v-if="tooBig" class="msg">
          Ảnh nặng {{ bytes(entry.size) }}, quá {{ bytes(MAX_VIEW_BYTES) }} nên không mở ở đây. Hãy tải xuống để xem.
        </p>
        <p v-else-if="failed" class="msg">Không hiển thị được ảnh này: tệp có thể bị hỏng hoặc không phải ảnh.</p>
        <template v-else>
          <p v-if="loading" class="msg" role="status">Đang tải ảnh…</p>
          <button v-show="!loading" type="button" class="pic" :title="actual ? 'Thu vừa khung' : 'Xem kích thước thật'"
            @click="actual = !actual">
            <img :key="src" :src="src" :alt="entry.name" @load="onLoad" @error="onError" />
          </button>
        </template>
      </div>
      <button v-if="images.length > 1" type="button" class="nav prev" aria-label="Ảnh trước" title="Ảnh trước (←)" @click="step(-1)">
        <AppIcon class="flip" name="chevron-right" :size="18" />
      </button>
      <button v-if="images.length > 1" type="button" class="nav next" aria-label="Ảnh sau" title="Ảnh sau (→)" @click="step(1)">
        <AppIcon name="chevron-right" :size="18" />
      </button>
    </div>
    <template #footer>
      <span class="info">
        <template v-if="index >= 0 && images.length > 1">{{ index + 1 }}/{{ images.length }} · </template>
        <template v-if="dims">{{ dims }} · </template>{{ bytes(entry?.size ?? 0) }}
      </span>
      <BaseButton v-if="entry && isSvg" @click="emit('edit', entry)">
        <template #icon><AppIcon name="edit" :size="14" /></template>
        Sửa mã SVG
      </BaseButton>
      <a v-if="entry" class="btn btn-secondary btn-md" :href="api.fileDownloadUrl(entry.path)" download>
        <AppIcon name="download" :size="14" />
        Tải xuống
      </a>
    </template>
  </BaseModal>
</template>

<style scoped>
.viewer {
  position: relative;
  flex: 1;
  min-width: 0;
  min-height: 200px;
}
/* a checkerboard shows through transparent images, in both themes */
.stage {
  /* out of the flow: an image at its real size scrolls here and never
     widens the dialog */
  position: absolute;
  inset: 0;
  display: grid;
  place-items: center;
  overflow: auto;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: repeating-conic-gradient(var(--surface-2) 0 25%, var(--surface) 0 50%) 0 0 / 24px 24px;
}
.pic {
  display: grid;
  place-items: center;
  width: 100%;
  height: 100%;
  min-height: 0;
  padding: 12px;
  border: 0;
  background: none;
  cursor: zoom-in;
}
.pic img {
  max-width: 100%;
  max-height: 100%;
  min-width: 0;
  min-height: 0;
  object-fit: contain;
}
.actual .pic {
  width: max-content;
  height: max-content;
  cursor: zoom-out;
}
.actual .pic img {
  max-width: none;
  max-height: none;
}
.msg {
  max-width: 46ch;
  margin: 0;
  padding: 10px 14px;
  border-radius: var(--radius);
  background: var(--surface);
  color: var(--text-2);
  text-align: center;
}
.nav {
  position: absolute;
  top: 50%;
  display: grid;
  place-items: center;
  width: 40px;
  height: 40px;
  margin-top: -20px;
  border: 1px solid var(--border-strong);
  border-radius: 50%;
  background: var(--surface);
  color: var(--text);
  cursor: pointer;
}
.nav:hover {
  border-color: var(--accent);
  color: var(--accent);
}
.flip {
  transform: rotate(180deg);
}
.prev {
  left: 12px;
}
.next {
  right: 12px;
}
.info {
  margin-right: auto;
  color: var(--text-2);
  font-size: var(--fs-sm);
  font-variant-numeric: tabular-nums;
}
</style>
