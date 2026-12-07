<script setup lang="ts">
import { computed, defineAsyncComponent, reactive, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { ApiError, errorMessage, isHandled } from '../api/http'
import type { FileEntry, Project } from '../api/types'
import AlertBox from '../components/ui/AlertBox.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonRows from '../components/ui/SkeletonRows.vue'
import { confirmDialog } from '../state/confirm'
import { toast, toastError } from '../state/toast'
import { copyText } from '../utils/clipboard'
import { bytes, dateTime, num } from '../utils/format'
import { clearClipboard, clipboard, setClipboard } from './files/clipboard'
import FileArchiveDialog from './files/FileArchiveDialog.vue'
import FileDeleteDialog from './files/FileDeleteDialog.vue'
import FileEditor from './files/FileEditor.vue'
import FileNameDialog, { type NameKind } from './files/FileNameDialog.vue'
import FilePermDialog from './files/FilePermDialog.vue'
import FileRowMenu, { type RowAction } from './files/FileRowMenu.vue'
import FileTrashDialog from './files/FileTrashDialog.vue'
import {
  cleanPath,
  crumbs,
  entryIcon,
  FILE_ROOT,
  isArchive,
  isInRoot,
  parentDir,
  shownPath,
  TRASH_DAYS,
  typeLabel,
} from './files/paths'
import UploadQueue from './files/UploadQueue.vue'
import { enqueue, uploadDone } from './files/uploads'
import { ensureProjectDefaults, projectDefaults } from './projects/shared'

// Only needed for "Tạo Go project từ file này".
const ProjectCreateDialog = defineAsyncComponent(() => import('./projects/ProjectCreateDialog.vue'))

const route = useRoute()
const router = useRouter()

// ---- where we are: ?path= (the folder) and ?q= (a search below it) ----

const path = computed(() => {
  const q = route.query.path
  const p = cleanPath(typeof q === 'string' ? q : '')
  return p && isInRoot(p) ? p : FILE_ROOT
})
const query = computed(() => (typeof route.query.q === 'string' ? route.query.q.trim() : ''))
const trail = computed(() => crumbs(path.value))

function folderRoute(dir: string, q = ''): { name: string; query: Record<string, string> } {
  const out: Record<string, string> = {}
  if (dir !== FILE_ROOT) out.path = dir
  if (q) out.q = q
  return { name: 'files', query: out }
}

// ---- listing ----

const entries = shallowRef<FileEntry[] | null>(null)
const truncated = ref(false)
const error = ref('')
const loading = ref(false)
/** sizes asked for with "Dung lượng", by path */
const dirSizes = ref<Record<string, string>>({})
let generation = 0

async function load(): Promise<void> {
  const mine = ++generation
  const dir = path.value
  const q = query.value
  loading.value = true
  try {
    const r = q ? await api.fileSearch(dir, q) : await api.files(dir === FILE_ROOT ? '' : dir)
    if (mine !== generation) return
    entries.value = r.entries
    truncated.value = r.truncated
    error.value = ''
    // keep only what is still there
    const present = new Set(r.entries.map((e) => e.path))
    for (const p of selected.value) if (!present.has(p)) selected.value.delete(p)
  } catch (e) {
    if (mine !== generation || isHandled(e)) return
    if (entries.value) toastError(e)
    else error.value = errorMessage(e)
  } finally {
    if (mine === generation) loading.value = false
  }
}

// ---- sorting (folders always first) ----

type SortKey = 'name' | 'size' | 'mode' | 'mtime'
const sort = reactive({ key: 'name' as SortKey, asc: true })
const byName = new Intl.Collator('vi', { numeric: true, sensitivity: 'base' })

function sortBy(key: SortKey): void {
  if (sort.key === key) sort.asc = !sort.asc
  else {
    sort.key = key
    // names and modes read best ascending, sizes and dates largest/newest first
    sort.asc = key === 'name' || key === 'mode'
  }
}

function ariaSort(key: SortKey): 'ascending' | 'descending' | 'none' {
  return sort.key !== key ? 'none' : sort.asc ? 'ascending' : 'descending'
}

const sorted = computed(() => {
  const list = [...(entries.value ?? [])]
  const dirFirst = (e: FileEntry): number => (e.type === 'dir' ? 0 : 1)
  const sign = sort.asc ? 1 : -1
  return list.sort((a, b) => {
    const d = dirFirst(a) - dirFirst(b)
    if (d) return d
    let c = 0
    if (sort.key === 'size') c = a.size - b.size
    else if (sort.key === 'mtime') c = a.mtime - b.mtime
    else if (sort.key === 'mode') c = a.mode.localeCompare(b.mode) || a.owner.localeCompare(b.owner)
    return (c || byName.compare(a.name, b.name)) * sign
  })
})

// ---- selection ----

const selected = ref(new Set<string>())
/** row the last tick was made on, for shift-click ranges */
let anchorIndex = -1

const chosen = computed(() => sorted.value.filter((e) => selected.value.has(e.path)))
const allSelected = computed(() => sorted.value.length > 0 && chosen.value.length === sorted.value.length)

function toggleAll(): void {
  if (allSelected.value) selected.value.clear()
  else for (const e of sorted.value) selected.value.add(e.path)
}

function toggle(index: number, ev: MouseEvent): void {
  const on = (ev.target as HTMLInputElement).checked
  const from = ev.shiftKey && anchorIndex >= 0 ? Math.min(anchorIndex, index) : index
  const to = ev.shiftKey && anchorIndex >= 0 ? Math.max(anchorIndex, index) : index
  for (let i = from; i <= to; i++) {
    const p = sorted.value[i]?.path
    if (!p) continue
    if (on) selected.value.add(p)
    else selected.value.delete(p)
  }
  anchorIndex = index
}

// ---- search ----

const searchText = ref('')

function search(): void {
  void router.push(folderRoute(path.value, searchText.value.trim()))
}

function clearSearch(): void {
  searchText.value = ''
  void router.push(folderRoute(path.value))
}

// ---- opening things ----

const editing = ref('')

function openEntry(e: FileEntry): void {
  if (e.type === 'dir') void router.push(folderRoute(e.path))
  else if (isArchive(e.name)) startArchive('extract', [e])
  else editing.value = e.path
}

function onSaved(saved: string): void {
  if (parentDir(saved) === path.value || query.value) void load()
}

// ---- dialogs ----

const naming = reactive({ open: false, kind: 'mkdir' as NameKind, entry: null as FileEntry | null })
const deleting = reactive({ open: false, entries: [] as FileEntry[], permanent: false })
const archiving = reactive({ open: false, mode: 'compress' as 'compress' | 'extract', entries: [] as FileEntry[] })
const perms = reactive({ open: false, entry: null as FileEntry | null })
const trashOpen = ref(false)

function startNaming(kind: NameKind, entry: FileEntry | null = null): void {
  Object.assign(naming, { open: true, kind, entry })
}

function onNamed(entry: FileEntry, kind: NameKind): void {
  naming.open = false
  toast.success(kind === 'mkdir' ? `Đã tạo thư mục ${entry.name}` : kind === 'newfile' ? `Đã tạo ${entry.name}` : `Đã đổi tên thành ${entry.name}`)
  void load()
  // a new file is there to be written
  if (kind === 'newfile') editing.value = entry.path
}

function startDelete(list: FileEntry[], permanent: boolean): void {
  if (list.length) Object.assign(deleting, { open: true, entries: list, permanent })
}

function onDeleted(permanent: boolean): void {
  const n = deleting.entries.length
  deleting.open = false
  toast.success(permanent ? `Đã xóa vĩnh viễn ${n} mục` : `Đã chuyển ${n} mục vào thùng rác`)
  selected.value.clear()
  void load()
}

function startArchive(mode: 'compress' | 'extract', list: FileEntry[]): void {
  if (list.length) Object.assign(archiving, { open: true, mode, entries: list })
}

function onArchived(message: string): void {
  archiving.open = false
  toast.success(message)
  selected.value.clear()
  void load()
}

function onPermsDone(): void {
  perms.open = false
  toast.success('Đã cập nhật quyền')
  void load()
}

// ---- copy / cut / paste ----

function pickUp(mode: 'copy' | 'cut'): void {
  const paths = chosen.value.map((e) => e.path)
  if (!paths.length) return
  setClipboard(mode, paths)
  selected.value.clear()
  toast.info(`${mode === 'copy' ? 'Đã chép' : 'Đã cắt'} ${paths.length} mục. Mở thư mục đích rồi bấm “Dán”.`)
}

const pasting = ref(false)

async function paste(): Promise<void> {
  if (pasting.value || !clipboard.paths.length) return
  const { mode, paths } = clipboard
  const dest = path.value
  const run = (overwrite: boolean): Promise<unknown> =>
    mode === 'cut' ? api.fileMove(paths, dest, overwrite) : api.fileCopy(paths, dest, overwrite)
  pasting.value = true
  try {
    try {
      await run(false)
    } catch (e) {
      if (!(e instanceof ApiError) || e.code !== 'exists') throw e
      const ok = await confirmDialog({
        title: 'Đã có mục cùng tên',
        message: `${e.message} Ghi đè các mục trùng tên trong ${shownPath(dest)}?`,
        confirmText: 'Ghi đè',
        danger: true,
      })
      if (!ok) return
      await run(true)
    }
    toast.success(`${mode === 'cut' ? 'Đã chuyển' : 'Đã sao chép'} ${paths.length} mục vào ${shownPath(dest)}`)
    if (mode === 'cut') clearClipboard()
    void load()
  } catch (e) {
    toastError(e)
  } finally {
    pasting.value = false
  }
}

const cutPaths = computed(() => new Set(clipboard.mode === 'cut' ? clipboard.paths : []))

// ---- download: plain link navigation, the browser sends the session cookie ----

function download(list: FileEntry[]): void {
  list.forEach((e, i) => {
    window.setTimeout(() => {
      const a = document.createElement('a')
      a.href = api.fileDownloadUrl(e.path)
      a.download = ''
      a.className = 'sr-only'
      document.body.appendChild(a)
      a.click()
      a.remove()
    }, i * 400)
  })
}

// ---- upload: picker, or files dropped on the table ----

const picker = ref<HTMLInputElement | null>(null)
const dropping = ref(false)
let dragDepth = 0

function onPicked(e: Event): void {
  const el = e.target as HTMLInputElement
  enqueue(path.value, Array.from(el.files ?? []))
  el.value = ''
}

function hasFiles(e: DragEvent): boolean {
  return !!e.dataTransfer && Array.from(e.dataTransfer.types).includes('Files')
}

function onDragEnter(e: DragEvent): void {
  if (!hasFiles(e)) return
  dragDepth++
  dropping.value = true
}

function onDragLeave(): void {
  dragDepth = Math.max(0, dragDepth - 1)
  if (dragDepth === 0) dropping.value = false
}

function onDrop(e: DragEvent): void {
  dragDepth = 0
  dropping.value = false
  const dt = e.dataTransfer
  if (!dt) return
  // folders cannot be read as files: leave them out and say so
  const files: File[] = []
  let folders = 0
  for (const item of Array.from(dt.items)) {
    if (item.kind !== 'file') continue
    if (item.webkitGetAsEntry?.()?.isDirectory) {
      folders++
      continue
    }
    const file = item.getAsFile()
    if (file) files.push(file)
  }
  if (folders) toast.info('Chưa tải được cả thư mục: hãy nén thành .zip, tải lên rồi “Giải nén”.')
  enqueue(path.value, files)
}

watch(
  () => uploadDone.tick,
  () => {
    if (uploadDone.dir === path.value && !query.value) void load()
  },
)

// ---- the "⋮" menu of a row ----

const menuEntry = shallowRef<FileEntry | null>(null)
const menuAnchor = shallowRef<HTMLElement | null>(null)

function toggleMenu(e: FileEntry, ev: MouseEvent): void {
  if (menuEntry.value?.path === e.path) {
    closeMenu(false)
    return
  }
  menuAnchor.value = ev.currentTarget as HTMLElement
  menuEntry.value = e
}

function closeMenu(returnFocus: boolean): void {
  const anchor = menuAnchor.value
  menuEntry.value = null
  menuAnchor.value = null
  if (returnFocus) anchor?.focus()
}

async function showSize(e: FileEntry): Promise<void> {
  dirSizes.value = { ...dirSizes.value, [e.path]: 'đang tính…' }
  try {
    const r = await api.fileSize(e.path)
    const label = `${r.partial ? '≥ ' : ''}${bytes(r.bytes)}`
    dirSizes.value = { ...dirSizes.value, [e.path]: label }
    toast.info(
      `${e.name}: ${label} trong ${num(r.files)} tệp, ${num(r.dirs)} thư mục${r.partial ? ' (thư mục quá lớn, mới đếm một phần)' : ''}`,
    )
  } catch (err) {
    const rest = { ...dirSizes.value }
    delete rest[e.path]
    dirSizes.value = rest
    toastError(err)
  }
}

// "Tạo Go project từ file này": the create dialog, with the program filled in.
const projectExec = ref('')

async function startProject(e: FileEntry): Promise<void> {
  await ensureProjectDefaults()
  if (!projectDefaults.value) {
    toast.error('Không tải được thông tin để tạo project. Hãy thử lại.')
    return
  }
  projectExec.value = e.path
}

function onProjectCreated(p: Project): void {
  projectExec.value = ''
  toast.success(`Đã tạo project ${p.name}`)
  void router.push({ name: 'project-detail', params: { name: p.name } })
}

async function onMenuPick(action: RowAction, e: FileEntry): Promise<void> {
  closeMenu(false)
  switch (action) {
    case 'open':
      if (e.type === 'dir') void router.push(folderRoute(e.path))
      else editing.value = e.path
      break
    case 'rename':
      startNaming('rename', e)
      break
    case 'copypath':
      if (await copyText(e.path)) toast.success('Đã chép đường dẫn')
      else toast.error('Không chép được đường dẫn')
      break
    case 'perms':
      Object.assign(perms, { open: true, entry: e })
      break
    case 'extract':
      startArchive('extract', [e])
      break
    case 'size':
      void showSize(e)
      break
    case 'download':
      download([e])
      break
    case 'project':
      void startProject(e)
      break
    case 'delete':
      startDelete([e], false)
      break
  }
}

function sizeOf(e: FileEntry): string {
  return e.type === 'dir' ? (dirSizes.value[e.path] ?? '–') : bytes(e.size)
}

// A new folder or search: start clean. (The watcher also fires while the
// router leaves this page, with an empty query; nothing to load then.)
watch(
  [path, query],
  () => {
    if (route.name !== 'files') return
    entries.value = null
    error.value = ''
    selected.value.clear()
    anchorIndex = -1
    dirSizes.value = {}
    closeMenu(false)
    searchText.value = query.value
    void load()
  },
  { immediate: true, flush: 'post' },
)
</script>

<template>
  <div class="page">
    <PageHeader
      title="File"
      :description="`Các tệp nằm trong ${FILE_ROOT}. “Xóa” chuyển mục vào thùng rác (giữ ${TRASH_DAYS} ngày).`"
    >
      <BaseButton @click="trashOpen = true">
        <template #icon><AppIcon name="trash" :size="14" /></template>
        Thùng rác
      </BaseButton>
    </PageHeader>

    <UploadQueue />

    <section
      class="card fcard"
      :class="{ 'is-drop': dropping }"
      aria-label="Trình quản lý tệp"
      @dragenter.prevent="onDragEnter"
      @dragover.prevent
      @dragleave="onDragLeave"
      @drop.prevent="onDrop"
    >
      <!-- where we are -->
      <nav class="crumbs" aria-label="Vị trí">
        <AppIcon name="folder" :size="16" />
        <template v-for="(c, i) in trail" :key="c.path">
          <AppIcon v-if="i > 0" class="crumb-sep" name="chevron-right" :size="14" />
          <span v-if="i === trail.length - 1 && !query" class="crumb is-here" aria-current="page">{{ c.label }}</span>
          <RouterLink v-else class="crumb" :to="folderRoute(c.path)">{{ c.label }}</RouterLink>
        </template>
      </nav>

      <div class="toolbar">
        <div class="tools">
          <input ref="picker" class="sr-only" type="file" multiple tabindex="-1" aria-hidden="true" @change="onPicked" />
          <BaseButton variant="primary" @click="picker?.click()">
            <template #icon><AppIcon name="upload" :size="14" /></template>
            Tải lên
          </BaseButton>
          <BaseButton @click="startNaming('mkdir')">
            <template #icon><AppIcon name="folder" :size="14" /></template>
            Thư mục mới
          </BaseButton>
          <BaseButton @click="startNaming('newfile')">
            <template #icon><AppIcon name="file" :size="14" /></template>
            File mới
          </BaseButton>
          <BaseButton :loading="loading && !!entries" @click="load">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Làm mới
          </BaseButton>
          <template v-if="clipboard.paths.length">
            <BaseButton :loading="pasting" @click="paste">
              <template #icon><AppIcon name="paste" :size="14" /></template>
              Dán ({{ clipboard.paths.length }})
            </BaseButton>
            <BaseButton variant="ghost" :disabled="pasting" @click="clearClipboard">
              Bỏ {{ clipboard.mode === 'cut' ? 'cắt' : 'chép' }}
            </BaseButton>
          </template>
        </div>
        <form class="search" role="search" @submit.prevent="search">
          <AppIcon name="search" />
          <label class="sr-only" for="file-q">Tìm tệp theo tên trong thư mục này và các thư mục con</label>
          <input
            id="file-q"
            v-model="searchText"
            class="input"
            type="search"
            placeholder="Tìm theo tên trong thư mục này…"
            autocomplete="off"
            spellcheck="false"
          />
        </form>
      </div>

      <!-- actions on the ticked rows -->
      <div v-if="chosen.length" class="selbar" role="group" aria-label="Thao tác với các mục đã chọn">
        <span class="selbar-count">Đã chọn {{ chosen.length }} mục</span>
        <BaseButton size="sm" @click="pickUp('copy')">
          <template #icon><AppIcon name="copy" :size="14" /></template>
          Sao chép
        </BaseButton>
        <BaseButton size="sm" @click="pickUp('cut')">
          <template #icon><AppIcon name="cut" :size="14" /></template>
          Cắt
        </BaseButton>
        <BaseButton size="sm" @click="startArchive('compress', chosen)">
          <template #icon><AppIcon name="archive" :size="14" /></template>
          Nén
        </BaseButton>
        <BaseButton size="sm" @click="download(chosen)">
          <template #icon><AppIcon name="download" :size="14" /></template>
          Tải xuống
        </BaseButton>
        <BaseButton
          size="sm"
          title="Giữ Shift khi bấm để xóa vĩnh viễn"
          @click="startDelete(chosen, ($event as MouseEvent).shiftKey)"
        >
          <template #icon><AppIcon name="trash" :size="14" /></template>
          Xóa
        </BaseButton>
        <BaseButton size="sm" variant="ghost" @click="selected.clear()">Bỏ chọn</BaseButton>
      </div>

      <div v-if="query" class="notice">
        <span>
          Kết quả tìm “<strong>{{ query }}</strong
          >” trong {{ shownPath(path) }}<template v-if="entries">: {{ entries.length }} mục</template>
        </span>
        <BaseButton size="sm" @click="clearSearch">Đóng tìm kiếm</BaseButton>
      </div>
      <AlertBox v-if="truncated" tone="warn" class="notice-alert">
        {{
          query
            ? 'Có nhiều kết quả hơn số được hiển thị (tối đa 500). Hãy tìm cụ thể hơn.'
            : 'Thư mục có nhiều mục hơn số được hiển thị (tối đa 5.000).'
        }}
      </AlertBox>

      <EmptyState v-if="!entries && error" icon="alert" title="Không mở được thư mục">
        {{ error }}
        <template #actions>
          <BaseButton @click="load">Thử lại</BaseButton>
          <RouterLink v-if="path !== FILE_ROOT" class="btn btn-secondary btn-md" :to="folderRoute(FILE_ROOT)">Về wwwroot</RouterLink>
        </template>
      </EmptyState>
      <EmptyState v-else-if="entries && entries.length === 0" :icon="query ? 'search' : 'folder'" :title="query ? 'Không tìm thấy mục nào' : 'Thư mục trống'">
        {{
          query
            ? `Không có tệp hay thư mục nào có tên chứa “${query}”.`
            : 'Kéo thả tệp vào đây, hoặc dùng “Tải lên”, “Thư mục mới”, “File mới”.'
        }}
      </EmptyState>

      <div v-else class="table-wrap" :class="{ 'is-refreshing': loading && !!entries }" :aria-busy="loading">
        <table class="table ftable">
          <thead>
            <tr>
              <th scope="col" class="col-check">
                <input
                  type="checkbox"
                  aria-label="Chọn tất cả"
                  :checked="allSelected"
                  :indeterminate.prop="chosen.length > 0 && !allSelected"
                  :disabled="!entries"
                  @change="toggleAll"
                />
              </th>
              <th scope="col" :aria-sort="ariaSort('name')">
                <button type="button" class="sort" @click="sortBy('name')">
                  Tên
                  <AppIcon v-if="sort.key === 'name'" :name="sort.asc ? 'arrow-up' : 'arrow-down'" :size="12" />
                </button>
              </th>
              <th scope="col" class="is-num" :aria-sort="ariaSort('size')">
                <button type="button" class="sort" @click="sortBy('size')">
                  Kích thước
                  <AppIcon v-if="sort.key === 'size'" :name="sort.asc ? 'arrow-up' : 'arrow-down'" :size="12" />
                </button>
              </th>
              <th scope="col" class="col-perm" :aria-sort="ariaSort('mode')">
                <button type="button" class="sort" @click="sortBy('mode')">
                  Quyền
                  <AppIcon v-if="sort.key === 'mode'" :name="sort.asc ? 'arrow-up' : 'arrow-down'" :size="12" />
                </button>
              </th>
              <th scope="col" class="col-time" :aria-sort="ariaSort('mtime')">
                <button type="button" class="sort" @click="sortBy('mtime')">
                  Sửa lúc
                  <AppIcon v-if="sort.key === 'mtime'" :name="sort.asc ? 'arrow-up' : 'arrow-down'" :size="12" />
                </button>
              </th>
              <th scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
            </tr>
          </thead>
          <tbody>
            <template v-if="entries">
              <tr
                v-for="(e, i) in sorted"
                :key="e.path"
                :class="{ 'is-selected': selected.has(e.path), 'is-cut': cutPaths.has(e.path) }"
              >
                <td class="col-check">
                  <input
                    type="checkbox"
                    :aria-label="`Chọn ${e.name}`"
                    :checked="selected.has(e.path)"
                    @click="toggle(i, $event)"
                  />
                </td>
                <td class="col-name">
                  <span class="fname-row">
                    <AppIcon :name="entryIcon(e)" :size="16" :class="`ficon is-${e.type}`" />
                    <span class="sr-only">{{ typeLabel(e) }}:</span>
                    <RouterLink v-if="e.type === 'dir'" class="fname" :to="folderRoute(e.path)">{{ e.name }}</RouterLink>
                    <button v-else-if="e.type === 'file'" type="button" class="fname" @click="openEntry(e)">
                      {{ e.name }}
                    </button>
                    <span v-else class="fname is-plain">{{ e.name }}</span>
                  </span>
                  <span v-if="e.link_target" class="cell-sub fsub">→ {{ e.link_target }}</span>
                  <span v-if="query" class="cell-sub fsub">{{ shownPath(parentDir(e.path)) }}</span>
                </td>
                <td class="is-num">{{ sizeOf(e) }}</td>
                <td class="col-perm" :title="e.mode">
                  <span class="fperm">{{ e.perm }}</span>
                  <span class="cell-sub">{{ e.owner }}:{{ e.group }}</span>
                </td>
                <td class="col-time is-nowrap is-num-left">{{ dateTime(e.mtime) }}</td>
                <td class="is-action">
                  <button
                    type="button"
                    class="icon-btn icon-btn-sm"
                    aria-haspopup="menu"
                    :aria-expanded="menuEntry?.path === e.path"
                    :aria-label="`Thao tác với ${e.name}`"
                    @click="toggleMenu(e, $event)"
                  >
                    <AppIcon name="more" />
                  </button>
                </td>
              </tr>
            </template>
            <SkeletonRows v-else :cols="6" :rows="8" />
          </tbody>
        </table>
      </div>

      <div v-if="dropping" class="drop-veil" aria-hidden="true">
        <AppIcon name="upload" :size="24" />
        Thả tệp để tải lên {{ shownPath(path) }}
      </div>
    </section>

    <FileRowMenu :entry="menuEntry" :anchor="menuAnchor" @close="closeMenu" @pick="onMenuPick" />

    <FileNameDialog
      :open="naming.open"
      :kind="naming.kind"
      :dir="path"
      :entry="naming.entry"
      @close="naming.open = false"
      @done="onNamed"
    />
    <FileDeleteDialog
      :open="deleting.open"
      :entries="deleting.entries"
      :permanent="deleting.permanent"
      @close="deleting.open = false"
      @done="onDeleted"
    />
    <FileArchiveDialog
      :open="archiving.open"
      :mode="archiving.mode"
      :entries="archiving.entries"
      :dir="path"
      @close="archiving.open = false"
      @done="onArchived"
    />
    <FilePermDialog :open="perms.open" :entry="perms.entry" @close="perms.open = false" @done="onPermsDone" />
    <FileTrashDialog :open="trashOpen" @close="trashOpen = false" @restored="load" />
    <FileEditor :path="editing" @close="editing = ''" @saved="onSaved" />
    <ProjectCreateDialog
      v-if="projectDefaults && projectExec"
      open
      :defaults="projectDefaults"
      :exec="projectExec"
      @close="projectExec = ''"
      @created="onProjectCreated"
    />
  </div>
</template>

<style scoped>
.fcard {
  position: relative;
}
.fcard.is-drop {
  border-color: var(--accent);
}
.drop-veil {
  position: absolute;
  inset: 0;
  z-index: 2;
  display: grid;
  place-content: center;
  justify-items: center;
  gap: 8px;
  border-radius: var(--radius-lg);
  background: color-mix(in srgb, var(--accent-soft) 88%, var(--surface));
  color: var(--accent);
  font-weight: 600;
  pointer-events: none;
}

.crumbs {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 2px 4px;
  padding: 10px 16px;
  border-bottom: 1px solid var(--border);
  font-size: var(--fs-sm);
  color: var(--text-3);
}
.crumb {
  padding: 1px 4px;
  border-radius: var(--radius-sm);
  font-family: var(--font-mono);
  color: var(--accent);
  text-decoration: none;
  overflow-wrap: anywhere;
}
.crumb:hover {
  text-decoration: underline;
}
.crumb.is-here {
  font-weight: 600;
  color: var(--text);
}

.tools {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.selbar,
.notice {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 8px;
  padding: 8px 16px;
  border-bottom: 1px solid var(--border);
  background: var(--accent-soft);
  font-size: var(--fs-sm);
}
.selbar-count {
  margin-right: 6px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.notice {
  justify-content: space-between;
  background: var(--surface-2);
  color: var(--text-2);
  overflow-wrap: anywhere;
}
.notice strong {
  color: var(--text);
}
.notice-alert {
  margin: 12px 16px;
}

.ftable .col-check {
  width: 1%;
  padding-right: 4px;
}
.ftable .col-check input {
  display: block;
  width: 16px;
  height: 16px;
  margin: 0;
  accent-color: var(--accent-solid);
}
.sort {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 0;
  border: 0;
  border-radius: 2px;
  background: none;
  color: inherit;
  font: inherit;
}
.sort:hover {
  color: var(--text);
}
.ftable tr.is-selected td {
  background: var(--accent-soft);
}
.ftable tr.is-cut .col-name {
  opacity: 0.5;
}
.fname-row {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  min-width: 0;
}
.ficon {
  margin-top: 1px;
  color: var(--text-3);
}
.ficon.is-dir {
  color: var(--accent);
}
.fname {
  min-width: 0;
  padding: 0;
  border: 0;
  border-radius: 2px;
  background: none;
  color: var(--text);
  font: inherit;
  font-weight: 500;
  text-align: left;
  text-decoration: none;
  overflow-wrap: anywhere;
}
a.fname:hover,
button.fname:hover {
  color: var(--accent);
  text-decoration: underline;
  text-underline-offset: 2px;
}
.fname.is-plain {
  font-weight: 400;
}
.fsub {
  margin-left: 24px;
  overflow-wrap: anywhere;
}
.fperm {
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  white-space: nowrap;
}
.col-name {
  min-width: 160px;
}

/* Narrow content column: name, size and the menu stay; the rest is in "Phân quyền". */
@container page (max-width: 720px) {
  .col-perm {
    display: none;
  }
}
@container page (max-width: 520px) {
  .col-time {
    display: none;
  }
}
</style>
