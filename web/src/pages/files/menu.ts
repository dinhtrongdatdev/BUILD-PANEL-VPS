// The file manager's menu (right-click, long press, Shift+F10, the "⋮" button
// of a row): what it offers for the entries it is about, or for the folder
// itself; and the keyboard shortcuts of the file list.

import type { FileEntry } from '../../api/types'
import type { MenuItem } from '../../components/ui/ContextMenu.vue'
import { isArchive, isImage } from './paths'

export type FileAction =
  | 'open'
  | 'edit'
  | 'download'
  | 'rename'
  | 'copy'
  | 'cut'
  | 'paste'
  | 'compress'
  | 'extract'
  | 'perms'
  | 'owner'
  | 'copypath'
  | 'label'
  | 'size'
  | 'project'
  | 'delete'
  | 'newfile'
  | 'mkdir'
  | 'upload'
  | 'refresh'
  | 'selectall'

type Item = MenuItem<FileAction>

const MAC = typeof navigator !== 'undefined' && /Mac|iPhone|iPad|iPod/.test(navigator.userAgent)

type Keys = Pick<Item, 'hint' | 'keys'>

function mod(letter: string): Keys {
  return MAC ? { hint: `⌘${letter}`, keys: `Meta+${letter}` } : { hint: `Ctrl+${letter}`, keys: `Control+${letter}` }
}

const KEYS = {
  open: { hint: 'Enter', keys: 'Enter' },
  rename: { hint: 'F2', keys: 'F2' },
  copy: mod('C'),
  cut: mod('X'),
  paste: mod('V'),
  selectall: mod('A'),
  delete: MAC ? { hint: '⌘⌫', keys: 'Meta+Backspace Delete' } : { hint: 'Delete', keys: 'Delete' },
} satisfies Record<string, Keys>

/** Never text: "Sửa" is not offered for these (the editor would refuse them anyway). */
const BINARY =
  /\.(png|jpe?g|gif|webp|avif|bmp|ico|tiff?|psd|pdf|docx?|xlsx?|pptx?|odt|ods|mp3|wav|ogg|flac|m4a|aac|mp4|m4v|mov|avi|mkv|webm|wmv|woff2?|ttf|otf|eot|exe|dll|so|dylib|bin|class|jar|war|pyc|wasm|gz|bz2|xz|zst|7z|rar|tar|iso|img|deb|rpm|sqlite3?|mmdb)$/i

export function canEdit(e: FileEntry): boolean {
  return e.type === 'file' && !isArchive(e.name) && !BINARY.test(e.name)
}

/**
 * The menu for one or more entries. `clip`: how many entries wait to be
 * pasted; `pasteInto`: the name of the folder that was right-clicked (paste
 * goes into it), '' to paste into the folder being shown.
 */
export function entryMenu(list: FileEntry[], o: { clip: number; pasteInto: string }): Item[][] {
  const one = list.length === 1 ? list[0] : null
  const open: Item[] = []
  const edit: Item[] = []
  const archive: Item[] = []
  const info: Item[] = []

  if (one?.type === 'dir') open.push({ id: 'open', label: 'Mở', icon: 'folder', ...KEYS.open })
  else if (one?.type === 'file' && isImage(one.name)) {
    open.push({ id: 'open', label: 'Xem ảnh', icon: 'eye', ...KEYS.open })
    if (canEdit(one)) open.push({ id: 'edit', label: 'Sửa', icon: 'file' }) // SVG is text
  } else if (one && canEdit(one)) open.push({ id: 'open', label: 'Sửa', icon: 'file', ...KEYS.open })
  open.push({ id: 'download', label: one?.type === 'dir' ? 'Tải xuống (.zip)' : 'Tải xuống', icon: 'download' })

  if (one) edit.push({ id: 'rename', label: 'Đổi tên', icon: 'edit', ...KEYS.rename })
  edit.push({ id: 'copy', label: 'Sao chép', icon: 'copy', ...KEYS.copy })
  edit.push({ id: 'cut', label: 'Cắt', icon: 'cut', ...KEYS.cut })
  if (o.clip) {
    edit.push(
      o.pasteInto
        ? { id: 'paste', label: `Dán vào “${o.pasteInto}”`, icon: 'paste' }
        : { id: 'paste', label: `Dán (${o.clip})`, icon: 'paste', ...KEYS.paste },
    )
  }

  archive.push({ id: 'compress', label: 'Nén', icon: 'archive' })
  if (one?.type === 'file' && isArchive(one.name)) archive.push({ id: 'extract', label: 'Giải nén', icon: 'archive' })

  if (one) {
    info.push({ id: 'perms', label: 'Phân quyền', icon: 'permissions' })
    info.push({ id: 'owner', label: 'Chủ sở hữu', icon: 'user' })
  }
  if (one) info.push({ id: 'label', label: 'Tag và ghi chú', icon: 'edit' })
  info.push({ id: 'copypath', label: 'Sao chép đường dẫn', icon: 'link' })
  if (one?.type === 'dir') info.push({ id: 'size', label: 'Tính dung lượng', icon: 'disk' })
  if (one?.type === 'file' && one.executable) info.push({ id: 'project', label: 'Tạo Go project từ file này', icon: 'box' })

  const del: Item[] = [{ id: 'delete', label: 'Xóa', icon: 'trash', danger: true, ...KEYS.delete }]
  return [open, edit, archive, info, del]
}

