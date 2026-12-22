// Finds the icon of a file or folder (see fileIconMap.ts).

import type { Theme } from '../../state/theme'
import { BY_EXT, BY_FOLDER, BY_NAME } from './fileIconMap'

const urls = import.meta.glob<string>('../../assets/fileicons/*.svg', { eager: true, query: '?url', import: 'default' })
const urlOf = (icon: string): string | undefined => urls[`../../assets/fileicons/${icon}.svg`]

function invert(m: Record<string, string>): Map<string, string> {
  const out = new Map<string, string>()
  for (const [icon, names] of Object.entries(m)) for (const n of names.split(' ')) out.set(n, icon)
  return out
}
const byExt = invert(BY_EXT)
const byName = invert(BY_NAME)
const byFolder = invert(BY_FOLDER)

export interface IconEntry {
  name: string
  type: string
  executable?: boolean
}

/** The icon's name: the whole file name first, then its longest known extension. */
export function fileIconName(e: IconEntry): string {
  const name = e.name.toLowerCase()
  if (e.type === 'dir') return byFolder.get(name) ?? 'folder'
  const whole = byName.get(name)
  if (whole) return whole
  // ".env.staging" and the like; "Dockerfile.prod"
  if (name.startsWith('.env.')) return byName.get('.env') ?? 'file'
  if (name.startsWith('dockerfile.')) return byName.get('dockerfile') ?? 'file'
  for (let i = name.indexOf('.'); i >= 0; i = name.indexOf('.', i + 1)) {
    const icon = byExt.get(name.slice(i + 1))
    if (icon) return icon
  }
  return e.executable ? 'console' : 'file'
}

/** Some logos are white: on the light theme they have a dark version. */
export function fileIconUrl(e: IconEntry, theme: Theme): string {
  const icon = fileIconName(e)
  return (theme === 'light' ? urlOf(`${icon}_light`) : undefined) ?? urlOf(icon) ?? urlOf('file') ?? ''
}
