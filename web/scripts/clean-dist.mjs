// Empties the embedded build directory before `vite build`, keeping `.keep`
// (the Go side embeds this directory, so it must always exist and be non-empty).
import { existsSync, mkdirSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const dist = resolve(here, '..', '..', 'internal', 'webui', 'dist')

if (!dist.endsWith(join('internal', 'webui', 'dist')) || dist.split(sep).length < 4) {
  throw new Error(`refusing to clean unexpected directory: ${dist}`)
}

mkdirSync(dist, { recursive: true })
for (const name of readdirSync(dist)) {
  if (name === '.keep') continue
  rmSync(join(dist, name), { recursive: true, force: true })
}
const keep = join(dist, '.keep')
if (!existsSync(keep)) writeFileSync(keep, '')
