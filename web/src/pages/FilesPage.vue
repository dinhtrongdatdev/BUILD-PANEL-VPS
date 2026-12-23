<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onBeforeUnmount, reactive, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { ApiError, errorMessage, isHandled } from '../api/http'
import type { FileEntry, FileMade, Project } from '../api/types'
import AlertBox from '../components/ui/AlertBox.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import ContextMenu, { type MenuAt } from '../components/ui/ContextMenu.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonRows from '../components/ui/SkeletonRows.vue'
import { useNow } from '../composables/useNow'
import { confirmDialog } from '../state/confirm'
import { toast, toastError } from '../state/toast'
import { copyText } from '../utils/clipboard'
import { bytes, dateTime, nowSec, num } from '../utils/format'
import { clearClipboard, clipboard, setClipboard } from './files/clipboard'
import FileArchiveDialog from './files/FileArchiveDialog.vue'
import FileDeleteDialog from './files/FileDeleteDialog.vue'
import FileEditor from './files/FileEditor.vue'
import FileGrid from './files/FileGrid.vue'
import FileNameDialog, { type NameKind } from './files/FileNameDialog.vue'
import FileLabelDialog from './files/FileLabelDialog.vue'
import FilePermDialog from './files/FilePermDialog.vue'
import FileTrashDialog from './files/FileTrashDialog.vue'
import { clearFresh, expireFresh, type FreshKind, freshKind, markFresh, moveFresh } from './files/fresh'
import FreshBadge from './files/FreshBadge.vue'
import {
  entryMenu,
  type FileAction,
  folderMenu,
  hasTextSelection,
  isTypingTarget,
  keyCommand,
} from './files/menu'
import {
  baseName,
  cleanPath,
  crumbs,
  FILE_ROOT,
  isArchive,
  isImage,
  isInRoot,
  joinPath,
  parentDir,
  shownPath,
  TRASH_DAYS,
  typedPath,
  typeLabel,
} from './files/paths'
import { useLabel } from './files/labels'
import FileIcon from './files/FileIcon.vue'
import ImageViewer from './files/ImageViewer.vue'
import { shortTime } from './files/times'
import UploadQueue from './files/UploadQueue.vue'
import { enqueue, uploadDone } from './files/uploads'
import { fileView, PAGE_SIZES, pageSize, VIEWS } from './files/view'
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

// ---- the location bar: click its empty space (or the pencil) to type a path ----

const typing = ref(false)
const typed = ref('')
const typedError = ref('')
const locInput = ref<HTMLInputElement | null>(null)

async function startTyping(): Promise<void> {
  typed.value = path.value
  typedError.value = ''
  typing.value = true
  await nextTick()
  locInput.value?.focus()
  locInput.value?.select()
}

function onCrumbsClick(e: MouseEvent): void {
  // a click on a folder name follows its link; anywhere else edits the path
  if (!(e.target as HTMLElement).closest('a, button')) void startTyping()
}

function stopTyping(): void {
  typing.value = false
  typedError.value = ''
}

async function goTyped(): Promise<void> {
  const p = typedPath(typed.value)
  if (!p) {
    typedError.value = `Chỉ mở được thư mục trong ${FILE_ROOT}.`
    return
  }
  stopTyping()
  if (p !== path.value || query.value) await router.push(folderRoute(p))
}

// ---- listing ----

const entries = shallowRef<FileEntry[] | null>(null)
const truncated = ref(false)
const error = ref('')
const loading = ref(false)
/** sizes asked for with "Dung lượng", by path */
const dirSizes = ref<Record<string, string>>({})
let generation = 0
const now = useNow()
/** once `dir` has been listed: tick these, or go to the page this one is on */
let afterLoad: { dir: string; select?: string[]; reveal?: string } | null = null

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
    now.value = nowSec()
    expireFresh()
    const next = afterLoad
    if (next && next.dir === dir && !q) {
      if (next.select) selected.value = new Set(next.select.filter((p) => present.has(p)))
      if (next.reveal) reveal(next.reveal)
    }
    afterLoad = null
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
  setPage(0)
}
const SORTS: { key: SortKey; label: string }[] = [
  { key: 'name', label: 'Tên' },
  { key: 'mtime', label: 'Sửa lúc' },
  { key: 'size', label: 'Kích thước' },
  { key: 'mode', label: 'Quyền' },
]

function ariaSort(key: SortKey): 'ascending' | 'descending' | 'none' {
  return sort.key !== key ? 'none' : sort.asc ? 'ascending' : 'descending'
}

/** what was just uploaded, extracted or pasted here */
const freshHere = computed(() => (entries.value ?? []).filter((e) => freshKind(e.path)))
const freshText = computed(() => {
  const n: Record<FreshKind, number> = { new: 0, replaced: 0, changed: 0 }
  for (const e of freshHere.value) {
    const k = freshKind(e.path)
    if (k) n[k]++
  }
  const parts = []
  if (n.new) parts.push(`${num(n.new)} mục mới`)
  if (n.replaced) parts.push(`${num(n.replaced)} tệp đã ghi đè`)
  if (n.changed) parts.push(`${num(n.changed)} thư mục có file mới`)
  return parts.join(' · ')
})

/** not the folders that were there before: they hold other things too */
const freshOwn = computed(() => freshHere.value.filter((e) => freshKind(e.path) !== 'changed'))
function selectFresh(): void {
  for (const e of freshOwn.value) selected.value.add(e.path)
}

