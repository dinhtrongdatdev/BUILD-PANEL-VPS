import { num } from '../../utils/format'

/** Response time: "80 ms", "1,4 giây"; "–" when unknown. */
export function ms(v: number): string {
  if (v < 0) return '–'
  return v < 1000 ? `${num(v)} ms` : `${num(v / 1000, 1)} giây`
}
