// What was just added to the file manager's folders, or replaced there: by an
// upload, an extraction, a paste. Such entries carry a mark and come first in
// their folder, so they are found among thousands. Kept for this page load,
// for an hour each, or until the user clears them.

import { reactive } from 'vue'
import type { FileMade } from '../../api/types'
import { nowSec } from '../../utils/format'

export type FreshKind = FileMade['kind']

export const FRESH_SEC = 3600

const marks = reactive(new Map<string, { kind: FreshKind; at: number }>())

export function markFresh(made: FileMade[]): void {
  const at = nowSec()
  for (const m of made) {
    // a new folder that got more is still a new folder
    const kind = m.kind === 'changed' && freshKind(m.path) === 'new' ? 'new' : m.kind
    marks.set(m.path, { kind, at })
  }
}

/** '' when the path has no mark. */
export function freshKind(path: string): FreshKind | '' {
  return marks.get(path)?.kind ?? ''
}

export function clearFresh(paths: string[]): void {
  for (const p of paths) marks.delete(p)
}

/** A renamed entry keeps its mark. */
export function moveFresh(from: string, to: string): void {
  const m = marks.get(from)
  if (!m || from === to) return
  marks.delete(from)
  marks.set(to, m)
}

export function expireFresh(): void {
  const old = nowSec() - FRESH_SEC
  for (const [path, m] of marks) if (m.at < old) marks.delete(path)
}

export const FRESH_LABEL: Record<FreshKind, string> = { new: 'Mới', replaced: 'Đã ghi đè', changed: 'Có file mới' }
export const FRESH_TITLE: Record<FreshKind, string> = {
  new: 'Vừa được thêm vào',
  replaced: 'Tệp cũ vừa bị thay bằng tệp mới cùng tên',
  changed: 'Thư mục đã có từ trước, bên trong vừa có tệp được thêm hoặc ghi đè',
}
