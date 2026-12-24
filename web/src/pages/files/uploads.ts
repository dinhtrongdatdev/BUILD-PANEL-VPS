// The upload queue of the file manager. It lives outside the page component
// so that uploads keep running while the user moves around the panel. Names
// already taken are found before anything is sent; those files wait for an
// answer and the others go up meanwhile, one at a time.

import { computed, markRaw, reactive, ref } from 'vue'
import { api } from '../../api'
import { ApiError, errorMessage, isAbort, isHandled } from '../../api/http'
import type { FileEntry } from '../../api/types'
import { bytes } from '../../utils/format'
import { markFresh } from './fresh'
import { MAX_UPLOAD_BYTES } from './paths'

export type UploadStatus = 'checking' | 'queued' | 'uploading' | 'done' | 'exists' | 'error' | 'cancelled'

export interface UploadItem {
  id: number
  file: File
  /** destination directory (absolute) */
  dir: string
  name: string
  status: UploadStatus
  sent: number
  total: number
  error: string
  /** replace a file of the same name (set once the user agreed) */
  overwrite: boolean
  /** "keep both": the name the file was picked with, and the number tried last */
  base?: string
  copy?: number
  /** status "exists": what has the name now, as far as known */
  old?: Pick<FileEntry, 'type' | 'size' | 'mtime'>
  /** once done: the file on the server */
  made?: FileEntry
}

export const uploads = reactive<UploadItem[]>([])

/** Bumped after every finished upload, with the directory it went to, so open listings can refresh. */
export const uploadDone = reactive({ tick: 0, dir: '' })

/** The upload dialog; closed while files remain, it leaves a line on the page. */
export const uploadsOpen = ref(false)

const controllers = new Map<number, AbortController>()
let seq = 0
let pumping = false

export const isActive = (u: UploadItem): boolean => u.status === 'checking' || u.status === 'queued' || u.status === 'uploading'

/** All that goes or went up, as one: what waits for an answer or failed is not in it. */
export const progress = computed(() => {
  let sent = 0
  let total = 0
  let done = 0
  let files = 0
  let active = 0
  for (const u of uploads) {
    if (isActive(u)) active++
    else if (u.status !== 'done') continue
    files++
    if (u.status === 'done') done++
    sent += Math.min(u.sent, u.total)
    total += u.total
  }
  // 100 only once the server has everything
  const percent = !files ? 0 : !active ? 100 : Math.min(99, Math.floor(total ? (sent / total) * 100 : (done / files) * 100))
  return { sent, total, done, files, active, percent }
})

/** bytes per second, smoothed; 0 while unknown */
export const uploadRate = ref(0)
let rateAt = 0
let rateSent = 0
function measure(): void {
  const t = performance.now()
  const sent = progress.value.sent
  if (rateAt && sent >= rateSent) {
    if (t - rateAt < 1000) return
    const r = ((sent - rateSent) / (t - rateAt)) * 1000
    uploadRate.value = uploadRate.value ? uploadRate.value * 0.6 + r * 0.4 : r
  }
  rateAt = t
  rateSent = sent
}

/** The files of a drop; folders cannot be read as files and are only counted. */
export function droppedFiles(dt: DataTransfer): { files: File[]; folders: number } {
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
  return { files, folders }
}

export function enqueue(dir: string, files: File[]): void {
  if (!files.length) return
  // what the last round left behind has been seen; a question stays
  if (!uploads.some(isActive)) uploads.splice(0, uploads.length, ...uploads.filter((u) => u.status === 'exists'))
  // The same file picked again while it is on its way is not sent twice; one
  // that waits for an answer or failed gives way to the new pick.
  const before = [...uploads]
  const added: number[] = []
  for (const file of files) {
    const same = before.filter((u) => u.dir === dir && u.name === file.name)
    if (same.some((u) => isActive(u) && u.file.size === file.size && u.file.lastModified === file.lastModified)) continue
    for (const u of same) if (u.status === 'exists' || u.status === 'error' || u.status === 'cancelled') dismiss(u.id)
    const tooBig = file.size > MAX_UPLOAD_BYTES
    if (!tooBig) added.push(seq + 1)
    uploads.push({
      id: ++seq,
      file: markRaw(file),
      dir,
      name: file.name,
      status: tooBig ? 'error' : 'checking',
      sent: 0,
      total: file.size,
      error: tooBig ? `Tệp nặng ${bytes(file.size)}, vượt giới hạn ${bytes(MAX_UPLOAD_BYTES)} mỗi tệp.` : '',
      overwrite: false,
    })
  }
  uploadsOpen.value = true
  void check(dir, new Set(added))
}

/** Holds back the files whose name is taken, before a byte of them is sent. */
async function check(dir: string, ids: Set<number>): Promise<void> {
  let there = new Map<string, FileEntry>()
  try {
    there = new Map((await api.files(dir)).entries.map((e) => [e.name, e]))
  } catch {
    // the server refuses to replace a file by itself: found out on the way
  }
  for (const u of uploads) {
    if (!ids.has(u.id) || u.status !== 'checking') continue
    u.old = there.get(u.name)
    u.status = u.old ? 'exists' : 'queued'
  }
  void pump()
}

