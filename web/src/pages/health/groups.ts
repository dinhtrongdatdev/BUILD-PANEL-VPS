// The problem list with the same problem of many websites (or projects,
// tasks, …) in one row: with 100 websites a page stays a page.

import type { HealthCheck } from '../../api/types'
import { found } from '../../utils/search'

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

export function matches(c: HealthCheck, query: string): boolean {
  return found(`${c.where} ${c.title} ${c.value}`, query.trim())
}
