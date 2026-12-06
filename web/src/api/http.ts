// Fetch wrapper for the panel API. Pages never call fetch() directly.
//
//  - non-GET requests always carry a JSON body, Content-Type and the
//    X-Requested-With: vpanel header (CSRF guard on the server)
//  - failures are thrown as ApiError {status, code, message}
//  - 401 -> the session is gone: the registered handler clears local state and
//    routes to /login (unless we are on a login screen)
//  - 403 elevation_required -> ask for a TOTP code, then retry once
//  - a 404 that is not the JSON error envelope -> the server's entrance gate
//    has closed (its cookie expired or our IP changed): every URL now answers
//    a bare 404 and counts as a probe, so the app must stop calling the API
//  - upload() sends a file as the raw body over XMLHttpRequest (fetch cannot
//    report upload progress) and follows exactly the same rules

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  /**
   * Set when the API layer already dealt with the failure (redirected to the
   * login screen, or the user dismissed the 2FA prompt): callers should not
   * surface it again.
   */
  silent = false

  constructor(status: number, code: string, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}

export interface RequestOptions {
  signal?: AbortSignal
  /** Do not treat a 401 as an expired session (startup probe, login form). */
  skipAuthRedirect?: boolean
  /** Do not open the 2FA prompt on 403 elevation_required. */
  skipElevation?: boolean
}

export interface HttpHandlers {
  /** Called on 401. Returns true when it took over (cleared state, redirected). */
  onUnauthorized: () => boolean
  /** Opens the 2FA prompt. Resolves true once the session is elevated. */
  requestElevation: () => Promise<boolean>
  /** The entrance gate closed: the app should stop talking to the API. */
  onGateClosed: () => void
}

let handlers: HttpHandlers = {
  onUnauthorized: () => false,
  requestElevation: () => Promise.resolve(false),
  onGateClosed: () => {},
}

export function configureHttp(h: HttpHandlers): void {
  handlers = h
}

const NETWORK_MESSAGE = 'Không kết nối được tới panel'

function fallbackMessage(status: number): string {
  switch (status) {
    case 400:
      return 'Yêu cầu không hợp lệ'
    case 401:
      return 'Phiên đăng nhập không còn hiệu lực'
    case 403:
      return 'Bạn không có quyền thực hiện thao tác này'
    case 404:
      return 'Không tìm thấy dữ liệu yêu cầu'
    case 413:
      return 'Tệp tải lên quá lớn'
    case 429:
      return 'Bạn thao tác quá nhanh, vui lòng thử lại sau ít phút'
    default:
      return status >= 500 ? 'Panel gặp lỗi, vui lòng thử lại' : `Yêu cầu thất bại (mã ${status})`
  }
}

export function isAbort(e: unknown): boolean {
  return e instanceof DOMException && e.name === 'AbortError'
}

/** Text that is safe to show for any thrown value. */
export function errorMessage(e: unknown): string {
  return e instanceof ApiError ? e.message : 'Đã xảy ra lỗi không mong muốn'
}

/** True when the failure needs no further UI (aborted, or already handled). */
export function isHandled(e: unknown): boolean {
  return isAbort(e) || (e instanceof ApiError && e.silent)
}

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null
}

async function send<T>(method: string, url: string, body: unknown, signal?: AbortSignal): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  const init: RequestInit = { method, headers, credentials: 'same-origin', cache: 'no-store', signal }
  if (method !== 'GET') {
    headers['Content-Type'] = 'application/json'
    headers['X-Requested-With'] = 'vpanel'
    init.body = JSON.stringify(body ?? {})
  }

  let res: Response
  let text: string
  try {
    res = await fetch(url, init)
    text = await res.text()
  } catch (e) {
    if (signal?.aborted || isAbort(e)) throw e
    throw new ApiError(0, 'network', NETWORK_MESSAGE)
  }
  return settle<T>(res.status, text)
}

/** The answer of the server, as the decoded value or a thrown ApiError. */
function settle<T>(status: number, text: string): T {
  let data: unknown = null
  let parsed = true
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      parsed = false
    }
  }

  if (status >= 200 && status < 300) {
    if (!parsed) throw new ApiError(status, 'bad_response', 'Phản hồi từ panel không hợp lệ')
    return (data ?? {}) as T
  }

  const err = isRecord(data) && isRecord(data.error) ? data.error : null
  if (status === 404 && !err) {
    // Real API 404s carry the error envelope; a bare one comes from the gate.
    handlers.onGateClosed()
    const gate = new ApiError(404, 'gate_closed', 'Phiên truy cập panel đã hết hạn')
    gate.silent = true
    throw gate
  }
  const code = err && typeof err.code === 'string' && err.code ? err.code : `http_${status}`
  const message = err && typeof err.message === 'string' && err.message ? err.message : fallbackMessage(status)
  throw new ApiError(status, code, message)
}

