import { onActivated, onDeactivated, ref, shallowRef, type Ref, type ShallowRef } from 'vue'
import { ApiError, errorMessage, isHandled } from '../../api/http'
import { usePolling } from '../../composables/usePolling'

// The last lines of a journal-backed log, then (while `follow` is on) only
// the newer ones, asked for with the cursor of the previous answer. Same
// rules as LogViewer: a change of filter (restart) starts over from the last
// lines; answers about the previous filter are dropped. The tabs of the Logs
// page live in a KeepAlive, so a hidden tab stops asking.

export interface TailPage<E> {
  entries: E[]
  /** pass back as `after`; "" = nothing new, keep the one we have */
  cursor: string
}

export interface TailOptions<E, L> {
  /** `after` empty: the last `lines` entries; otherwise only newer ones (oldest first) */
  load: (p: { lines: number; after?: string }, signal: AbortSignal) => Promise<TailPage<E>>
  /** how many lines the first load asks for */
  initial: () => number
  /** an entry as shown; `id` is a stable key */
  toLine: (e: E, id: number) => L
  /** lines kept on screen; older ones are dropped */
  max?: number
  intervalMs?: number
}

export interface LogTail<L> {
  /** oldest first */
  lines: ShallowRef<L[]>
  loaded: Ref<boolean>
  /** the first load failed */
  error: Ref<string>
  /** a later refresh failed: the lines shown are kept */
  stale: Ref<boolean>
  follow: Ref<boolean>
  /** the filter changed: start over from the last lines */
  restart: () => void
  /** empties the view only: the cursor stays, so just newer lines arrive */
  clear: () => void
  refresh: () => void
  /** called after lines were added (to keep a scrolled view at its end) */
  onAppend: (fn: () => void) => void
}

/** when an answer is a full page there is probably more: ask again at once, at most this often */
const CATCH_UP = 5
const PAGE = 500

export function useLogTail<E, L>(opts: TailOptions<E, L>): LogTail<L> {
  const max = opts.max ?? 2000
  const lines = shallowRef<L[]>([])
  const loaded = ref(false)
  const error = ref('')
  const stale = ref(false)
  const follow = ref(true)

  let seq = 0
  let cursor = ''
  let epoch = 0
  /** the server refused the filter (400): asking again would only fail the same way */
  let refused = false
  /** the tab is showing (KeepAlive) */
  let shown = true
  let appended: (() => void) | null = null

  function show(entries: E[], replace: boolean): void {
    if (!entries.length && !replace) return
    const added = entries.map((e) => opts.toLine(e, ++seq))
    let next = replace ? added : lines.value.concat(added)
    if (next.length > max) next = next.slice(next.length - max)
    lines.value = next
    appended?.()
  }

  /** One round of reading for the filter as it is when called; false once it changed meanwhile. */
  async function pull(signal: AbortSignal): Promise<boolean> {
    const mine = epoch
    try {
      for (let round = 0; round < CATCH_UP; round++) {
        const after = cursor
        const lines = after ? PAGE : opts.initial()
        const r = await opts.load({ lines, after: after || undefined }, signal)
        if (mine !== epoch) return false
        if (r.cursor) cursor = r.cursor
        // Without a cursor the answer is the whole tail again, not an increment.
        show(r.entries, !after)
        loaded.value = true
        error.value = ''
        stale.value = false
        if (!after || r.entries.length < PAGE) break
      }
    } catch (e) {
      if (mine !== epoch) return false
      if (isHandled(e)) return true
      if (e instanceof ApiError && e.status === 400) {
        refused = true
        loaded.value = false
        lines.value = []
        error.value = errorMessage(e)
      } else if (loaded.value) {
        stale.value = true
      } else {
        error.value = errorMessage(e)
      }
    }
    return true
  }

  const poll = usePolling(
    async (signal) => {
      // the filter may change while a request is on its way: then read the new one at once
      for (let i = 0; i < 3; i++) {
        if (!shown || refused || (loaded.value && !follow.value)) return
        if (await pull(signal)) return
      }
    },
    opts.intervalMs ?? 3000,
  )

  onActivated(() => {
    if (shown) return
    shown = true
    poll.refresh()
  })
  onDeactivated(() => {
    shown = false
  })

  function restart(): void {
    epoch++
    cursor = ''
    refused = false
    lines.value = []
    loaded.value = false
    error.value = ''
    stale.value = false
    poll.refresh()
  }

  return {
    lines,
    loaded,
    error,
    stale,
    follow,
    restart,
    clear: () => {
      lines.value = []
    },
    refresh: () => poll.refresh(),
    onAppend: (fn) => {
      appended = fn
    },
  }
}
