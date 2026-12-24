// State and validation of the website settings form (create dialog and the
// "Cài đặt" card). The rules mirror what the server enforces (internal/nginx),
// so mistakes are explained next to the field instead of coming back as one
// API error.

import type { Site, SiteKind, SiteSettings } from '../../api/types'
import { cleanPath, FILE_ROOT } from '../files/paths'

export const MAX_DOMAINS = 30
export const MAX_BODY_MB = 10240
export const MAX_TIMEOUT_SEC = 86400
export const DEFAULT_BODY_MB = 64
export const DEFAULT_TIMEOUT_SEC = 60
/** PHP's run time: 5 s to an hour */
export const PHP_MAX_TIMEOUT_SEC = 3600
export const MAX_CACHE_MINUTES = 1440
export const DEFAULT_CACHE_MINUTES = 10

/** Numbers are kept as typed text so that "abc" can be reported. */
export interface SiteForm {
  /** "" = made from the first domain (create only) */
  name: string
  /** one domain per line (commas and spaces work too) */
  domains: string
  kind: SiteKind
  root: string
  upstream: string
  project: string
  maxBody: string
  timeout: string
  streaming: boolean
  /** requests for /.env, /.git/… reach the application (proxied sites) */
  allowHidden: boolean
  /** PHP websites */
  php: string
  /** "" or "0" = sized for the VPS */
  phpMemory: string
  phpChildren: string
  phpAllowExec: boolean
  fastcgiCache: boolean
  cacheMinutes: string
  /** one folder per line, relative to the website's folder */
  noExecDirs: string
}

export interface SiteFormErrors {
  name: string
  domains: string
  root: string
  upstream: string
  project: string
  maxBody: string
  timeout: string
  php: string
  phpMemory: string
  phpChildren: string
  cacheMinutes: string
  noExecDirs: string
}

export function emptySiteErrors(): SiteFormErrors {
  return {
    name: '',
    domains: '',
    root: '',
    upstream: '',
    project: '',
    maxBody: '',
    timeout: '',
    php: '',
    phpMemory: '',
    phpChildren: '',
    cacheMinutes: '',
    noExecDirs: '',
  }
}

export interface SitePreset {
  kind?: SiteKind
  project?: string
  php?: string
  /** one per line */
  domains?: string
}

export function formForNewSite(preset: SitePreset = {}): SiteForm {
  return {
    name: '',
    domains: preset.domains ?? '',
    kind: preset.kind ?? 'static',
    root: '',
    upstream: '',
    project: preset.project ?? '',
    maxBody: '0',
    timeout: '0',
    streaming: false,
    allowHidden: false,
    php: preset.php ?? '',
    phpMemory: '0',
    phpChildren: '0',
    phpAllowExec: false,
    fastcgiCache: false,
    cacheMinutes: '0',
    noExecDirs: '',
  }
}

function asKind(k: string): SiteKind {
  return k === 'proxy' || k === 'project' || k === 'php' ? k : 'static'
}

export function formFromSite(s: Site): SiteForm {
  return {
    name: s.name,
    domains: s.domains.join('\n'),
    kind: asKind(s.kind),
    root: s.root,
    upstream: s.upstream,
    project: s.project,
    maxBody: String(s.max_body_mb),
    timeout: String(s.timeout_sec),
    streaming: s.streaming,
    allowHidden: s.allow_hidden,
    php: s.php,
    phpMemory: String(s.php_memory_mb),
    phpChildren: String(s.php_children),
    phpAllowExec: s.php_allow_exec,
    fastcgiCache: s.fastcgi_cache,
    cacheMinutes: String(s.cache_minutes),
    noExecDirs: s.noexec_dirs.join('\n'),
  }
}

/** What the server stores for a site (bar the HTTPS switches), as one comparable string. */
export function siteSettingsKey(s: SiteSettings): string {
  return JSON.stringify([
    s.domains,
    s.kind,
    s.root,
    s.upstream,
    s.project,
    s.max_body_mb,
    s.timeout_sec,
    s.streaming,
    s.allow_hidden,
    s.php,
    s.php_memory_mb,
    s.php_children,
    s.php_allow_exec,
    s.fastcgi_cache,
    s.cache_minutes,
    s.noexec_dirs,
  ])
}

