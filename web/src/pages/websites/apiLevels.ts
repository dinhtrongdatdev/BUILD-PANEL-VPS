import type { SiteApiReq, TrafficApi } from '../../api/types'
import { num } from '../../utils/format'

/** Response time: "80 ms", "1,4 giây"; "–" when unknown. */
export function ms(v: number): string {
  if (v < 0) return '–'
  return v < 1000 ? `${num(v)} ms` : `${num(v / 1000, 1)} giây`
}

/** How long an API's answer may be kept, in seconds. */
export const CACHE_CHOICES = [1, 5, 10, 30, 60, 300]

export function cacheLabel(sec: number): string {
  return sec >= 60 && sec % 60 === 0 ? `${sec / 60} phút` : `${sec} giây`
}

/** What an API is set to now, to send back with one thing changed. */
export function ruleOf(site: string, r: TrafficApi, others: number): SiteApiReq {
  return {
    name: site,
    path: r.path,
    level: r.level,
    per_min: r.level === 'limit' ? r.per_min : 0,
    conns: r.level === 'limit' ? r.conns : 0,
    others: r.level === 'first' ? others : 0,
    cache_sec: r.cache_sec,
  }
}