/** The menu of the folder itself (a right-click on empty space). */
export function folderMenu(o: { clip: number; canSelectAll: boolean }): Item[][] {
  const create: Item[] = [
    { id: 'newfile', label: 'Tạo file', icon: 'file' },
    { id: 'mkdir', label: 'Tạo thư mục', icon: 'folder' },
    { id: 'upload', label: 'Tải lên', icon: 'upload' },
  ]
  const view: Item[] = [{ id: 'refresh', label: 'Làm mới', icon: 'refresh' }]
  if (o.canSelectAll) view.push({ id: 'selectall', label: 'Chọn tất cả', icon: 'check', ...KEYS.selectall })
  return o.clip ? [create, [{ id: 'paste', label: `Dán (${o.clip})`, icon: 'paste', ...KEYS.paste }], view] : [create, view]
}

// ---- keyboard ----

export type KeyCommand = 'menu' | 'open' | 'rename' | 'copy' | 'cut' | 'paste' | 'selectall' | 'delete'

/** The letter of a key, also on layouts whose letters are not Latin. */
function letter(e: KeyboardEvent): string {
  if (/^[a-z]$/i.test(e.key)) return e.key.toLowerCase()
  return e.code.startsWith('Key') ? e.code.slice(3).toLowerCase() : ''
}

/** What a key press in the file list asks for. Shift+Delete: delete for good. */
export function keyCommand(e: KeyboardEvent): KeyCommand | null {
  const plain = !e.ctrlKey && !e.metaKey && !e.altKey
  if (e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey && plain)) return 'menu'
  if (plain) {
    if (e.key === 'Delete') return 'delete'
    if (e.shiftKey) return null
    if (e.key === 'F2') return 'rename'
    if (e.key === 'Enter') return 'open'
    return null
  }
  const cmd = MAC ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey
  if (!cmd || e.altKey || e.shiftKey) return null
  if (MAC && e.key === 'Backspace') return 'delete'
  switch (letter(e)) {
    case 'c':
      return 'copy'
    case 'x':
      return 'cut'
    case 'v':
      return 'paste'
    case 'a':
      return 'selectall'
    default:
      return null
  }
}

/** Keys typed into a text field are the field's, not shortcuts. */
export function isTypingTarget(t: EventTarget | null): boolean {
  if (!(t instanceof HTMLElement)) return false
  if (t.isContentEditable || t instanceof HTMLTextAreaElement || t instanceof HTMLSelectElement) return true
  return t instanceof HTMLInputElement && !['checkbox', 'radio', 'button', 'submit', 'reset', 'file'].includes(t.type)
}

/** Text the user selected on the page: Ctrl+C then copies that text, not files. */
export function hasTextSelection(): boolean {
  const s = window.getSelection()
  return !!s && !s.isCollapsed && s.toString().trim() !== ''
}