/** The form as typed, as one comparable string (to tell whether it was edited). */
export function siteFormKey(f: SiteForm): string {
  return JSON.stringify([
    f.domains,
    f.kind,
    f.root,
    f.upstream,
    f.project,
    f.maxBody,
    f.timeout,
    f.streaming,
    f.allowHidden,
    f.php,
    f.phpMemory,
    f.phpChildren,
    f.phpAllowExec,
    f.fastcgiCache,
    f.cacheMinutes,
    f.noExecDirs,
  ])
}

// ---- domains ----

export interface DomainItem {
  /** as typed */
  input: string
  /** lower case, in xn-- form; "" when it could not be made one */
  domain: string
  /** why it is not usable; "" = fine */
  error: string
  /** an internationalised name that was turned into its xn-- form */
  converted: boolean
}

const LABEL = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/
/** anything but printable ASCII */
const NON_ASCII = /[^\x21-\x7e]/
const IPV4 = /^\d{1,3}(\.\d{1,3}){3}$/

function domainError(d: string): string {
  if (d.length > 253) return 'Tên miền quá dài.'
  if (d.startsWith('*.')) {
    const rest = d.slice(2)
    if (rest.startsWith('*.') || rest.split('.').length < 2) {
      return 'Wildcard có dạng *.example.com: một dấu * ở đầu, sau đó là tên miền.'
    }
    return domainError(rest)
  }
  if (IPV4.test(d) || d.includes(':')) return 'Đây là địa chỉ IP hoặc có port; cần một tên miền.'
  const labels = d.split('.')
  if (labels.length < 2) return 'Thiếu phần đuôi của tên miền (ví dụ .com, .vn).'
  if (labels.some((l) => !LABEL.test(l))) {
    return 'Tên miền chỉ gồm chữ không dấu, chữ số, dấu gạch ngang và dấu chấm (tên miền có dấu: nhập dạng xn--).'
  }
  if (/^\d+$/.test(labels[labels.length - 1])) return 'Phần đuôi của tên miền không thể chỉ là số.'
  return ''
}

/** "Tên-Miền.vn" -> "xn--…" through the browser's URL parser; "" when it cannot. */
function toAscii(d: string): string {
  try {
    const host = new URL(`http://${d}`).hostname
    return host && !NON_ASCII.test(host) ? host : ''
  } catch {
    return ''
  }
}

/**
 * The domains of the text: one per line (commas and spaces also separate),
 * lower-cased, with a pasted scheme or path dropped, duplicates removed.
 */
