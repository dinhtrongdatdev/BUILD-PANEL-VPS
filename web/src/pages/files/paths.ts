// Path helpers for the file manager. The server only ever works inside
// FILE_ROOT and every path it takes or returns is absolute.

import type { FileEntry } from '../../api/types'

export const FILE_ROOT = '/www/wwwroot'
/** how the root is shown in breadcrumbs */
export const ROOT_LABEL = 'wwwroot'
/** files older than this are removed from the recycle bin */
export const TRASH_DAYS = 30
/** upload limit enforced by the server */
export const MAX_UPLOAD_BYTES = 2 * 1024 * 1024 * 1024

/** Drops trailing slashes and empty segments; "" stays "" (= the root). */
export function cleanPath(path: string): string {
  const p = path.trim().replace(/\/{2,}/g, '/')
  return p.length > 1 ? p.replace(/\/+$/, '') : p
}

export function isInRoot(path: string, root = FILE_ROOT): boolean {
  return path === root || path.startsWith(`${root}/`)
}

export function baseName(path: string): string {
  return path.slice(path.lastIndexOf('/') + 1)
}

/** The containing directory; never above the root. */
export function parentDir(path: string, root = FILE_ROOT): string {
  if (!isInRoot(path, root) || path === root) return root
  return path.slice(0, path.lastIndexOf('/')) || root
}

export function joinPath(dir: string, name: string): string {
  return `${dir.replace(/\/+$/, '')}/${name}`
}

/** "/www/wwwroot/shop/web" -> [{wwwroot, /www/wwwroot}, {shop, …/shop}, {web, …/shop/web}] */
export function crumbs(path: string, root = FILE_ROOT): { label: string; path: string }[] {
  const out = [{ label: ROOT_LABEL, path: root }]
  if (!isInRoot(path, root) || path === root) return out
  let at = root
  for (const part of path.slice(root.length + 1).split('/')) {
    at = `${at}/${part}`
    out.push({ label: part, path: at })
  }
  return out
}

/** The path as shown to people: relative to the root, "wwwroot/shop/web". */
export function shownPath(path: string, root = FILE_ROOT): string {
  return isInRoot(path, root) ? ROOT_LABEL + path.slice(root.length) : path
}

/** A name for a new file or directory: one segment, nothing that climbs. */
export function nameError(name: string): string {
  if (!name) return 'Nhập tên.'
  if (name === '.' || name === '..') return `“${name}” không dùng làm tên được.`
  if (name.includes('/')) return 'Tên không được chứa dấu “/”.'
  if (name.length > 255) return 'Tên dài tối đa 255 ký tự.'
  return ''
}

export function isArchive(name: string): boolean {
  return /\.(zip|tar\.gz|tgz)$/i.test(name)
}

/** Images the panel shows (the server sends no other type for viewing). */
export function isImage(name: string): boolean {
  return /\.(png|jpe?g|gif|webp|avif|bmp|ico|svg)$/i.test(name)
}
/** larger ones are for downloading (the server's limit) */
export const MAX_VIEW_BYTES = 50 * 1024 * 1024

export function typeLabel(e: Pick<FileEntry, 'type' | 'name' | 'executable'>): string {
  if (e.type === 'dir') return 'Thư mục'
  if (e.type === 'link') return 'Liên kết'
  if (isArchive(e.name)) return 'Gói nén'
  if (isImage(e.name)) return 'Ảnh'
  return e.executable ? 'File chạy được' : 'Tệp'
}

/**
 * A path typed in the location bar, as an absolute path: "/www/wwwroot/shop",
 * "wwwroot/shop" (as shown), "shop/web" (below the root) or a Windows-style
 * "shop\web"; "." and ".." are resolved. null when it lands outside the root.
 */
export function typedPath(text: string, root = FILE_ROOT): string | null {
  let p = text.trim().replace(/\\/g, '/')
  if (!p) return root
  if (p === ROOT_LABEL || p.startsWith(`${ROOT_LABEL}/`)) p = `${root.slice(0, -ROOT_LABEL.length - 1)}/${p}`
  else if (!p.startsWith('/')) p = `${root}/${p}`
  const out: string[] = []
  for (const seg of p.split('/')) {
    if (!seg || seg === '.') continue
    if (seg === '..') out.pop()
    else out.push(seg)
  }
  const abs = `/${out.join('/')}`
  return isInRoot(abs, root) ? abs : null
}
