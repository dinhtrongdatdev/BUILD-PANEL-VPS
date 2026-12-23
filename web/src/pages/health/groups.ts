// The problem list with the same problem of many websites (or projects,
// tasks, …) in one row: with 100 websites a page stays a page.

import type { HealthCheck } from '../../api/types'

export interface ProblemGroup {
  id: string
  /** what the row is about; its level and advice are those of all */
  first: HealthCheck
  checks: HealthCheck[]
}

/** Keeps the server's order (worst first). A check with a repair of its own stays alone. */
export function groupProblems(checks: HealthCheck[]): ProblemGroup[] {
  const by = new Map<string, ProblemGroup>()
  for (const c of checks) {
    const id = c.fix ? c.key : `${c.level}|${c.group}|${c.title}`
    const g = by.get(id)
    if (g) g.checks.push(c)
    else by.set(id, { id, first: c, checks: [c] })
  }
  return [...by.values()]
}

/** "Tiếng Việt" is found by "tieng viet". */
const plain = (s: string): string =>
  s
    .normalize('NFD')
    .replace(/[\u0300-\u036f]/g, '')
    .replace(/đ/gi, 'd')
    .toLowerCase()

export function matches(c: HealthCheck, query: string): boolean {
  const q = plain(query.trim())
  return !q || plain(`${c.where} ${c.title} ${c.value}`).includes(q)
}
