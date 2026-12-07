// The upload queue of the file manager. It lives outside the page component
// so that uploads keep running (and stay visible) while the user moves around
// the panel. Files go up one at a time.

import { markRaw, reactive } from 'vue'
import { api } from '../../api'
import { ApiError, errorMessage, isAbort, isHandled } from '../../api/http'
import { bytes } from '../../utils/format'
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
    await api.fileUpload(item.dir, item.name, item.file, item.overwrite, {
      signal: controller.signal,
      onProgress(sent, total) {
        item.sent = sent
        item.total = total
      },
    })
    item.sent = item.total
    item.status = 'done'
    uploadDone.dir = item.dir
    uploadDone.tick++
  } catch (e) {
    if (isAbort(e)) {
      item.status = 'cancelled'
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