const sorted = computed(() => {
  const list = [...(entries.value ?? [])]
  // what was just added or replaced comes before the rest of its folder
  const fresh = new Set(query.value ? [] : freshHere.value.map((e) => e.path))
  const dirFirst = (e: FileEntry): number => (fresh.has(e.path) ? 0 : 2) + (e.type === 'dir' ? 0 : 1)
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

// ---- pages: ?page= (from 1), so "back" returns to the page one left ----

const pageCount = computed(() => Math.max(1, Math.ceil(sorted.value.length / pageSize.value)))
const page = computed(() => {
  const n = Number(route.query.page)
  return Number.isInteger(n) && n > 1 ? Math.min(n, pageCount.value) - 1 : 0
})
const pageStart = computed(() => page.value * pageSize.value)
/** the entries of the page shown; null while the folder loads */
const rows = computed(() => (entries.value ? sorted.value.slice(pageStart.value, pageStart.value + pageSize.value) : null))

function setPage(n: number): void {
  if (n === page.value || route.name !== 'files') return
  const q = { ...route.query }
  if (n > 0) q.page = String(n + 1)
  else delete q.page
  void router.replace({ name: 'files', query: q })
}

/** From the pager: also back up to the top of the list. */
function turnPage(n: number): void {
  if (n < 0 || n >= pageCount.value) return
  closeMenu(false)
  setPage(n)
  void nextTick(() => {
    const top = listEl.value?.getBoundingClientRect().top ?? 0
    if (top < 0) window.scrollBy(0, top - 120)
  })
}

function setPageSize(n: number): void {
  const first = pageStart.value
  pageSize.value = n
  setPage(Math.floor(first / n))
}

function reveal(p: string): void {
  const i = sorted.value.findIndex((e) => e.path === p)
  if (i >= 0) setPage(Math.floor(i / pageSize.value))
}

const countText = computed(() => {
  const all = entries.value
  if (!all) return 'Đang tải…'
  const dirs = all.filter((e) => e.type === 'dir').length
  if (!dirs || dirs === all.length) return dirs ? `${num(dirs)} thư mục` : `${num(all.length)} tệp`
  return `${num(dirs)} thư mục, ${num(all.length - dirs)} tệp`
})

// ---- selection ----

const selected = ref(new Set<string>())
/** row the last tick was made on, for shift-click ranges */
let anchorIndex = -1

const chosen = computed(() => sorted.value.filter((e) => selected.value.has(e.path)))
/** how many of the ticked are on the page shown */
const chosenHere = computed(() => (rows.value ?? []).filter((e) => selected.value.has(e.path)).length)
const pageSelected = computed(() => !!rows.value?.length && chosenHere.value === rows.value.length)

function selectAll(): void {
  for (const e of sorted.value) selected.value.add(e.path)
}

/** the box over the list: the page shown (the bar then offers the whole folder) */
function togglePage(): void {
  const on = !pageSelected.value
  for (const e of rows.value ?? []) {
    if (on) selected.value.add(e.path)
    else selected.value.delete(e.path)
  }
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
/** the image being shown, and those of the folder in the order listed */
const viewing = ref<FileEntry | null>(null)
const images = computed(() => sorted.value.filter((e) => e.type === 'file' && isImage(e.name)))

function editImage(e: FileEntry): void {
  viewing.value = null
  editing.value = e.path
}

function openEntry(e: FileEntry): void {
  if (e.type === 'dir') void router.push(folderRoute(e.path))
  else if (isArchive(e.name)) startArchive('extract', [e])
  else if (isImage(e.name)) viewing.value = e
  else editing.value = e.path
}

function onSaved(saved: string): void {
  if (parentDir(saved) === path.value || query.value) void load()
}

// ---- dialogs ----

const naming = reactive({ open: false, kind: 'mkdir' as NameKind, entry: null as FileEntry | null })
const deleting = reactive({ open: false, entries: [] as FileEntry[], permanent: false })
const archiving = reactive({ open: false, mode: 'compress' as 'compress' | 'extract', entries: [] as FileEntry[] })
/** owner: opened as "Chủ sở hữu" (same dialog, the owner field first) */
const perms = reactive({ open: false, entry: null as FileEntry | null, owner: false })
const trashOpen = ref(false)

function startNaming(kind: NameKind, entry: FileEntry | null = null): void {
  Object.assign(naming, { open: true, kind, entry })
}

function onNamed(entry: FileEntry, kind: NameKind): void {
  naming.open = false
  // on the first page with a mark, or, renamed, wherever its new name puts it
  if (kind !== 'rename') {
    markFresh([{ path: entry.path, kind: 'new' }])
    setPage(0)
  } else if (naming.entry) moveFresh(naming.entry.path, entry.path)
  afterLoad = { dir: path.value, reveal: entry.path }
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

/** Shows what an extraction wrote, ticked, in the folder it went to (or the new archive). */
function onArchived(message: string, dir: string, made: FileMade[]): void {
  const extracted = archiving.mode === 'extract'
  archiving.open = false
  toast.success(message)
  selected.value.clear()
  markFresh(made)
  // a folder that was there before is marked, never ticked (see freshOwn),
  // so that the next click cannot delete or move those
  afterLoad = extracted ? { dir, select: made.filter((m) => m.kind !== 'changed').map((m) => m.path) } : null
  if (extracted && (dir !== path.value || query.value)) {
    void router.push(folderRoute(dir))
    return
  }
  setPage(0)
  void load()
}

// ---- tags and note ----

const labeling = reactive({ open: false, entry: null as FileEntry | null })
/** the tags used in this folder, for the dialog to suggest */
const knownTags = computed(() => {
  const seen = new Map<string, string>()
  for (const e of entries.value ?? []) for (const t of e.tags ?? []) if (!seen.has(t.toLowerCase())) seen.set(t.toLowerCase(), t)
  return [...seen.values()].sort((a, b) => byName.compare(a, b))
})

function onLabelDone(): void {
  labeling.open = false
  toast.success('Đã lưu tag và ghi chú')
  void load()
}

/** "0755" -> "755"; a mode with setuid/setgid/sticky keeps its fourth digit */
function octal(mode: string): string {
  return mode.length === 4 && mode[0] === '0' ? mode.slice(1) : mode
}

function onPermsDone(): void {
  perms.open = false
  toast.success('Đã cập nhật quyền')
  void load()
}

// ---- copy / cut / paste ----

function pickUp(mode: 'copy' | 'cut', list: FileEntry[] = chosen.value): void {
  const paths = list.map((e) => e.path)
  if (!paths.length) return
  setClipboard(mode, paths)
  selected.value.clear()
  toast.info(`${mode === 'copy' ? 'Đã chép' : 'Đã cắt'} ${paths.length} mục. Mở thư mục đích rồi bấm “Dán”.`)
}

const pasting = ref(false)

/** Into the folder being shown, or `dest` (a folder of it that was right-clicked). */
async function paste(dest: string = path.value): Promise<void> {
  if (pasting.value || !clipboard.paths.length) return
  const { mode, paths } = clipboard
  let there = new Set<string>()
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
      there = new Set((await api.files(dest)).entries.map((x) => x.name))
      await run(true)
    }
    toast.success(`${mode === 'cut' ? 'Đã chuyển' : 'Đã sao chép'} ${paths.length} mục vào ${shownPath(dest)}`)
    markFresh(paths.map((p) => ({ path: joinPath(dest, baseName(p)), kind: there.has(baseName(p)) ? 'replaced' : 'new' })))
    if (mode === 'cut') clearClipboard()
    if (dest === path.value) setPage(0)
    void load()
  } catch (e) {
    toastError(e)
  } finally {
    pasting.value = false
  }
}

const cutPaths = computed(() => new Set(clipboard.mode === 'cut' ? clipboard.paths : []))

// ---- download: plain link navigation, the browser sends the session cookie ----

/** more than this: one archive instead of a flood of downloads */
const MAX_DOWNLOADS = 20

function download(list: FileEntry[]): void {
  if (list.length > MAX_DOWNLOADS) {
    toast.info(`Đang chọn ${num(list.length)} mục: hãy nén thành một gói rồi tải gói đó.`)
    startArchive('compress', list)
    return
  }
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
  setPage(0) // where what was uploaded comes up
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
  if (files.length) setPage(0)
  enqueue(path.value, files)
}

// Hundreds of small files finish within seconds: list the folder again at
// most about once a second, and never while the last answer is on its way.
let uploadTimer = 0
function listUploaded(): void {
  if (uploadTimer) return
  uploadTimer = window.setTimeout(() => {
    uploadTimer = 0
    if (loading.value) listUploaded()
    else if (!query.value) void load()
  }, 700)
}
watch(
  () => uploadDone.tick,
  () => {
    if (uploadDone.dir === path.value && !query.value) listUploaded()
  },
)
onBeforeUnmount(() => window.clearTimeout(uploadTimer))

// ---- the menu: right-click, long press, Shift+F10 / the menu key, the "⋮" of a row ----

interface MenuState {
  /** what it is about; [] = the folder itself (empty space was right-clicked) */
  entries: FileEntry[]
  at: MenuAt
  align: 'start' | 'end'
  /** it closes when this moves (the list scrolled) */
  anchor: HTMLElement
  /** where focus goes back to */
  returnTo: HTMLElement
  /** the "⋮" button that opened it */
  trigger: HTMLElement | null
  /** "Dán" into this folder: the one right-clicked, or the one shown */
  pasteDir: string
}

const menu = shallowRef<MenuState | null>(null)
/** the list (rows and the empty space under them) */
const listEl = ref<HTMLElement | null>(null)

const menuGroups = computed(() => {
  const m = menu.value
  if (!m) return []
  const clip = clipboard.paths.length
  if (!m.entries.length) return folderMenu({ clip, canSelectAll: sorted.value.length > 0 })
  return entryMenu(m.entries, { clip, pasteInto: m.pasteDir === path.value ? '' : baseName(m.pasteDir) })
})

const menuLabel = computed(() => {
  const list = menu.value?.entries ?? []
  if (!list.length) return `Thao tác trong ${shownPath(path.value)}`
  return list.length === 1 ? `Thao tác với ${list[0].name}` : `Thao tác với ${list.length} mục đã chọn`
})

function openMenu(
  entries: FileEntry[],
  at: MenuAt,
  o: { anchor: HTMLElement; returnTo?: HTMLElement; align?: 'start' | 'end'; trigger?: HTMLElement },
): void {
  const one = entries.length === 1 ? entries[0] : null
  // a folder right-clicked on its own takes what is pasted (unless it is itself on the clipboard)
  const into = one?.type === 'dir' && !clipboard.paths.includes(one.path) ? one.path : path.value
  menu.value = {
    entries,
    at,
    align: o.align ?? 'start',
    anchor: o.anchor,
    returnTo: o.returnTo ?? o.anchor,
    trigger: o.trigger ?? null,
    pasteDir: into,
  }
}

function closeMenu(returnFocus: boolean): void {
  const m = menu.value
  if (!m) return
  menu.value = null
  if (returnFocus && m.returnTo.isConnected) m.returnTo.focus()
}

/** the menu is open from the "⋮" of this row */
function menuButtonOf(p: string): boolean {
  const m = menu.value
  return !!m?.trigger && m.entries[0]?.path === p
}

function toggleMenu(e: FileEntry, ev: MouseEvent): void {
  const btn = ev.currentTarget as HTMLElement
  if (menu.value?.trigger === btn) {
    closeMenu(false)
    return
  }
  // the "⋮" of a row is about that row only, whatever is ticked
  openMenu([e], btn.getBoundingClientRect(), { anchor: btn, trigger: btn, align: 'end' })
}

function pointAt(x: number, y: number): MenuAt {
  return { left: x, top: y, width: 0, height: 0 }
}

/** The row an event happened in. */
function rowOf(target: EventTarget | null): { entry: FileEntry; el: HTMLElement; index: number } | null {
  const el = target instanceof Element ? target.closest<HTMLElement>('[data-path]') : null
  if (!el) return null
  const index = sorted.value.findIndex((e) => e.path === el.dataset.path)
  return index < 0 ? null : { entry: sorted.value[index], el, index }
}

/** A right-clicked row joins nothing: it becomes the selection, unless it is already part of it. */
function selectForMenu(row: { entry: FileEntry; index: number }): FileEntry[] {
  if (!selected.value.has(row.entry.path)) {
    selected.value.clear()
    selected.value.add(row.entry.path)
    anchorIndex = row.index
  }
  return chosen.value
}

/**
 * Selects the row for its menu. Ticking the first row brings up the selection
 * bar above the list, which pushes the row down: the page is scrolled by as
 * much (as far as it can be), so the row stays where it was clicked. Resolves
 * with the shift that is left, or null when the row has gone meanwhile.
 */
async function selectRowForMenu(row: { entry: FileEntry; el: HTMLElement; index: number }): Promise<{
  entries: FileEntry[]
  shift: number
} | null> {
  const before = row.el.getBoundingClientRect().top
  const entries = selectForMenu(row)
  await nextTick()
  if (!row.el.isConnected) return null
  let shift = row.el.getBoundingClientRect().top - before
  if (Math.abs(shift) >= 1) {
    window.scrollBy(0, shift)
    shift = row.el.getBoundingClientRect().top - before
  }
  return { entries, shift }
}

/** A menu at a point of the list: for the row there, or for the folder. */
async function openMenuAt(target: EventTarget | null, x: number, y: number): Promise<void> {
  const list = listEl.value
  if (!list) return
  const row = rowOf(target)
  if (!row) {
    openMenu([], pointAt(x, y), { anchor: list })
    return
  }
  const r = await selectRowForMenu(row)
  if (r) openMenu(r.entries, pointAt(x, y + r.shift), { anchor: row.el })
}

/** Shift+F10 / the menu key: for the focused row, under it; else for the folder. */
async function openMenuFromKeys(target: EventTarget | null): Promise<void> {
  const list = listEl.value
  if (!list) return
  const focused = target instanceof HTMLElement && list.contains(target) ? target : list
  const row = rowOf(focused)
  if (row) {
    const r = await selectRowForMenu(row)
    if (!r) return
    const under = focused === row.el ? (row.el.querySelector<HTMLElement>('.fname') ?? row.el) : focused
    openMenu(r.entries, under.getBoundingClientRect(), { anchor: row.el, returnTo: focused })
  } else if (focused === list) {
    const r = list.getBoundingClientRect()
    openMenu([], pointAt(r.left + 16, Math.max(r.top, 0) + 16), { anchor: list })
  } else {
    openMenu([], focused.getBoundingClientRect(), { anchor: list, returnTo: focused })
  }
}

/** until then, a contextmenu event is the one of a key already handled */
let keyMenuUntil = 0

function onContextMenu(ev: MouseEvent): void {
  ev.preventDefault()
  if (press) {
    // Android reports a long press as a contextmenu event too
    firePress()
    return
  }
  if (Date.now() < keyMenuUntil) return
  // from the keyboard, in browsers that do not give the key to keydown first
  if (ev.clientX === 0 && ev.clientY === 0) void openMenuFromKeys(ev.target)
  else void openMenuAt(ev.target, ev.clientX, ev.clientY)
}

// ---- touch: a long press opens the menu (and the tap that ends it does nothing) ----

const LONG_PRESS_MS = 500
/** a finger that moves further than this is scrolling */
const PRESS_SLOP = 10

let press: { x: number; y: number; target: EventTarget | null; timer: number; fired: boolean } | null = null
/** the click that follows ends a long press, or closes the menu: it must not open anything */
let swallowClick = false

function cancelPress(): void {
  if (press) window.clearTimeout(press.timer)
  press = null
}

function firePress(): void {
  const p = press
  if (!p || p.fired) return
  window.clearTimeout(p.timer)
  p.fired = true
  swallowClick = true
  void openMenuAt(p.target, p.x, p.y)
}

function onPointerDown(ev: PointerEvent): void {
  cancelPress()
  // a press that closes the open menu only closes it ("⋮" toggles it itself)
  swallowClick = !!menu.value && ev.button === 0 && !menu.value.trigger?.contains(ev.target as Node)
  if (ev.pointerType !== 'touch' || !ev.isPrimary) return
  press = {
    x: ev.clientX,
    y: ev.clientY,
    target: ev.target,
    fired: false,
    timer: window.setTimeout(firePress, LONG_PRESS_MS),
  }
}

function onPointerMove(ev: PointerEvent): void {
  if (press && !press.fired && Math.hypot(ev.clientX - press.x, ev.clientY - press.y) > PRESS_SLOP) cancelPress()
}

function onPointerUp(): void {
  cancelPress()
  // the click comes right after pointerup; if it does not come, forget it
  if (swallowClick) window.setTimeout(() => (swallowClick = false), 400)
}

function onListClick(ev: MouseEvent): void {
  if (!swallowClick) return
  swallowClick = false
  ev.preventDefault()
  ev.stopPropagation()
}

onBeforeUnmount(cancelPress)

// ---- keyboard, while focus is in the list ----

function onListKeydown(ev: KeyboardEvent): void {
  if (ev.defaultPrevented || ev.isComposing || isTypingTarget(ev.target)) return
  const cmd = keyCommand(ev)
  if (!cmd) return
  const row = rowOf(ev.target)
  if (cmd === 'menu') {
    ev.preventDefault()
    keyMenuUntil = Date.now() + 600
    void openMenuFromKeys(ev.target)
    return
  }
  if (cmd === 'open') {
    // on the row itself; the name (a link or button) opens on Enter by itself
    if (!row || ev.target !== row.el || (row.entry.type !== 'dir' && row.entry.type !== 'file')) return
    ev.preventDefault()
    openEntry(row.entry)
    return
  }
  if (cmd === 'copy' && hasTextSelection()) return
  // the focused row if it is not ticked, else what is ticked
  const list = row && !selected.value.has(row.entry.path) ? [row.entry] : chosen.value
  switch (cmd) {
    case 'selectall':
      if (!sorted.value.length) return
      ev.preventDefault()
      selectAll()
      break
    case 'paste':
      if (!clipboard.paths.length) return
      ev.preventDefault()
      void paste()
      break
    case 'copy':
    case 'cut':
      if (!list.length) return
      ev.preventDefault()
      pickUp(cmd, list)
      break
    case 'rename': {
      const one = row?.entry ?? (chosen.value.length === 1 ? chosen.value[0] : null)
      if (!one) return
      ev.preventDefault()
      startNaming('rename', one)
      break
    }
    case 'delete':
      if (!list.length) return
      ev.preventDefault()
      startDelete(list, ev.shiftKey)
      break
  }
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

async function onMenuPick(action: FileAction, ev: MouseEvent): Promise<void> {
  const m = menu.value
  if (!m) return
  const list = m.entries
  const one = list.length === 1 ? list[0] : null
  // focus back on the row first: a dialog opened next returns it there when it closes
  closeMenu(true)
  switch (action) {
    case 'open':
      if (one) openEntry(one)
      break
    case 'edit':
      if (one) editing.value = one.path
      break
    case 'download':
      download(list)
      break
    case 'rename':
      if (one) startNaming('rename', one)
      break
    case 'copy':
    case 'cut':
      pickUp(action, list)
      break
    case 'paste':
      void paste(m.pasteDir)
      break
    case 'compress':
      startArchive('compress', list)
      break
    case 'extract':
      if (one) startArchive('extract', [one])
      break
    case 'perms':
    case 'owner':
      if (one) Object.assign(perms, { open: true, entry: one, owner: action === 'owner' })
      break
    case 'label':
      if (one) Object.assign(labeling, { open: true, entry: one })
      break
    case 'copypath': {
      const text = list.map((e) => e.path).join('\n')
      if (await copyText(text)) toast.success(list.length > 1 ? `Đã chép ${list.length} đường dẫn` : 'Đã chép đường dẫn')
      else toast.error('Không chép được đường dẫn')
      break
    }
    case 'size':
      if (one) void showSize(one)
      break
    case 'project':
      if (one) void startProject(one)
      break
    case 'delete':
      // Shift: for good, as with the "Xóa" button of the selection bar
      startDelete(list, ev.shiftKey)
      break
    case 'newfile':
      startNaming('newfile')
      break
    case 'mkdir':
      startNaming('mkdir')
      break
    case 'upload':
      picker.value?.click()
      break
    case 'refresh':
      void load()
      break
    case 'selectall':
      selectAll()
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
    cancelPress()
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
      <form v-if="typing" class="crumbs is-typing" role="search" novalidate @submit.prevent="goTyped">
        <AppIcon name="folder" :size="16" />
        <label class="sr-only" for="file-loc">Đường dẫn thư mục</label>
        <input
          id="file-loc"
          ref="locInput"
          v-model="typed"
          class="loc-input"
          type="text"
          autocomplete="off"
          spellcheck="false"
          :aria-invalid="!!typedError || undefined"
          aria-describedby="file-loc-hint"
          @keydown.esc.prevent="stopTyping"
          @input="typedError = ''"
          @blur="typedError || stopTyping()"
        />
        <span id="file-loc-hint" class="loc-hint" :class="{ 'is-error': typedError }">
          {{ typedError || 'Enter để mở · Esc để hủy' }}
        </span>
      </form>
      <nav v-else class="crumbs" aria-label="Vị trí" title="Bấm vào chỗ trống để nhập đường dẫn" @click="onCrumbsClick">
        <AppIcon name="folder" :size="16" />
        <template v-for="(c, i) in trail" :key="c.path">
          <AppIcon v-if="i > 0" class="crumb-sep" name="chevron-right" :size="14" />
          <span v-if="i === trail.length - 1 && !query" class="crumb is-here" aria-current="page">{{ c.label }}</span>
          <RouterLink v-else class="crumb" :to="folderRoute(c.path)">{{ c.label }}</RouterLink>
        </template>
        <button type="button" class="icon-btn icon-btn-sm loc-edit" aria-label="Nhập đường dẫn" @click="startTyping">
          <AppIcon name="edit" :size="14" />
        </button>
      </nav>

      <!-- the ticked rows' actions take the toolbar's place, so the list below never moves -->
      <div class="toolbar" :class="{ 'is-selecting': chosen.length }">
        <input ref="picker" class="sr-only" type="file" multiple tabindex="-1" aria-hidden="true" @change="onPicked" />
        <div v-if="chosen.length" class="tools" role="group" aria-label="Thao tác với các mục đã chọn">
          <span class="selbar-count">
            Đã chọn {{ num(chosen.length) }} mục
            <span v-if="chosen.length > chosenHere" class="selbar-off">({{ num(chosen.length - chosenHere) }} ở trang khác)</span>
          </span>
          <BaseButton v-if="pageSelected && chosen.length < sorted.length" @click="selectAll">
            Chọn cả {{ num(sorted.length) }} mục
          </BaseButton>
          <BaseButton @click="pickUp('copy')">
            <template #icon><AppIcon name="copy" :size="14" /></template>
            Sao chép
          </BaseButton>
          <BaseButton @click="pickUp('cut')">
            <template #icon><AppIcon name="cut" :size="14" /></template>
            Cắt
          </BaseButton>
          <BaseButton @click="startArchive('compress', chosen)">
            <template #icon><AppIcon name="archive" :size="14" /></template>
            Nén
          </BaseButton>
          <BaseButton @click="download(chosen)">
            <template #icon><AppIcon name="download" :size="14" /></template>
            Tải xuống
          </BaseButton>
          <BaseButton
            title="Giữ Shift khi bấm để xóa vĩnh viễn"
            @click="startDelete(chosen, ($event as MouseEvent).shiftKey)"
          >
            <template #icon><AppIcon name="trash" :size="14" /></template>
            Xóa
          </BaseButton>
          <BaseButton variant="ghost" @click="selected.clear()">Bỏ chọn</BaseButton>
        </div>
        <template v-else>
          <div class="tools">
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
              <BaseButton :loading="pasting" @click="paste()">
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
        </template>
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

      <div v-if="freshHere.length && !query" class="notice is-fresh" role="status">
        <span><strong>Vừa thêm vào đây:</strong> {{ freshText }}. Đang xếp ở đầu danh sách.</span>
        <span class="notice-acts">
          <BaseButton v-if="freshOwn.length" size="sm" @click="selectFresh">Chọn các mục mới</BaseButton>
          <BaseButton size="sm" variant="ghost" @click="clearFresh(freshHere.map((e) => e.path))">Bỏ đánh dấu</BaseButton>
        </span>
      </div>
      <!-- how the folder is shown -->
      <div v-if="entries ? entries.length : !error" class="viewbar">
        <label v-if="fileView !== 'list'" class="vpage">
          <input
            type="checkbox"
            :checked="pageSelected"
            :indeterminate.prop="chosenHere > 0 && !pageSelected"
            :disabled="!entries"
            @change="togglePage"
          />
          Chọn cả trang
        </label>
        <span class="vcount">{{ countText }}</span>
        <span class="vtools">
          <span class="vsort" :class="{ 'is-list': fileView === 'list' }">
            <label class="sr-only" for="file-sort">Sắp xếp theo</label>
            <select
              id="file-sort"
              class="input"
              :value="sort.key"
              @change="sortBy(($event.target as HTMLSelectElement).value as SortKey)"
            >
              <option v-for="s in SORTS" :key="s.key" :value="s.key">{{ s.label }}</option>
            </select>
            <button
              type="button"
              class="icon-btn icon-btn-sm"
              :aria-label="sort.asc ? 'Đang xếp tăng dần, bấm để đảo lại' : 'Đang xếp giảm dần, bấm để đảo lại'"
              :title="sort.asc ? 'Tăng dần' : 'Giảm dần'"
              @click="sortBy(sort.key)"
            >
              <AppIcon :name="sort.asc ? 'arrow-up' : 'arrow-down'" :size="14" />
            </button>
          </span>
          <span class="seg" role="group" aria-label="Kiểu hiển thị">
            <button
              v-for="v in VIEWS"
              :key="v.id"
              type="button"
              class="seg-btn vbtn"
              :aria-pressed="fileView === v.id"
              :aria-label="v.label"
              :title="v.label"
              @click="fileView = v.id"
            >
              <AppIcon :name="v.icon" :size="14" />
              <span class="vlabel">{{ v.label }}</span>
            </button>
          </span>
        </span>
      </div>
      <EmptyState v-if="!entries && error" icon="alert" title="Không mở được thư mục">
        {{ error }}
        <template #actions>
          <BaseButton @click="load">Thử lại</BaseButton>
          <RouterLink v-if="path !== FILE_ROOT" class="btn btn-secondary btn-md" :to="folderRoute(FILE_ROOT)">Về wwwroot</RouterLink>
        </template>
      </EmptyState>
      <!-- the list: right-click (long press) for the menu, keyboard shortcuts while focus is in it -->
      <div
        v-else
        ref="listEl"
        class="flist"
        role="group"
        aria-label="Danh sách tệp"
        aria-describedby="flist-keys"
        tabindex="-1"
        @contextmenu="onContextMenu"
        @keydown="onListKeydown"
        @pointerdown="onPointerDown"
        @pointermove="onPointerMove"
        @pointerup="onPointerUp"
        @pointercancel="onPointerUp"
        @click.capture="onListClick"
      >
        <p id="flist-keys" class="sr-only">
          Shift+F10 hoặc phím menu mở menu thao tác. Enter mở, F2 đổi tên, Delete xóa, Ctrl+C sao chép, Ctrl+X cắt,
          Ctrl+V dán, Ctrl+A chọn tất cả.
        </p>
        <EmptyState
          v-if="entries && entries.length === 0"
          :icon="query ? 'search' : 'folder'"
          :title="query ? 'Không tìm thấy mục nào' : 'Thư mục trống'"
        >
          {{
            query
              ? `Không có tệp hay thư mục nào có tên chứa “${query}”.`
              : 'Kéo thả tệp vào đây, hoặc dùng “Tải lên”, “Thư mục mới”, “File mới”.'
          }}
        </EmptyState>

        <FileGrid
          v-else-if="fileView !== 'list'"
          :class="{ 'is-refreshing': loading && !!entries }"
          :aria-busy="loading"
          :items="rows"
          :view="fileView"
          :start="pageStart"
          :selected="selected"
          :cut="cutPaths"
          :menu-path="menu?.trigger ? (menu.entries[0]?.path ?? '') : ''"
          :with-dir="!!query"
          :now="now"
          :folder-route="folderRoute"
          :size-of="sizeOf"
          @toggle="toggle"
          @open="openEntry"
          @menu="toggleMenu"
        />
        <div v-else class="table-wrap" :class="{ 'is-refreshing': loading && !!entries }" :aria-busy="loading">
          <table class="table ftable">
            <thead>
              <tr>
                <th scope="col" class="col-check">
                  <input
                    type="checkbox"
                    aria-label="Chọn cả trang"
                    :checked="pageSelected"
                    :indeterminate.prop="chosenHere > 0 && !pageSelected"
                    :disabled="!entries"
                    @change="togglePage"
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
              <template v-if="rows">
                <tr
                  v-for="(e, i) in rows"
                  :key="e.path"
                  :data-path="e.path"
                  tabindex="-1"
                  :class="{
                    'is-selected': selected.has(e.path),
                    'is-cut': cutPaths.has(e.path),
                    'is-menu': menuButtonOf(e.path),
                    'is-fresh': freshKind(e.path),
                  }"
                >
                  <td class="col-check">
                    <input
                      type="checkbox"
                      :aria-label="`Chọn ${e.name}`"
                      :checked="selected.has(e.path)"
                      @click="toggle(pageStart + i, $event)"
                    />
                  </td>
                  <td class="col-name">
                    <span class="fname-row">
                      <FileIcon class="ficon" :name="e.name" :type="e.type" :executable="e.executable" />
                      <span class="sr-only">{{ typeLabel(e) }}:</span>
                      <RouterLink v-if="e.type === 'dir'" class="fname" :to="folderRoute(e.path)">{{ e.name }}</RouterLink>
                      <button v-else-if="e.type === 'file'" type="button" class="fname" @click="openEntry(e)">
                        {{ e.name }}
                      </button>
                      <span v-else class="fname is-plain">{{ e.name }}</span>
                      <FreshBadge :path="e.path" />
                      <!-- tags and note take what is left of the row and never widen the table -->
                      <span v-if="e.uses?.length || e.tags?.length || e.note" class="fextra">
                        <span v-if="e.uses?.length || e.tags?.length" class="ftags">
                          <span
                            v-for="u in e.uses"
                            :key="u.kind + u.name"
                            :class="['ftag', `is-${u.kind}`]"
                            :title="u.path === e.path ? 'Thư mục của ' + useLabel(u) : 'Chứa ' + useLabel(u) + ' tại ' + shownPath(u.path)"
                          >
                            {{ useLabel(u) }}
                          </span>
                          <span v-for="t in e.tags" :key="t" class="ftag">{{ t }}</span>
                        </span>
                        <span v-if="e.note" class="fnote" :title="e.note">{{ e.note }}</span>
                      </span>
                    </span>
                    <span v-if="e.link_target" class="cell-sub fsub">→ {{ e.link_target }}</span>
                    <span v-if="query" class="cell-sub fsub">{{ shownPath(parentDir(e.path)) }}</span>
                  </td>
                  <td class="is-num">{{ sizeOf(e) }}</td>
                  <td class="col-perm" :title="e.perm">
                    <span class="fperm">{{ octal(e.mode) }}</span>
                    <span class="cell-sub">{{ e.owner }}:{{ e.group }}</span>
                  </td>
                  <td class="col-time is-nowrap is-num-left" :title="dateTime(e.mtime)">
                    <span :class="{ 'is-recent': shortTime(e.mtime, now).recent }">{{ shortTime(e.mtime, now).text }}</span>
                  </td>
                  <td class="is-action">
                    <button
                      type="button"
                      class="icon-btn icon-btn-sm"
                      aria-haspopup="menu"
                      :aria-expanded="menuButtonOf(e.path)"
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
      </div>

      <nav v-if="sorted.length > PAGE_SIZES[0]" class="pager" aria-label="Phân trang">
        <span class="pager-range">
          {{ num(pageStart + 1) }}–{{ num(pageStart + (rows?.length ?? 0)) }} / {{ num(sorted.length) }}
        </span>
        <span class="pager-size">
          <label class="sr-only" for="file-page-size">Số mục mỗi trang</label>
          <select
            id="file-page-size"
            class="input"
            :value="pageSize"
            @change="setPageSize(Number(($event.target as HTMLSelectElement).value))"
          >
            <option v-for="n in PAGE_SIZES" :key="n" :value="n">{{ n }} mục/trang</option>
          </select>
        </span>
        <span v-if="pageCount > 1" class="pager-nav">
          <BaseButton size="sm" :disabled="page === 0" @click="turnPage(page - 1)">Trước</BaseButton>
          <label class="sr-only" for="file-page">Trang</label>
          <select
            id="file-page"
            class="input"
            :value="page"
            @change="turnPage(Number(($event.target as HTMLSelectElement).value))"
          >
            <option v-for="n in pageCount" :key="n" :value="n - 1">Trang {{ n }}/{{ pageCount }}</option>
          </select>
          <BaseButton size="sm" :disabled="page >= pageCount - 1" @click="turnPage(page + 1)">Sau</BaseButton>
        </span>
      </nav>

      <div v-if="dropping" class="drop-veil" aria-hidden="true">
        <AppIcon name="upload" :size="24" />
        Thả tệp để tải lên {{ shownPath(path) }}
      </div>
    </section>

    <ContextMenu
      :groups="menuGroups"
      :at="menu?.at ?? null"
      :align="menu?.align"
      :label="menuLabel"
      :header="menu && menu.entries.length > 1 ? `${menu.entries.length} mục đã chọn` : ''"
      :anchor="menu?.anchor"
      :trigger="menu?.trigger"
      @close="closeMenu"
      @pick="onMenuPick"
    />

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
    <FilePermDialog
      :open="perms.open"
      :entry="perms.entry"
      :focus-owner="perms.owner"
      @close="perms.open = false"
      @done="onPermsDone"
    />
    <FileLabelDialog
      :open="labeling.open"
      :entry="labeling.entry"
      :known="knownTags"
      @close="labeling.open = false"
      @done="onLabelDone"
    />
    <FileTrashDialog :open="trashOpen" @close="trashOpen = false" @restored="load" />
    <ImageViewer :entry="viewing" :images="images" @close="viewing = null" @go="viewing = $event" @edit="editImage" />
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
.crumb.is-here {
  font-weight: 600;
  color: var(--text);
}
nav.crumbs {
  cursor: text;
}
.crumbs .crumb {
  cursor: pointer;
}
.loc-edit {
  margin-left: auto;
  cursor: pointer;
}
.crumbs.is-typing {
  flex-wrap: nowrap;
  gap: 8px;
  padding-top: 6px;
  padding-bottom: 6px;
}
.loc-input {
  flex: 1;
  min-width: 0;
  padding: 4px 8px;
  border: 1px solid var(--accent);
  border-radius: var(--radius-sm);
  outline: 0;
  background: var(--surface);
  color: var(--text);
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.loc-input[aria-invalid='true'] {
  border-color: var(--danger, #e5484d);
}
.loc-hint {
  flex: none;
  color: var(--text-3);
  font-size: var(--fs-xs);
  white-space: nowrap;
}
.loc-hint.is-error {
  color: var(--danger, #e5484d);
  white-space: normal;
}
.fname-row > .fname {
  flex: 0 1 auto;
}
.ftable .col-name {
  /* the name column takes the room the others leave, for the tags */
  width: 100%;
}
/* the other columns keep their text on one line; only the name column gives */
.ftable .col-perm,
.ftable .col-perm .cell-sub,
.ftable .is-num {
  white-space: nowrap;
}
.fextra {
  display: flex;
  flex: 1 1 0;
  align-items: center;
  gap: 8px;
  width: 0;
  min-width: 0;
  overflow: hidden;
  /* what does not fit fades out instead of being cut */
  mask-image: linear-gradient(to right, #000 calc(100% - 24px), transparent);
}
.ftags .ftag {
  flex: none;
}
.ftags {
  display: flex;
  flex: 0 1 auto;
  flex-wrap: nowrap;
  gap: 4px;
  min-width: 0;
  overflow: hidden;
}
.fnote {
  flex: 1 1 0;
  min-width: 0;
  max-width: 40ch;
  overflow: hidden;
  color: var(--text-3);
  font-size: var(--fs-sm);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tools {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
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
.toolbar {
  /* the height of one row of buttons, whichever row shows */
  min-height: 61px;
}
.toolbar.is-selecting {
  background: var(--accent-soft);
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
.notice.is-fresh {
  background: var(--ok-soft);
}
.notice-acts {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.notice-alert {
  margin: 12px 16px;
}
.selbar-off {
  color: var(--text-2);
  font-weight: 400;
}

.viewbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 14px;
  padding: 6px 16px;
  border-bottom: 1px solid var(--border);
  font-size: var(--fs-sm);
}
.vpage {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.vpage input {
  width: 16px;
  height: 16px;
  margin: 0;
  accent-color: var(--accent-solid);
}
.vcount {
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.vtools,
.vsort {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
.vtools {
  gap: 10px;
  margin-left: auto;
}
/* the table's own head sorts */
.vsort.is-list {
  display: none;
}
.vsort .input,
.pager .input {
  width: auto;
  min-height: 32px;
  padding: 3px 8px;
  font-size: var(--fs-sm);
}
.vbtn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
}
.flist > .is-refreshing {
  opacity: 0.55;
}

/* stays in sight at the bottom of the window while the list scrolls */
.pager {
  position: sticky;
  bottom: 0;
  z-index: 1;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 12px;
  padding: 8px 16px;
  border-top: 1px solid var(--border);
  background: var(--surface);
  font-size: var(--fs-sm);
}
.pager-range {
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.pager-nav {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin-left: auto;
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
.ftable tr.is-fresh td {
  background: color-mix(in srgb, var(--ok-soft) 55%, transparent);
}
.ftable tr.is-fresh td:first-child {
  box-shadow: inset 3px 0 var(--ok);
}
.is-recent {
  color: var(--ok);
  font-weight: 600;
}
.ftable tr.is-selected td {
  background: var(--accent-soft);
}
/* the list reaches down to about the bottom of the window, so there is empty
   space under the rows: right-click there for "Tạo file", "Dán"… */
.flist {
  position: relative;
  min-height: max(200px, calc(100vh - 340px));
  min-height: max(200px, calc(100dvh - 340px));
  /* iOS: a long press opens our menu, not the link preview */
  -webkit-touch-callout: none;
}
.flist:focus {
  outline: none;
}
.flist:focus-visible {
  outline: 2px solid var(--focus);
  outline-offset: -2px;
  border-radius: 0 0 var(--radius-lg) var(--radius-lg);
}
/* touch: a long press must not start selecting text */
@media (hover: none) and (pointer: coarse) {
  .flist {
    -webkit-user-select: none;
    user-select: none;
  }
}
.ftable tbody tr:focus {
  outline: none;
}
.ftable tbody tr:focus-visible td {
  box-shadow:
    inset 0 2px var(--focus),
    inset 0 -2px var(--focus);
}
.ftable tbody tr:focus-visible td:first-child {
  box-shadow:
    inset 2px 0 var(--focus),
    inset 0 2px var(--focus),
    inset 0 -2px var(--focus);
}
.ftable tbody tr:focus-visible td:last-child {
  box-shadow:
    inset -2px 0 var(--focus),
    inset 0 2px var(--focus),
    inset 0 -2px var(--focus);
}
.ftable tr.is-menu td {
  background: var(--surface-2);
}
.ftable tr.is-cut .col-name {
  opacity: 0.5;
}
.fname-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.ficon {
  flex: none;
  color: var(--text-3);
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
  font-size: var(--fs-sm);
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
  /* no time column to sort by then */
  .vsort.is-list {
    display: inline-flex;
  }
  .vlabel,
  .pager-size {
    display: none;
  }
  /* the mark goes under the name, which keeps its width */
  .ftable tr.is-fresh .fname-row {
    flex-wrap: wrap;
  }
  .ftable tr.is-fresh .fname {
    flex: 1 1 calc(100% - 26px);
  }
  .ftable tr.is-fresh .fresh {
    margin-left: 26px;
  }
  .viewbar,
  .pager {
    padding-inline: 12px;
  }
}
</style>
