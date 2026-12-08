// The editable firewall policy: a working copy, how it compares with what is
// applied, and the checks run before sending it (the server refuses the same
// lock-outs; saying it here first is friendlier).

import type { FirewallRule, FirewallRules, FirewallRulesSet } from '../../api/types'
import { canonicalPrefix, coveringEntry, displayPrefix, isEverything } from './net'

export const PORT_MIN = 1
export const PORT_MAX = 65535
export const COMMENT_MAX = 80

export function validPort(n: number): boolean {
  return Number.isInteger(n) && n >= PORT_MIN && n <= PORT_MAX
}

export function portLabel(r: Pick<FirewallRule, 'port' | 'port_end'>): string {
  return r.port_end ? `${r.port}-${r.port_end}` : String(r.port)
}

/** "8080" or "3000-3010" (also "3000:3010"). */
export function parsePortSpec(text: string): { port: number; port_end: number } | { error: string } {
  const s = text.trim()
  if (!s) return { error: 'Nhập port hoặc dải port.' }
  let m = /^(\d{1,5})$/.exec(s)
  if (m) {
    const port = Number(m[1])
    if (!validPort(port)) return { error: `Port phải từ ${PORT_MIN} đến ${PORT_MAX}.` }
    return { port, port_end: 0 }
  }
  m = /^(\d{1,5})\s*[-:]\s*(\d{1,5})$/.exec(s)
  if (m) {
    const port = Number(m[1])
    const end = Number(m[2])
    if (!validPort(port) || !validPort(end)) return { error: `Port phải từ ${PORT_MIN} đến ${PORT_MAX}.` }
    if (end <= port) return { error: 'Port cuối của dải phải lớn hơn port đầu.' }
    return { port, port_end: end }
  }
  return { error: 'Nhập một port (8080) hoặc một dải port (3000-3010).' }
}

export function sameRule(a: FirewallRule, b: FirewallRule): boolean {
  return (
    a.proto === b.proto &&
    a.port === b.port &&
    (a.port_end || 0) === (b.port_end || 0) &&
    (canonicalPrefix(a.source) ?? a.source) === (canonicalPrefix(b.source) ?? b.source)
  )
}

/** The editable part of `r`, as a fresh copy. */
export function toSet(r: FirewallRules): FirewallRulesSet {
  return {
    web_ports: [...r.web_ports].sort((a, b) => a - b),
    ssh_rate_limit: r.ssh_rate_limit,
    panel_allow: [...r.panel_allow],
    deny: [...r.deny],
    extra: r.extra.map((x) => ({ ...x })),
  }
}

/** Compares two sets regardless of how addresses are spelled. */
export function setKey(s: FirewallRulesSet): string {
  const canon = (list: string[]): string[] => list.map((x) => canonicalPrefix(x) ?? x)
  return JSON.stringify([
    [...s.web_ports].sort((a, b) => a - b),
    s.ssh_rate_limit,
    canon(s.panel_allow),
    canon(s.deny),
    s.extra.map((x) => [x.proto, x.port, x.port_end || 0, canonicalPrefix(x.source) ?? x.source, x.comment]),
  ])
}

/** What would cut the administrator off: the server refuses these. */
export function lockouts(s: FirewallRulesSet, yourIp: string): string[] {
  const out: string[] = []
  const all = s.deny.filter(isEverything)
  if (all.length) {
    out.push(
      `Không thể chặn vĩnh viễn ${all.map(displayPrefix).join(', ')}: dải /0 là toàn bộ Internet, máy chủ sẽ không ai vào được.`,
    )
  }
  if (!yourIp) return out
  const denied = coveringEntry(s.deny, yourIp)
  if (denied) {
    out.push(
      `Danh sách chặn vĩnh viễn có ${displayPrefix(denied)}, trùng với IP của bạn (${yourIp}): áp dụng sẽ tự khóa bạn khỏi máy chủ.`,
    )
  }
  if (s.panel_allow.length && !coveringEntry(s.panel_allow, yourIp)) {
    out.push(
      `Danh sách IP được vào panel không có IP của bạn (${yourIp}): áp dụng sẽ khóa bạn khỏi panel. Hãy thêm IP của bạn hoặc để trống danh sách.`,
    )
  }
  return out
}

/** Allowed, but worth a second look. */
export function cautions(s: FirewallRulesSet, sshPorts: number[], panelPort: number): string[] {
  const out: string[] = []
  const missing = [80, 443].filter((p) => !s.web_ports.includes(p))
  if (missing.length) {
    out.push(
      `Port ${missing.join(' và ')} không mở: website trên máy chủ sẽ không truy cập được qua ${missing
        .map((p) => (p === 80 ? 'HTTP' : 'HTTPS'))
        .join(' và ')}.`,
    )
  }
  const open = s.extra.filter((x) => !x.source && x.proto === 'tcp' && [3306, 6379, 5432, 27017].some((p) => inRule(x, p)))
  if (open.length) {
    out.push(
      'Có luật mở port cơ sở dữ liệu (3306, 6379, 5432, 27017) cho mọi IP: chỉ nên mở cho IP cụ thể, vì các port này bị dò liên tục.',
    )
  }
  if (panelPort > 0 && s.panel_allow.length) {
    const bypass = s.extra.filter((x) => x.proto === 'tcp' && inRule(x, panelPort))
    if (bypass.length) {
      out.push(
        `Luật mở thêm port ${bypass.map(portLabel).join(', ')} gồm cả port panel (${panelPort}): địa chỉ khớp luật đó vào được panel dù không có trong danh sách IP được phép.`,
      )
    }
  }
  const dup = s.extra.filter((x) => x.proto === 'tcp' && !x.source && sshPorts.some((p) => inRule(x, p)))
  if (dup.length) {
    out.push('Có luật mở lại port SSH: port SSH đã được mở sẵn, luật đó là thừa.')
  }
  return out
}

function inRule(r: FirewallRule, port: number): boolean {
  return r.port_end ? port >= r.port && port <= r.port_end : port === r.port
}
