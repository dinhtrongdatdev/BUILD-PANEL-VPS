// The upload queue of the file manager. It lives outside the page component
// so that uploads keep running (and stay visible) while the user moves around
// the panel. Files go up one at a time.

import { markRaw, reactive } from 'vue'
import { api } from '../../api'
import { ApiError, errorMessage, isAbort, isHandled } from '../../api/http'
import { bytes } from '../../utils/format'
import { markFresh } from './fresh'
import { MAX_UPLOAD_BYTES } from './paths'

export type UploadStatus = 'queued' | 'uploading' | 'done' | 'exists' | 'error' | 'cancelled'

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
}

export const uploads = reactive<UploadItem[]>([])

/** Bumped after every finished upload, with the directory it went to, so open listings can refresh. */
export const uploadDone = reactive({ tick: 0, dir: '' })

const controllers = new Map<number, AbortController>()
let seq = 0
let pumping = false

export function enqueue(dir: string, files: File[]): void {
  for (const file of files) {
    const tooBig = file.size > MAX_UPLOAD_BYTES
    uploads.push({
      id: ++seq,
      file: markRaw(file),
      dir,
      name: file.name,
      status: tooBig ? 'error' : 'queued',
      sent: 0,
      total: file.size,
      error: tooBig ? `Tệp nặng ${bytes(file.size)}, vượt giới hạn ${bytes(MAX_UPLOAD_BYTES)} mỗi tệp.` : '',
      overwrite: false,
    })
  }
  void pump()
}

async function pump(): Promise<void> {
  if (pumping) return
  pumping = true
  try {
    for (;;) {
      const next = uploads.find((u) => u.status === 'queued')
      if (!next) break
      await send(next)
    }
  } finally {
    pumping = false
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
      },
    })
    item.sent = item.total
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

export function overwriteAll(): void {
  for (const item of uploads) {
    if (item.status === 'exists') {
      item.overwrite = true
      item.status = 'queued'
    }
  }
  void pump()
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

/** Removes everything that is no longer waiting or running. */
export function clearFinished(): void {
  for (let i = uploads.length - 1; i >= 0; i--) {
    const s = uploads[i].status
    if (s !== 'queued' && s !== 'uploading') uploads.splice(i, 1)
  }
}
