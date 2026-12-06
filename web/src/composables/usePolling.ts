import { onBeforeUnmount, onMounted } from 'vue'

/**
 * Runs `task` on mount and then every `intervalMs` after the previous run
 * finished (runs never overlap). Polling stops while the tab is hidden and
 * resumes with an immediate run when it becomes visible again. The signal is
 * aborted when the component unmounts.
 */
export function usePolling(task: (signal: AbortSignal) => Promise<void>, intervalMs: number): { refresh: () => void } {
  let timer: number | undefined
  let controller: AbortController | null = null
  let active = false
  let running = false

  async function run(): Promise<void> {
    window.clearTimeout(timer)
    if (!active || running || document.hidden) return
    running = true
    controller = new AbortController()
    try {
      await task(controller.signal)
    } catch {
      // tasks report their own errors
    } finally {
      running = false
    }
    if (active && !document.hidden) timer = window.setTimeout(run, intervalMs)
  }

  function onVisibility(): void {
    if (document.hidden) window.clearTimeout(timer)
    else void run()
  }

  onMounted(() => {
    active = true
    document.addEventListener('visibilitychange', onVisibility)
    void run()
  })

  onBeforeUnmount(() => {
    active = false
    window.clearTimeout(timer)
    document.removeEventListener('visibilitychange', onVisibility)
    controller?.abort()
  })

  return { refresh: () => void run() }
}
