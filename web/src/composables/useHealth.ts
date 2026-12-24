// The health summary (GET /api/health), shared by everything that shows it:
// the sidebar badge, the overview's verdict and the "Sự cố" page. One request
// at most once a minute (the server re-evaluates its checks that often), and
// only while some mounted component uses it and the browser tab is visible.
// The layout uses it for the badge, so pages that also do never add requests.

import { computed, onBeforeUnmount, onMounted, ref, shallowRef } from 'vue'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { HealthResp } from '../api/types'

const INTERVAL_MS = 60_000

const health = shallowRef<HealthResp | null>(null)
/** the first load failed (nothing to show) */
const error = ref('')
/** a refresh failed after data was already shown: keep it, flag it */
const stale = ref(false)
const loading = ref(false)

let users = 0
/** Date.now() of the last answer (or real failure); 0 = never */
let fetchedAt = 0
let timer: number | undefined
let controller: AbortController | null = null
let inflight: Promise<void> | null = null

function schedule(): void {
  window.clearTimeout(timer)
  if (users === 0 || document.hidden || inflight) return
  timer = window.setTimeout(() => void fetchNow(), Math.max(0, fetchedAt + INTERVAL_MS - Date.now()))
}

function fetchNow(): Promise<void> {
  if (inflight) return inflight
  window.clearTimeout(timer)
  const ctl = new AbortController()
  controller = ctl
  loading.value = true
  inflight = (async () => {
    try {
      const r = await api.health({ signal: ctl.signal })
      if (ctl.signal.aborted) return
      health.value = r
      error.value = ''
      stale.value = false
      fetchedAt = Date.now()
    } catch (e) {
      if (isHandled(e) || ctl.signal.aborted) return
      fetchedAt = Date.now()
      if (health.value) stale.value = true
      else error.value = errorMessage(e)
    } finally {
      loading.value = false
      inflight = null
      if (controller === ctl) controller = null
      schedule()
    }
  })()
  return inflight
}

function onVisibility(): void {
  if (document.hidden) window.clearTimeout(timer)
  else schedule()
}

/** Subscribes the calling component; polling runs while at least one is mounted. */
export function useHealth() {
  onMounted(() => {
    if (users++ === 0) document.addEventListener('visibilitychange', onVisibility)
    schedule()
  })

  onBeforeUnmount(() => {
    if (--users > 0) return
    // Signed out (or the gate closed): forget everything, the next session starts fresh.
    document.removeEventListener('visibilitychange', onVisibility)
    window.clearTimeout(timer)
    controller?.abort()
    health.value = null
    error.value = ''
    stale.value = false
    fetchedAt = 0
  })

  return { health, error, stale, loading, refresh: fetchNow }
}

/** Problems right now: checks at warn or crit that are not ignored. */
export const healthCounts = computed(() => {
  let crit = 0
  let warn = 0
  for (const c of health.value?.checks ?? []) {
    if (c.ignored) continue
    if (c.level === 'crit') crit++
    else if (c.level === 'warn') warn++
  }
  return { crit, warn, problems: crit + warn }
})

/**
 * Whether a newer VPanel release is out, and its tag ("v0.5.0", or "" if not
 * given): the check "sys:panel-update" is info while an update is available
 * (and warn after a failed one, which the problem count already covers).
 */
export const panelUpdate = computed(() => {
  const c = health.value?.checks.find((x) => x.key === 'sys:panel-update' && x.level === 'info')
  return c ? { tag: c.value } : null
})

/** "1 sự cố nghiêm trọng, 2 cảnh báo"; "" when there is none. */
export function problemText(crit: number, warn: number): string {
  const parts: string[] = []
  if (crit) parts.push(`${crit} sự cố nghiêm trọng`)
  if (warn) parts.push(`${warn} cảnh báo`)
  return parts.join(', ')
}
