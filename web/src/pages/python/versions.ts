/** "3.13.1" (or "3.13") → "3.13". */
export function MinorOf(v: string): string {
  const p = v.split('.')
  return p.length >= 2 ? `${p[0]}.${p[1]}` : ''
}
