<script setup lang="ts">
import { ref } from 'vue'
import type { RouteLocationRaw } from 'vue-router'
import { api } from '../../api'
import type { FileEntry } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { dateTime } from '../../utils/format'
import FileIcon from './FileIcon.vue'
import FreshBadge from './FreshBadge.vue'
import { freshKind } from './fresh'
import { useLabel } from './labels'
import { isImage, parentDir, shownPath, typeLabel } from './paths'
import { shortTime } from './times'

// One page of a folder as a grid (large icons, small previews of images) or
// as boxes (icon, name, size and time side by side). The page around it owns
// the selection, the menu and the keys, exactly as for the table; entries are
// found by data-path.
const props = defineProps<{
  /** null while the folder loads */
  items: FileEntry[] | null
  view: 'grid' | 'tiles'
  /** index of the first item in the whole folder */
  start: number
  selected: Set<string>
  cut: Set<string>
  /** the entry whose "⋮" menu is open */
  menuPath: string
  /** a search: say where each entry is */
  withDir: boolean
  now: number
  folderRoute: (dir: string) => RouteLocationRaw
  sizeOf: (e: FileEntry) => string
}>()
const emit = defineEmits<{
  toggle: [index: number, ev: MouseEvent]
  open: [entry: FileEntry]
  menu: [entry: FileEntry, ev: MouseEvent]
}>()

/** larger images show their icon: the server sends them whole */
const MAX_PREVIEW = 2 * 1024 * 1024
/** previews that could not be shown, by address */
const broken = ref(new Set<string>())

function preview(e: FileEntry): string {
  if (e.type !== 'file' || !isImage(e.name) || !e.size || e.size > MAX_PREVIEW) return ''
  const url = api.fileViewUrl(e.path, e.mtime)
  return broken.value.has(url) ? '' : url
}

function opens(e: FileEntry): boolean {
  return e.type === 'dir' || e.type === 'file'
}

function iconSize(): number {
  return props.view === 'grid' ? 56 : 36
}
</script>

<template>
  <ul class="fgrid" :class="`is-${view}`">
    <template v-if="!items">
      <li v-for="i in 12" :key="i" class="fbox"><SkeletonBlock :height="view === 'grid' ? '120px' : '40px'" /></li>
    </template>
    <li
      v-for="(e, i) in items ?? []"
      :key="e.path"
      class="fbox"
      :data-path="e.path"
      tabindex="-1"
      :class="{
        'is-selected': selected.has(e.path),
        'is-cut': cut.has(e.path),
        'is-menu': menuPath === e.path,
        'is-fresh': freshKind(e.path),
      }"
    >
      <input
        class="fbox-check"
        type="checkbox"
        :aria-label="`Chọn ${e.name}`"
        :checked="selected.has(e.path)"
        @click="emit('toggle', start + i, $event)"
      />
      <!-- the name beside it does the same, for the keyboard and screen readers -->
      <div class="fpic" :class="{ 'can-open': opens(e) }" aria-hidden="true" @click="opens(e) && emit('open', e)">
        <img
          v-if="preview(e)"
          :src="preview(e)"
          alt=""
          loading="lazy"
          decoding="async"
          draggable="false"
          @error="broken.add(preview(e))"
        />
        <FileIcon v-else :name="e.name" :type="e.type" :executable="e.executable" :size="iconSize()" />
      </div>
      <div class="ftext">
        <span class="sr-only">{{ typeLabel(e) }}:</span>
        <RouterLink v-if="e.type === 'dir'" class="fname" :to="folderRoute(e.path)" :title="e.name">{{ e.name }}</RouterLink>
        <button v-else-if="e.type === 'file'" type="button" class="fname" :title="e.name" @click="emit('open', e)">
          {{ e.name }}
        </button>
        <span v-else class="fname is-plain" :title="`${e.name} → ${e.link_target ?? ''}`">{{ e.name }}</span>
        <span class="fmeta">
          <template v-if="e.type !== 'dir' || sizeOf(e) !== '–'">{{ sizeOf(e) }}</template>
          <template v-else>Thư mục</template>
          <span :class="{ 'is-recent': shortTime(e.mtime, now).recent }" :title="dateTime(e.mtime)">
            · {{ shortTime(e.mtime, now, view === 'grid').text }}
          </span>
        </span>
        <span v-if="withDir" class="fmeta">{{ shownPath(parentDir(e.path)) }}</span>
        <span v-if="freshKind(e.path) || e.uses?.length || e.tags?.length" class="fmarks">
          <FreshBadge :path="e.path" />
          <span v-for="u in e.uses" :key="u.kind + u.name" :class="['ftag', `is-${u.kind}`]" :title="shownPath(u.path)">
            {{ useLabel(u) }}
          </span>
          <span v-for="t in e.tags" :key="t" class="ftag" :title="e.note">{{ t }}</span>
        </span>
      </div>
      <button
        type="button"
        class="icon-btn icon-btn-sm fbox-more"
        aria-haspopup="menu"
        :aria-expanded="menuPath === e.path"
        :aria-label="`Thao tác với ${e.name}`"
        @click="emit('menu', e, $event)"
      >
        <AppIcon name="more" />
      </button>
    </li>
  </ul>
