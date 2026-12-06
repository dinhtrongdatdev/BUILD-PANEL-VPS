import { ref, shallowRef } from 'vue'
import { errorMessage, isHandled } from '../api/http'
import type { Page } from '../api/types'
import { toastError } from '../state/toast'

/**
 * Backwards paging over an append-only log: `fetchPage(0)` returns the newest
 * rows, `fetchPage(next_before)` the next older page; next_before 0 = end.
 */
export function usePagedList<T>(fetchPage: (before: number) => Promise<Page<T>>) {
  const items = shallowRef<T[]>([])
  const nextBefore = ref(0)
  const loaded = ref(false)
  const loading = ref(false)
  const loadingMore = ref(false)
  const error = ref('')
  // Bumped on every reload so answers to superseded requests are dropped.
  let generation = 0

  async function reload(): Promise<void> {
    const mine = ++generation
    loading.value = true
    error.value = ''
    try {
      const p = await fetchPage(0)
      if (mine !== generation) return
      items.value = p.items
      nextBefore.value = p.next_before
      loaded.value = true
    } catch (e) {
      if (mine !== generation || isHandled(e)) return
      error.value = errorMessage(e)
    } finally {
      if (mine === generation) loading.value = false
    }
  }

  async function more(): Promise<void> {
    if (loadingMore.value || loading.value || !nextBefore.value) return
    const mine = generation
    loadingMore.value = true
    try {
      const p = await fetchPage(nextBefore.value)
      if (mine !== generation) return
      items.value = items.value.concat(p.items)
      nextBefore.value = p.next_before
    } catch (e) {
      if (mine === generation) toastError(e)
    } finally {
      loadingMore.value = false
    }
  }

  return { items, nextBefore, loaded, loading, loadingMore, error, reload, more }
}
