// Labels on files and folders: the administrator's tags and note, and the
// projects and websites the panel finds in a folder.

import type { FileUse } from '../../api/types'

const KIND: Record<string, string> = { go: 'Go', python: 'Python', node: 'Node.js', website: 'Web' }

/** "Python · hello" */
export function useLabel(u: FileUse): string {
  return `${KIND[u.kind] ?? u.kind} · ${u.name}`
}