export interface UploadOptions extends RequestOptions {
  /** bytes handed to the network so far; starts again from 0 when the file is resent after 2FA */
  onProgress?: (sent: number, total: number) => void
}

function sendRaw<T>(method: string, url: string, data: Blob, opts: UploadOptions): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    const { signal, onProgress } = opts
    const aborted = (): DOMException => new DOMException('Aborted', 'AbortError')
    if (signal?.aborted) {
      reject(aborted())
      return
    }
    const xhr = new XMLHttpRequest()
    const onAbort = (): void => xhr.abort()
    const finish = (): void => signal?.removeEventListener('abort', onAbort)

    xhr.open(method, url)
    xhr.responseType = 'text'
    xhr.setRequestHeader('Accept', 'application/json')
    xhr.setRequestHeader('Content-Type', 'application/octet-stream')
    xhr.setRequestHeader('X-Requested-With', 'vpanel')
    if (onProgress) {
      xhr.upload.onprogress = (e) => {
        if (e.lengthComputable) onProgress(e.loaded, e.total)
      }
    }
    xhr.onload = () => {
      finish()
      try {
        resolve(settle<T>(xhr.status, xhr.responseText))
      } catch (e) {
        reject(e)
      }
    }
    xhr.onerror = xhr.ontimeout = () => {
      finish()
      reject(new ApiError(0, 'network', NETWORK_MESSAGE))
    }
    xhr.onabort = () => {
      finish()
      reject(aborted())
    }
    signal?.addEventListener('abort', onAbort, { once: true })
    xhr.send(data)
  })
}

// One prompt at a time: concurrent requests that all need elevation share it.
let elevation: Promise<boolean> | null = null

function elevate(): Promise<boolean> {
  elevation ??= handlers.requestElevation().finally(() => {
    elevation = null
  })
  return elevation
}

/**
 * Opens the 2FA prompt ahead of a request that is known to need elevation and
 * is expensive to send twice (a large upload). Resolves true once elevated.
 */
export function ensureElevation(): Promise<boolean> {
  return elevate()
}

// The rules every API call follows, whichever transport `attempt` uses.
async function guarded<T>(attempt: () => Promise<T>, opts: RequestOptions): Promise<T> {
  let retried = false
  for (;;) {
    try {
      return await attempt()
    } catch (e) {
      if (!(e instanceof ApiError)) throw e
      if (e.status === 401 && !opts.skipAuthRedirect) {
        e.silent = handlers.onUnauthorized()
        throw e
      }
      if (e.status === 403 && e.code === 'elevation_required' && !opts.skipElevation && !retried) {
        retried = true
        if (await elevate()) continue
        const cancelled = new ApiError(403, 'elevation_cancelled', 'Đã huỷ xác nhận 2FA')
        cancelled.silent = true
        throw cancelled
      }
      throw e
    }
  }
}

export function request<T>(method: string, url: string, body?: unknown, opts: RequestOptions = {}): Promise<T> {
  return guarded(() => send<T>(method, url, body, opts.signal), opts)
}

/**
 * Sends `data` as the raw request body (application/octet-stream) and decodes
 * the JSON answer. Same errors, 401 handling and 2FA retry as request(): after
 * 403 elevation_required the file is sent once more.
 */
export function upload<T>(method: 'PUT' | 'POST', url: string, data: Blob, opts: UploadOptions = {}): Promise<T> {
  return guarded(() => sendRaw<T>(method, url, data, opts), opts)
}

export type Query = Record<string, string | number | undefined>

export function get<T>(path: string, query?: Query, opts?: RequestOptions): Promise<T> {
  let url = path
  if (query) {
    const qs = new URLSearchParams()
    for (const [k, v] of Object.entries(query)) {
      if (v !== undefined && v !== '') qs.set(k, String(v))
    }
    const s = qs.toString()
    if (s) url += `?${s}`
  }
  return request<T>('GET', url, undefined, opts)
}

export function post<T>(path: string, body?: unknown, opts?: RequestOptions): Promise<T> {
  return request<T>('POST', path, body ?? {}, opts)
}
