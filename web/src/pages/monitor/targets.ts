import type { RouteLocationRaw } from 'vue-router'

/** The page of a website or project; the plain project page leads on to that of its runtime. */
export function targetRoute(kind: string, name: string, type = ''): RouteLocationRaw | null {
  if (kind === 'site') return { name: 'website-detail', params: { name } }
  if (kind === 'project') {
    return { name: type === 'python' ? 'python-project-detail' : type === 'node' ? 'node-project-detail' : 'project-detail', params: { name } }
  }
  if (kind === 'service') return { name: 'app-detail', params: { name } }
  return null
}