export function parseDomains(text: string): DomainItem[] {
  const out: DomainItem[] = []
  const seen = new Set<string>()
  for (const raw of text.split(/[\s,;]+/)) {
    if (!raw) continue
    let d = raw
      .toLowerCase()
      .replace(/^[a-z][a-z0-9+.-]*:\/\//, '')
      .replace(/[/?#].*$/, '')
      .replace(/\.$/, '')
    if (!d) continue
    let converted = false
    if (NON_ASCII.test(d)) {
      const wild = d.startsWith('*.') ? '*.' : ''
      const ascii = toAscii(d.slice(wild.length))
      if (ascii) {
        d = wild + ascii
        converted = true
      }
    }
    if (seen.has(d)) continue
    seen.add(d)
    const error = NON_ASCII.test(d) ? 'Tên miền có dấu không chuyển được sang dạng xn--.' : domainError(d)
    out.push({ input: raw, domain: d, error, converted })
  }
  return out
}

/** "*.example.com" -> "wildcard.example.com", as the server names a wildcard site's folder. */
export const wildcardBase = (domain: string): string => domain.replace(/^\*\./, 'wildcard.')

/** The name the server makes from the first domain: "www.example.com" -> "www-example-com". */
export function derivedName(domain: string): string {
  return wildcardBase(domain)
    .replace(/\./g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 63)
    .replace(/-+$/, '')
}

const NAME = /^[a-z0-9][a-z0-9-]{0,62}$/

function nameError(name: string): string {
  if (!NAME.test(name))
    return 'Tên chỉ gồm chữ thường (a–z), chữ số và dấu gạch ngang, tối đa 63 ký tự, không bắt đầu bằng dấu gạch ngang.'
  // GET /api/sites/check is the DNS check, not a site called "check"
  if (name === 'check') return 'Tên “check” được panel dùng riêng, hãy chọn tên khác.'
  return ''
}

// ---- the other fields ----

const UINT = /^\d{1,9}$/
/** what an nginx directive cannot hold */
const UNSAFE = /[\s;{}"'\\$]/

function rootError(root: string): string {
  if (!root.startsWith('/')) return `Thư mục phải là đường dẫn tuyệt đối, ví dụ ${FILE_ROOT}/example.com.`
  if (root === FILE_ROOT || !root.startsWith(`${FILE_ROOT}/`)) return `Thư mục website phải nằm trong ${FILE_ROOT}.`
  if (root.split('/').some((s) => s === '.' || s === '..')) return 'Đường dẫn không được chứa “.” hay “..”.'
  if (UNSAFE.test(root)) return 'Đường dẫn không được chứa khoảng trắng hay các ký tự ; { } " \' \\ $.'
  return ''
}

/** "127.0.0.1:3000" gets "http://" in front; the rest is checked as the server does. */
export function normalizeUpstream(text: string): { value: string; error: string } {
  let v = text.trim()
  if (!v) return { value: '', error: 'Nhập địa chỉ của ứng dụng, ví dụ http://127.0.0.1:3000.' }
  if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(v)) v = `http://${v}`
  const bad = { value: v, error: 'Địa chỉ phải có dạng http://máy:port hoặc https://tên-miền, có thể kèm đường dẫn.' }
  let u: URL
  try {
    u = new URL(v)
  } catch {
    return bad
  }
  if ((u.protocol !== 'http:' && u.protocol !== 'https:') || !u.hostname) return bad
  if (u.username || u.password) return { value: v, error: 'Địa chỉ không được chứa tên đăng nhập hay mật khẩu.' }
  if (u.search || u.hash || v.includes('?') || v.includes('#')) {
    return { value: v, error: 'Địa chỉ không được chứa phần truy vấn (?…) hay #….' }
  }
  if (UNSAFE.test(v)) return { value: v, error: 'Địa chỉ không được chứa khoảng trắng hay các ký tự ; { } " \' \\ $.' }
  return { value: v, error: '' }
}

function uint(text: string): number | null {
  const t = text.trim()
  return UINT.test(t) ? Number(t) : null
}

/**
 * Checks the form. Returns the settings to send, or null with `errors` filled.
 * `https` are the switches of the SSL tab, carried over unchanged.
 */
export function validateSiteForm(
  f: SiteForm,
  errors: SiteFormErrors,
  https: { force_https: boolean; hsts: boolean } = { force_https: false, hsts: false },
): SiteSettings | null {
  Object.assign(errors, emptySiteErrors())

  const items = parseDomains(f.domains)
  const bad = items.find((d) => d.error)
  if (items.length === 0) errors.domains = 'Nhập ít nhất một tên miền.'
  else if (bad) errors.domains = `${bad.domain || bad.input}: ${bad.error}`
  else if (items.length > MAX_DOMAINS) errors.domains = `Tối đa ${MAX_DOMAINS} tên miền cho một website.`

  const name = f.name.trim()
  if (name) errors.name = nameError(name)

  const kind = asKind(f.kind)
  let root = ''
  let upstream = ''
  let project = ''
  let noExec: string[] = []
  if (kind === 'static' || kind === 'php') {
    root = cleanPath(f.root)
    if (root) errors.root = rootError(root)
  }
  if (kind === 'static') {
    // the folder is all a static site needs
  } else if (kind === 'php') {
    if (!f.php) errors.php = 'Chọn phiên bản PHP (cài trong Ứng dụng → PHP nếu chưa có).'
    noExec = parseNoExec(f.noExecDirs)
    const bad = noExec.find((d) => !NOEXEC.test(d) || d.split('/').includes('..'))
    if (bad) errors.noExecDirs = `Thư mục không hợp lệ: ${bad} (đường dẫn tương đối, chỉ chữ, số, . _ - và /).`
    else if (noExec.length > 20) errors.noExecDirs = 'Tối đa 20 thư mục.'
  } else if (kind === 'proxy') {
    const u = normalizeUpstream(f.upstream)
    upstream = u.value
    errors.upstream = u.error
  } else {
    project = f.project.trim()
    if (!project) errors.project = 'Chọn project mà website gửi truy cập tới.'
  }

  const maxBody = uint(f.maxBody)
  if (maxBody === null || maxBody > MAX_BODY_MB) {
    errors.maxBody = `Nhập số MB nguyên từ 0 đến ${MAX_BODY_MB} (0 = ${DEFAULT_BODY_MB} MB).`
  }
  // the timeout only matters for proxied requests and PHP: a static site keeps 0
  const timeout = kind === 'static' ? 0 : uint(f.timeout)
  if (kind === 'php') {
    if (timeout === null || (timeout !== 0 && (timeout < 5 || timeout > PHP_MAX_TIMEOUT_SEC))) {
      errors.timeout = `Nhập số giây từ 5 đến ${PHP_MAX_TIMEOUT_SEC} (0 = ${DEFAULT_TIMEOUT_SEC} giây).`
    }
  } else if (timeout === null || timeout > MAX_TIMEOUT_SEC) {
    errors.timeout = `Nhập số giây nguyên từ 0 đến ${MAX_TIMEOUT_SEC} (0 = ${DEFAULT_TIMEOUT_SEC} giây).`
  }
  const php = kind === 'php'
  const phpMemory = php ? uint(f.phpMemory || '0') : 0
  if (phpMemory === null || (phpMemory !== 0 && (phpMemory < 32 || phpMemory > 4096))) {
    errors.phpMemory = 'Nhập số MB từ 32 đến 4096 (0 = theo VPS).'
  }
  const phpChildren = php ? uint(f.phpChildren || '0') : 0
  if (phpChildren === null || phpChildren > 256) errors.phpChildren = 'Nhập số từ 1 đến 256 (0 = theo VPS).'
  const cacheMinutes = php && f.fastcgiCache ? uint(f.cacheMinutes || '0') : 0
  if (cacheMinutes === null || cacheMinutes > MAX_CACHE_MINUTES) {
    errors.cacheMinutes = `Nhập số phút từ 1 đến ${MAX_CACHE_MINUTES} (0 = ${DEFAULT_CACHE_MINUTES} phút).`
  }

  const invalid = Object.values(errors).some(Boolean)
  if (invalid || maxBody === null || timeout === null || phpMemory === null || phpChildren === null || cacheMinutes === null) {
    return null
  }

  return {
    name,
    domains: items.map((d) => d.domain),
    kind,
    root,
    upstream,
    project,
    force_https: https.force_https,
    hsts: https.hsts,
    max_body_mb: maxBody,
    timeout_sec: timeout,
    streaming: (kind === 'proxy' || kind === 'project') && f.streaming,
    allow_hidden: (kind === 'proxy' || kind === 'project') && f.allowHidden,
    php: php ? f.php : '',
    php_memory_mb: phpMemory,
    php_children: phpChildren,
    php_allow_exec: php && f.phpAllowExec,
    fastcgi_cache: php && f.fastcgiCache,
    cache_minutes: cacheMinutes,
    noexec_dirs: php ? noExec : [],
  }
}

const NOEXEC = /^[A-Za-z0-9_-][A-Za-z0-9._-]{0,63}(\/[A-Za-z0-9_-][A-Za-z0-9._-]{0,63}){0,7}$/

/** One folder per line (commas work too), without leading or trailing slashes. */
export function parseNoExec(text: string): string[] {
  const out: string[] = []
  for (const raw of text.split(/[\n,]+/)) {
    const d = raw.trim().replace(/^\/+|\/+$/g, '')
    if (d && !out.includes(d)) out.push(d)
  }
  return out
}
