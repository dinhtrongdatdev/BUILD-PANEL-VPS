// Number wording shared by the "Lưu lượng" page and its dialog.

import { num, pct } from '../../utils/format'

/** Requests per minute over a window: "12" or "0,4". */
export function rpm(req: number, windowMin: number): string {
  const v = req / Math.max(1, windowMin)
  return v > 0 && v < 10 ? num(v, 1) : num(v)
}

/** part of total as a percentage, "–" when there is nothing. */
export function share(part: number, total: number): string {
  return total > 0 ? pct((100 * part) / total) : '–'
}