</template>

<style scoped>
.fgrid {
  display: grid;
  gap: 10px;
  margin: 0;
  padding: 12px 16px 16px;
  list-style: none;
}
.fgrid.is-grid {
  grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
}
.fgrid.is-tiles {
  grid-template-columns: repeat(auto-fill, minmax(min(260px, 100%), 1fr));
}
.fbox {
  position: relative;
  min-width: 0;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--surface);
}
.fbox:hover {
  border-color: var(--border-strong);
}
.fbox:focus {
  outline: none;
}
.fbox:focus-visible {
  outline: 2px solid var(--focus);
  outline-offset: -1px;
}
.fbox.is-fresh {
  border-color: var(--ok-border);
}
.fbox.is-menu {
  background: var(--surface-2);
}
.fbox.is-selected {
  border-color: var(--accent);
  background: var(--accent-soft);
}
.fbox.is-cut .fpic,
.fbox.is-cut .ftext {
  opacity: 0.5;
}
.fbox-check {
  flex: none;
  width: 18px;
  height: 18px;
  margin: 0;
  accent-color: var(--accent-solid);
}
.fpic {
  display: grid;
  place-items: center;
  flex: none;
  overflow: hidden;
  border-radius: var(--radius-sm);
  color: var(--text-3);
}
.fpic.can-open {
  cursor: pointer;
}
.fpic > img:not(.file-icon) {
  width: 100%;
  height: 100%;
  object-fit: cover;
}
.ftext {
  display: grid;
  gap: 2px;
  min-width: 0;
}
.fname {
  display: -webkit-box;
  min-width: 0;
  padding: 0;
  overflow: hidden;
  border: 0;
  border-radius: 2px;
  background: none;
  color: var(--text);
  font: inherit;
  font-size: var(--fs-sm);
  font-weight: 500;
  text-align: inherit;
  text-decoration: none;
  overflow-wrap: anywhere;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  line-clamp: 2;
}
a.fname:hover,
button.fname:hover {
  color: var(--accent);
}
.fname.is-plain {
  font-weight: 400;
}
.fmeta {
  overflow: hidden;
  color: var(--text-3);
  font-size: var(--fs-xs);
  font-variant-numeric: tabular-nums;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.is-recent {
  color: var(--ok);
  font-weight: 600;
}
.fmarks {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  min-width: 0;
  margin-top: 2px;
}
.fmarks .ftag {
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* grid: picture on top, the tick and the menu over its corners */
.is-grid .fbox {
  padding: 8px;
  text-align: center;
}
.is-grid .fbox-check {
  position: absolute;
  top: 12px;
  left: 12px;
  z-index: 1;
}
.is-grid .fbox-more {
  position: absolute;
  top: 8px;
  right: 8px;
  z-index: 1;
  background: color-mix(in srgb, var(--surface) 80%, transparent);
}
.is-grid .fpic {
  height: 96px;
  margin-bottom: 8px;
  background: var(--surface-2);
}
.is-grid .fbox.is-selected .fpic {
  background: transparent;
}
.is-grid .fname {
  justify-self: center;
}
.is-grid .fmarks {
  justify-content: center;
}

/* boxes: everything on a line */
.is-tiles .fbox {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 6px 10px 12px;
}
.is-tiles .fpic {
  width: 44px;
  height: 44px;
}
.is-tiles .ftext {
  flex: 1;
}

@container page (max-width: 520px) {
  .fgrid {
    gap: 8px;
    padding: 10px 12px 12px;
  }
  .fgrid.is-grid {
    grid-template-columns: repeat(auto-fill, minmax(128px, 1fr));
  }
}
</style>
