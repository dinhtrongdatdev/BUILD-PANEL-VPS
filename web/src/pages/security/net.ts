// IP addresses and CIDR blocks for the firewall editor, parsed the way the
// server does (Go's net/netip): an address alone is a /32 (/128) block, a
// block is masked ("10.1.2.3/8" is 10.0.0.0/8), IPv4-mapped IPv6 becomes
// IPv4. Used to validate input, to spell entries the way the server will
// store them, and to tell whether a list covers the caller's own address.

export interface Addr {
  v4: boolean
  /** 4 or 16 bytes */
  bytes: number[]
}

export interface Prefix extends Addr {
  bits: number
}

function parseV4(s: string): number[] | null {
  const parts = s.split('.')
  if (parts.length !== 4) return null
  const out: number[] = []
  for (const p of parts) {
    // no leading zeros (netip refuses them: they read as octal elsewhere)
    if (!/^(0|[1-9]\d{0,2})$/.test(p)) return null
    const n = Number(p)
    if (n > 255) return null
    out.push(n)
  }
  return out
}

function parseV6(s: string): number[] | null {
  if (!s.includes(':') || s.includes('%')) return null
  let tail: number[] = []
  let text = s
  // an embedded IPv4 address at the end: ::ffff:1.2.3.4
  const lastColon = text.lastIndexOf(':')
  const last = text.slice(lastColon + 1)
  if (last.includes('.')) {
    const v4 = parseV4(last)
    if (!v4) return null
    tail = [(v4[0] << 8) | v4[1], (v4[2] << 8) | v4[3]]
    text = text.slice(0, lastColon + 1)
    // "::1.2.3.4" leaves "::", "1::1.2.3.4" leaves "1::", "1:2:3:4:5:6:1.2.3.4" leaves "1:2:3:4:5:6:"
    if (text.endsWith(':') && !text.endsWith('::')) text = text.slice(0, -1)
  }
  const halves = text.split('::')
  if (halves.length > 2) return null
  const group = (g: string): number | null => (/^[0-9a-fA-F]{1,4}$/.test(g) ? parseInt(g, 16) : null)
  const read = (h: string): number[] | null => {
    if (h === '') return []
    const out: number[] = []
    for (const g of h.split(':')) {
      const n = group(g)
      if (n === null) return null
      out.push(n)
    }
    return out
  }
  const head = read(halves[0])
  if (!head) return null
  let groups: number[]
  if (halves.length === 2) {
    const rest = read(halves[1])
    if (!rest) return null
    const known = head.length + rest.length + tail.length
    if (known > 7) return null
    groups = [...head, ...Array<number>(8 - known).fill(0), ...rest, ...tail]
  } else {
    groups = [...head, ...tail]
    if (groups.length !== 8) return null
  }
  const bytes: number[] = []
  for (const g of groups) bytes.push(g >> 8, g & 0xff)
  return bytes
}

/** A single address; IPv4-mapped IPv6 comes back as IPv4. */
export function parseAddr(text: string): Addr | null {
  const s = text.trim()
  const v4 = parseV4(s)
  if (v4) return { v4: true, bytes: v4 }
  const v6 = parseV6(s)
  if (!v6) return null
  const mapped = v6.slice(0, 10).every((b) => b === 0) && v6[10] === 0xff && v6[11] === 0xff
  return mapped ? { v4: true, bytes: v6.slice(12) } : { v4: false, bytes: v6 }
}

/** An address or a CIDR block, masked. */
export function parsePrefix(text: string): Prefix | null {
  const s = text.trim()
  const slash = s.indexOf('/')
  if (slash < 0) {
    const a = parseAddr(s)
    return a ? { ...a, bits: a.v4 ? 32 : 128 } : null
  }
  const bitsText = s.slice(slash + 1)
  if (!/^(0|[1-9]\d{0,2})$/.test(bitsText)) return null
  const bits = Number(bitsText)
  const head = s.slice(0, slash)
  // with a length, netip keeps an IPv4-mapped address as IPv6
  const v4 = parseV4(head)
  const bytes = v4 ?? parseV6(head)
  if (!bytes) return null
  const isV4 = !!v4
  if (bits > (isV4 ? 32 : 128)) return null
  return { v4: isV4, bytes: mask(bytes, bits), bits }
}

function mask(bytes: number[], bits: number): number[] {
  return bytes.map((b, i) => {
    const keep = Math.min(8, Math.max(0, bits - i * 8))
    return keep === 8 ? b : b & ((0xff << (8 - keep)) & 0xff)
  })
}

function formatV6(bytes: number[]): string {
  const g: number[] = []
  for (let i = 0; i < 16; i += 2) g.push((bytes[i] << 8) | bytes[i + 1])
  // the longest run of two or more zero groups becomes "::" (the first one on a tie)
  let best = -1
  let bestLen = 0
  for (let i = 0; i < 8; ) {
    if (g[i] !== 0) {
      i++
      continue
    }
    let j = i
    while (j < 8 && g[j] === 0) j++
    if (j - i > bestLen && j - i >= 2) {
      best = i
      bestLen = j - i
    }
    i = j
  }
  const hex = (a: number[]): string => a.map((n) => n.toString(16)).join(':')
  if (best < 0) return hex(g)
  return `${hex(g.slice(0, best))}::${hex(g.slice(best + bestLen))}`
}

export function formatAddr(a: Addr): string {
  return a.v4 ? a.bytes.join('.') : formatV6(a.bytes)
}

/** As the server stores it: "203.0.113.7/32", "10.0.0.0/8", "2001:db8::/32". */
export function formatPrefix(p: Prefix): string {
  return `${formatAddr(p)}/${p.bits}`
}

/** For display: a single-address block without its length. */
export function displayPrefix(text: string): string {
  const p = parsePrefix(text)
  if (!p) return text
  return p.bits === (p.v4 ? 32 : 128) ? formatAddr(p) : formatPrefix(p)
}

/** The canonical spelling of an address or block, or null if it is neither. */
export function canonicalPrefix(text: string): string | null {
  const p = parsePrefix(text)
  return p ? formatPrefix(p) : null
}

export function canonicalAddr(text: string): string | null {
  const a = parseAddr(text)
  return a ? formatAddr(a) : null
}

/** The block covers the address. */
export function prefixContains(p: Prefix, a: Addr): boolean {
  if (p.v4 !== a.v4) return false
  const masked = mask(a.bytes, p.bits)
  return masked.every((b, i) => b === p.bytes[i])
}

/** The first entry of `list` that covers `ip`, or "" (also when `ip` is not an address). */
export function coveringEntry(list: string[], ip: string): string {
  const a = parseAddr(ip)
  if (!a) return ''
  for (const s of list) {
    const p = parsePrefix(s)
    if (p && prefixContains(p, a)) return s
  }
  return ''
}

export function prefixError(text: string): string {
  const s = text.trim()
  if (!s) return 'Nhập địa chỉ IP hoặc dải CIDR.'
  return parsePrefix(s) ? '' : `“${s}” không phải địa chỉ IP hay dải CIDR hợp lệ (ví dụ 203.0.113.7 hoặc 10.0.0.0/8).`
}

export function addrError(text: string): string {
  const s = text.trim()
  if (!s) return 'Nhập địa chỉ IP.'
  if (s.includes('/')) return 'Chỉ nhập một địa chỉ IP, không nhập dải CIDR.'
  return parseAddr(s) ? '' : `“${s}” không phải địa chỉ IP hợp lệ.`
}

/** A /0 block: every address of its family. */
export function isEverything(text: string): boolean {
  const p = parsePrefix(text)
  return !!p && p.bits === 0
}
