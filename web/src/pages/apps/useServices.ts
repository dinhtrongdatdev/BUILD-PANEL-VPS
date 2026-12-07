// The service list behind the "Ứng dụng" pages: polled (paused while the
// browser tab is hidden), with the jobs this page started laid over it until
// the server reports them itself.

import { ref, shallowRef } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Job, ServiceInfo } from '../../api/types'
import { usePolling } from '../../composables/usePolling'
import { isRunning } from '../database/shared'

export function useServices(intervalMs = 5000) {
  const services = shallowRef<ServiceInfo[] | null>(null)
  const error = ref('')
  /** a refresh failed after data was already shown: keep it, flag it */
  const stale = ref(false)
  /** jobs started from this page, by service name */
  const started = shallowRef<Record<string, Job>>({})

  // Bumped whenever an action answers, so that a poll already on its way
  // (and carrying the state from before the action) is dropped and redone.
  let epoch = 0

  const poll = usePolling(async (signal) => {
    for (let round = 0; round < 3; round++) {
      const mine = epoch
      try {
        const list = await api.services({ signal })
        if (mine !== epoch) continue
        services.value = list
        error.value = ''
        stale.value = false
      } catch (e) {
        if (mine !== epoch) continue
        if (isHandled(e)) return
        if (services.value) stale.value = true
        else error.value = errorMessage(e)
      }
      return
    }
  }, intervalMs)

  function refresh(): void {
    epoch++
    poll.refresh()
  }

  /** An action answered with a known outcome: show it now, confirm with the server. */
  function patch(name: string, fields: Partial<ServiceInfo>): void {
    if (services.value) services.value = services.value.map((s) => (s.name === name ? { ...s, ...fields } : s))
    refresh()
  }

  function track(name: string, job: Job): void {
    started.value = { ...started.value, [name]: job }
  }

  /** A job followed on this page ended: its last state replaces the one it started with. */
  function settle(job: Job): void {
    const entry = Object.entries(started.value).find(([, j]) => j.id === job.id)
    if (entry) started.value = { ...started.value, [entry[0]]: job }
  }

  /** The job running on the service, if any: the server's copy once it knows the job, else ours. */
  function jobOf(s: ServiceInfo): Job | null {
    const mine = started.value[s.name]
    const server = s.job ?? null
    const j = mine && (!server || server.id !== mine.id) ? mine : server
    return isRunning(j) ? j : null
  }

  return { services, error, stale, refresh, patch, track, settle, jobOf }
}
