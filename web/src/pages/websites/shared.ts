// What the Website pages (list, detail, the project's "Tên miền" card) have
// in common: how a site's kind and certificate are shown, and its links.

import type { LogSource } from '../../components/LogViewer.vue'
import type { Site, SiteCert, SiteSettings } from '../../api/types'
import type { IconName } from '../../components/ui/icons'
import { dateOnly } from '../../utils/format'
import type { Tone } from '../database/shared'

export const DAY = 86400
/** below this many days left a certificate is shown as a warning, below CRIT_DAYS as critical */
export const WARN_DAYS = 21
export const CRIT_DAYS = 7

export const LE_AGREEMENT_URL = 'https://letsencrypt.org/repository/'

export interface KindInfo {
  value: 'static' | 'php' | 'proxy' | 'project'
  label: string
  /** what it is for, under the label in the form */
  desc: string
  icon: IconName
}

export const KINDS: KindInfo[] = [
  {
    value: 'static',
    label: 'Website tĩnh',
    desc: 'HTML, CSS, JS hoặc trang đã build sẵn, nằm trong một thư mục.',
    icon: 'folder',
  },
  {
    value: 'php',
    label: 'PHP',
    desc: 'WordPress, Laravel… chạy bằng php-fpm riêng của website, phiên bản PHP tuỳ chọn.',
    icon: 'code',
  },
  {
    value: 'proxy',
    label: 'Reverse proxy',
    desc: 'Chuyển tiếp tới một ứng dụng đang chạy (Node.js, Python, Docker…) theo địa chỉ của nó.',
    icon: 'swap',
  },
  {
    value: 'project',
    label: 'Project',
    desc: 'Tới một project Go, Python hoặc Node.js của panel; website tự theo port của project.',
    icon: 'box',
  },
]

/** "Tĩnh", "Proxy", "Go project shop" */
export function kindText(s: Pick<SiteSettings, 'kind' | 'project'> & { php?: string }): string {
  switch (s.kind) {
    case 'static':
      return 'Tĩnh'
    case 'php':
      return s.php ? `PHP ${s.php}` : 'PHP'
    case 'proxy':
      return 'Proxy'
    case 'project':
      return s.project ? `Project ${s.project}` : 'Project'
    default:
      return s.kind || 'Không rõ'
  }
}

/** The certificate's names include `domain`, exactly or through a one-level wildcard ("*.example.com"). */
export function covers(names: string[], domain: string): boolean {
  const d = domain.toLowerCase()
  return names.some((n) => {
    const name = n.toLowerCase()
    if (name === d) return true
    if (!name.startsWith('*.')) return false
    const dot = d.indexOf('.')
    return dot > 0 && d.slice(dot + 1) === name.slice(2)
  })
}

/** The site's names its certificate does not cover ([] without a certificate). */
export function uncovered(site: Site): string[] {
  if (!site.cert.mode) return []
  return site.domains.filter((d) => !covers(site.cert.domains, d))
}

export const isWildcard = (domain: string): boolean => domain.startsWith('*.')

/** The site's first "*." name, "" when it has none. */
export const wildcardOf = (site: Site): string => site.domains.find(isWildcard) ?? ''

/**
 * https:// when the certificate covers the name, http:// otherwise. The
 * default is the first name that is not a wildcard; a wildcard opens www.
 * under it, which it serves.
 */
export function siteLink(
  site: Site,
  domain = site.domains.find((d) => !isWildcard(d)) ?? site.domains[0] ?? '',
): string {
  const host = isWildcard(domain) ? `www.${domain.slice(2)}` : domain
  const https = !!site.cert.mode && covers(site.cert.domains, host)
  return `${https ? 'https' : 'http'}://${host}`
}

export const isSslRunning = (site: Site): boolean => site.job?.state === 'running'

/** The settings part of a site, as the update endpoint takes it. */
export function settingsOf(s: Site): SiteSettings {
  return {
    name: s.name,
    domains: [...s.domains],
    kind: s.kind,
    root: s.root,
    upstream: s.upstream,
    project: s.project,
    force_https: s.force_https,
    hsts: s.hsts,
    max_body_mb: s.max_body_mb,
    timeout_sec: s.timeout_sec,
    streaming: s.streaming,
    allow_hidden: s.allow_hidden,
    php: s.php,
    php_memory_mb: s.php_memory_mb,
    php_children: s.php_children,
    php_allow_exec: s.php_allow_exec,
    fastcgi_cache: s.fastcgi_cache,
    cache_minutes: s.cache_minutes,
    noexec_dirs: [...s.noexec_dirs],
  }
}

export interface CertState {
  /** there is a certificate */
  has: boolean
  /** "Let's Encrypt · YR1", "Tải lên", "Chưa có" */
  label: string
  tone: Tone
  /** days until it expires (fractional, negative once expired) */
  days: number
  /** "còn 82 ngày", "đã hết hạn" */
  left: string
  /** "05/03/2027" */
  expires: string
  test: boolean
}

export function daysLeftText(days: number): string {
  if (days <= 0) return 'đã hết hạn'
  if (days < 1) return 'còn dưới 1 ngày'
  return `còn ${Math.floor(days)} ngày`
}

export function daysTone(days: number): Tone {
  if (days < CRIT_DAYS) return 'danger'
  if (days < WARN_DAYS) return 'warn'
  return 'ok'
}

export function certState(c: SiteCert, now: number): CertState {
  if (!c.mode) return { has: false, label: 'Chưa có', tone: 'neutral', days: 0, left: '', expires: '', test: false }
  const days = c.not_after ? (c.not_after - now) / DAY : 0
  const label =
    c.mode === 'letsencrypt'
      ? c.test
        ? c.issuer || 'CA thử nghiệm'
        : `Let's Encrypt${c.issuer ? ` · ${c.issuer}` : ''}`
      : c.mode === 'custom'
        ? 'Tải lên'
        : c.mode
  return {
    has: true,
    label,
    tone: daysTone(days),
    days,
    left: daysLeftText(days),
    expires: dateOnly(c.not_after),
    test: c.test,
  }
}

/** Who issued it: "Let's Encrypt (YR1)", "Sectigo Limited (Sectigo RSA …)". */
export function issuerText(c: SiteCert): string {
  if (c.mode === 'letsencrypt' && !c.test) return c.issuer ? `Let's Encrypt (${c.issuer})` : "Let's Encrypt"
  const org = c.issuer_org
  const name = c.issuer
  if (org && name && org !== name) return `${org} (${name})`
  return org || name || 'Không rõ'
}

export const LOG_SOURCES: LogSource[] = [
  {
    id: 'access',
    label: 'Truy cập (access.log)',
    subtitle: 'Mỗi yêu cầu tới website, theo định dạng combined của nginx; trả lỗi 4xx/5xx được tô màu.',
    empty: 'Chưa có truy cập nào được ghi lại.',
  },
  {
    id: 'error',
    label: 'Lỗi (error.log)',
    subtitle: 'Lỗi và cảnh báo của nginx cho website này: không tìm thấy file, ứng dụng không trả lời…',
    empty: 'Chưa có lỗi nào được ghi lại.',
  },
]

/** "A" for an IPv4 address, "AAAA" for IPv6. */
export const recordType = (ip: string): string => (ip.includes(':') ? 'AAAA' : 'A')