function onBeforeUnload(e: BeforeUnloadEvent): void {
  e.preventDefault() // leaving now would cut the upload off
}

async function pump(): Promise<void> {
  if (pumping) return
  pumping = true
  rateAt = 0
  uploadRate.value = 0
  window.addEventListener('beforeunload', onBeforeUnload)
  try {
    for (;;) {
      const next = uploads.find((u) => u.status === 'queued')
      if (!next) break
      await send(next)
    }
  } finally {
    pumping = false
    window.removeEventListener('beforeunload', onBeforeUnload)
  }
}

async function send(item: UploadItem): Promise<void> {
  const controller = new AbortController()
  controllers.set(item.id, controller)
  item.status = 'uploading'
  item.sent = 0
  item.error = ''
  try {
    const made = await api.fileUpload(item.dir, item.name, item.file, item.overwrite, {
      signal: controller.signal,
      onProgress(sent, total) {
        item.sent = sent
        item.total = total
        measure()
      },
    })
    item.sent = item.total
    item.made = made
    item.status = 'done'
    markFresh([{ path: made.path, kind: item.overwrite ? 'replaced' : 'new' }])
    uploadDone.dir = item.dir
    uploadDone.tick++
  } catch (e) {
    if (isAbort(e)) {
      item.status = 'cancelled'
    } else if (e instanceof ApiError && e.code === 'exists' && !item.overwrite && item.base && (item.copy ?? 0) < 50) {
      // "keep both" and that name is taken too: the next number
      item.copy = (item.copy ?? 0) + 1
      item.name = numbered(item.base, item.copy)
      item.status = 'queued'
    } else if (e instanceof ApiError && e.code === 'exists' && !item.overwrite) {
      // not a failure: the user decides whether to replace the file
      item.status = 'exists'
      uploadsOpen.value = true
    } else {
      item.status = 'error'
      item.error = isHandled(e) ? 'Đã huỷ xác nhận.' : errorMessage(e)
    }
  } finally {
    controllers.delete(item.id)
  }
}

/** Sends a file that was held back because its name is taken, replacing the existing one. */
export function overwrite(id: number): void {
  const item = uploads.find((u) => u.id === id)
  if (!item || item.status !== 'exists') return
  item.overwrite = true
  item.status = 'queued'
  void pump()
}

/** "a.txt" → "a (2).txt"; a name without an extension, or a dotfile, gets the number at the end. */
export function numbered(name: string, n: number): string {
  const dot = name.lastIndexOf('.')
  return dot > 0 ? `${name.slice(0, dot)} (${n})${name.slice(dot)}` : `${name} (${n})`
}

/** Sends a held-back file under a new name ("a (1).txt"), keeping the existing one. */
export function keepBoth(id: number): void {
  const item = uploads.find((u) => u.id === id)
  if (!item || item.status !== 'exists') return
  item.base = item.base ?? item.name
  item.copy = (item.copy ?? 0) + 1
  item.name = numbered(item.base, item.copy)
  item.status = 'queued'
  void pump()
}

/** Drops a held-back file: the existing one stays. */
export function skip(id: number): void {
  const i = uploads.findIndex((u) => u.id === id && u.status === 'exists')
  if (i >= 0) uploads.splice(i, 1)
}

/** a folder has the name: a file cannot take its place */
export const canOverwrite = (u: UploadItem): boolean => u.status === 'exists' && u.old?.type !== 'dir'

export function overwriteAll(): void {
  for (const item of uploads) {
    if (canOverwrite(item)) {
      item.overwrite = true
      item.status = 'queued'
    }
  }
  void pump()
}

export function keepBothAll(): void {
  for (const id of uploads.filter((u) => u.status === 'exists').map((u) => u.id)) keepBoth(id)
}

export function skipAll(): void {
  for (const id of uploads.filter((u) => u.status === 'exists').map((u) => u.id)) skip(id)
}

/** Stops what runs and waits; what is already up stays. */
export function cancelAll(): void {
  for (const u of uploads) if (u.status === 'checking' || u.status === 'queued') u.status = 'cancelled'
  for (const c of [...controllers.values()]) c.abort()
}

export function retry(id: number): void {
  const item = uploads.find((u) => u.id === id)
  if (!item || (item.status !== 'error' && item.status !== 'cancelled') || item.file.size > MAX_UPLOAD_BYTES) return
  item.status = 'queued'
  void pump()
}

/** Stops a running upload, or takes a waiting / finished one off the list. */
export function dismiss(id: number): void {
  const controller = controllers.get(id)
  if (controller) {
    controller.abort()
    return
  }
  const i = uploads.findIndex((u) => u.id === id)
  if (i >= 0) uploads.splice(i, 1)
}

/** Closes the dialog. With nothing left to do or to answer, the list goes too. */
export function closeUploads(): void {
  uploadsOpen.value = false
  if (!uploads.some((u) => isActive(u) || u.status === 'exists')) uploads.splice(0)
}
