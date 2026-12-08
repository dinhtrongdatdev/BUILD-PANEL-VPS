// Where a domain points (GET /api/sites/check), asked by the server so the
// answer is what the VPS itself sees. Answers are kept for a minute and
// shared, so the create dialog, the settings form and the SSL tab do not ask
// for the same name again and again.

import { api } from '../../api'
import type { DomainCheck } from '../../api/types'

const TTL_MS = 60_000

const cache = new Map<string, { at: number; result: DomainCheck }>()
const inflight = new Map<string, Promise<DomainCheck>>()

/** A fresh answer for `domain` that is already known, or null. */
export function cachedCheck(domain: string): DomainCheck | null {
  const hit = cache.get(domain)
  return hit && Date.now() - hit.at < TTL_MS ? hit.result : null
}

/** Asks the server unless a fresh answer is known (`force`: ask anyway). */
export function checkDomain(domain: string, force = false): Promise<DomainCheck> {
  if (!force) {
    const hit = cachedCheck(domain)
    if (hit) return Promise.resolve(hit)
    const running = inflight.get(domain)
    if (running) return running
  }
  const p = api
    .siteCheck(domain)
    .then((result) => {
      cache.set(domain, { at: Date.now(), result })
      return result
    })
    .finally(() => {
      if (inflight.get(domain) === p) inflight.delete(domain)
    })
  inflight.set(domain, p)
  return p
}

export type DnsVerdict = 'here' | 'mixed' | 'elsewhere' | 'none'

/**
 * here: every address is this VPS; mixed: this VPS and others (an AAAA
 * record left pointing elsewhere makes Let's Encrypt fail); elsewhere: only
 * other machines; none: no A/AAAA record.
 */
export function verdict(c: DomainCheck): DnsVerdict {
  if (c.error || c.addresses.length === 0) return 'none'
  if (!c.points_here) return 'elsewhere'
  const mine = new Set(c.server_ips)
  return c.addresses.every((a) => mine.has(a)) ? 'here' : 'mixed'
}

/** The addresses that are not this VPS. */
export function foreign(c: DomainCheck): string[] {
  const mine = new Set(c.server_ips)
  return c.addresses.filter((a) => !mine.has(a))
}

/** "A" for an IPv4 address, "AAAA" for IPv6. */
export const recordType = (ip: string): string => (ip.includes(':') ? 'AAAA' : 'A')
