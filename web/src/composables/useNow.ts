import { onBeforeUnmount, onMounted, ref, type Ref } from 'vue'
import { nowSec } from '../utils/format'

/** Current unix time, refreshed periodically, for "x phút trước" labels. */
export function useNow(intervalMs = 30_000): Ref<number> {
  const now = ref(nowSec())
  let timer: number | undefined
  onMounted(() => {
    timer = window.setInterval(() => {
      now.value = nowSec()
    }, intervalMs)
  })
  onBeforeUnmount(() => window.clearInterval(timer))
  return now
}
