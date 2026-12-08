<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, useId } from 'vue'
import { api } from '../../api'
import { ApiError, isAbort, isHandled } from '../../api/http'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BrandMark from '../../components/ui/BrandMark.vue'
import { popModal, pushModal } from '../../composables/modalStack'
import { useNow } from '../../composables/useNow'
import { session } from '../../state/session'
import { duration, nowSec } from '../../utils/format'

// Covers the whole app while the VPS restarts. Asks /api/auth/me every 5 s,
// shrugging off failures (they are the point), and reloads the page once the
// panel answers again after having gone away; the session survives a reboot.
// Should no failure be seen at all (a quick boot between two polls), an answer
// still counts once the VPS's uptime says it booted after the reboot moment.
// After 5 minutes it stops and offers to keep waiting.
const props = defineProps<{
  /** unix s when the reboot was due */
  at: number
}>()

const FIRST_POLL_MS = 3000
const POLL_MS = 5000
/** a server going down may accept the connection and never answer */
const REQUEST_MS = 8000
const GIVE_UP_MS = 5 * 60_000
const RELOAD_MS = 2500
/** clock difference between browser and server tolerated by the uptime check */
const SKEW_SEC = 60

/** pending: still the old system answering; down: no answer; up: back, reloading */
type Stage = 'pending' | 'down' | 'up' | 'timeout'

const stage = ref<Stage>('pending')
const since = ref(nowSec())
const now = useNow(1000)
const titleId = useId()
const title = ref<HTMLElement | null>(null)
const key = Symbol('reboot-wait')
const layer = ref(1)

let begun = Date.now()
let sawDown = false
let timer: number | undefined
let controller: AbortController | null = null
let alive = true

/** Whether the panel that answered runs on a freshly started system. */
async function rebooted(signal: AbortSignal): Promise<boolean> {
  if (sawDown) return true
  if (nowSec() < props.at + 15) return false
  try {
    const st = await api.systemUpdates({ signal })
    return st.uptime_sec > 0 && st.uptime_sec <= nowSec() - props.at + SKEW_SEC
  } catch {
    return false
  }
}

function back(): void {
  stage.value = 'up'
  window.setTimeout(() => window.location.reload(), RELOAD_MS)
}

async function poll(): Promise<void> {
  window.clearTimeout(timer)
  const ctl = new AbortController()
  controller = ctl
  const cut = window.setTimeout(() => ctl.abort(), REQUEST_MS)
  try {
    await api.me({ signal: ctl.signal, skipAuthRedirect: true })
    if (!alive) return
    if (await rebooted(ctl.signal)) {
      if (alive) back()
      return
    }
    if (!alive) return
    stage.value = 'pending'
  } catch (e) {
    if (!alive) return
    // An answer all the same: after the reload the login screen takes over.
    if (e instanceof ApiError && e.status === 401) {
      back()
      return
    }
    // The entrance gate closed: the app shows its own screen.
    if (!isAbort(e) && isHandled(e)) return
    sawDown = true
    stage.value = 'down'
  } finally {
    window.clearTimeout(cut)
  }
  if (Date.now() - begun >= GIVE_UP_MS) {
    stage.value = 'timeout'
    return
  }
  timer = window.setTimeout(() => void poll(), POLL_MS)
}

function keepWaiting(): void {
  begun = Date.now()
  since.value = nowSec()
  stage.value = sawDown ? 'down' : 'pending'
  void poll()
}

function reload(): void {
  window.location.reload()
}

onMounted(() => {
  layer.value = pushModal(key)
  title.value?.focus()
  timer = window.setTimeout(() => void poll(), FIRST_POLL_MS)
})
onBeforeUnmount(() => {
  alive = false
  window.clearTimeout(timer)
  controller?.abort()
  popModal(key)
})

const hostname = computed(() => session.user?.hostname || window.location.hostname)
const elapsed = computed(() => duration(Math.max(0, now.value - since.value)))
const text = computed(() => {
  switch (stage.value) {
    case 'down':
      return 'VPS đang khởi động lại nên panel tạm thời không trả lời. Việc này là bình thường.'
    case 'up':
      return 'VPS đã chạy lại. Đang tải lại trang…'
    case 'timeout':
      return 'Sau 5 phút VPS vẫn chưa trả lời. Hãy xem màn hình console của VPS trong trang quản lý của nhà cung cấp, hoặc thử SSH vào máy chủ.'
    default:
      return 'VPS đang chuẩn bị khởi động lại: các dịch vụ đang được dừng.'
  }
})
</script>

<template>
  <Teleport to="body">
    <div class="rw" :style="{ zIndex: 200 + layer }" role="dialog" aria-modal="true" :aria-labelledby="titleId">
      <div class="rw-card">
        <div class="rw-brand">
          <BrandMark :size="26" />
          <span class="rw-host">{{ hostname }}</span>
        </div>
        <span v-if="stage === 'up'" class="rw-icon is-ok" aria-hidden="true"><AppIcon name="check-circle" :size="30" /></span>
        <span v-else-if="stage === 'timeout'" class="rw-icon is-warn" aria-hidden="true">
          <AppIcon name="alert" :size="30" />
        </span>
        <span v-else class="spinner spinner-lg rw-spin" aria-hidden="true" />
        <h1 :id="titleId" ref="title" class="rw-title" tabindex="-1">
          {{ stage === 'up' ? 'VPS đã khởi động lại' : 'Đang khởi động lại VPS…' }}
        </h1>
        <p class="rw-text" role="status">{{ text }}</p>
        <p v-if="stage !== 'up'" class="rw-sub">
          Thường mất 1–2 phút; trang sẽ tự tải lại khi xong. Đã chờ <span class="rw-time">{{ elapsed }}</span>.
        </p>
        <div v-if="stage === 'timeout'" class="rw-actions">
          <BaseButton variant="primary" @click="keepWaiting">Tiếp tục chờ</BaseButton>
          <BaseButton @click="reload">Tải lại trang</BaseButton>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.rw {
  position: fixed;
  inset: 0;
  display: grid;
  place-items: center;
  padding: 24px 16px;
  overflow-y: auto;
  background: var(--bg);
}
.rw-card {
  display: grid;
  justify-items: center;
  gap: 12px;
  width: 100%;
  max-width: 460px;
  padding: 28px 24px;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--surface);
  text-align: center;
}
.rw-brand {
  display: flex;
  align-items: center;
  gap: 8px;
  max-width: 100%;
  margin-bottom: 6px;
  color: var(--text-2);
}
.rw-host {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  font-weight: 600;
}
.rw-spin {
  width: 30px;
  height: 30px;
  color: var(--accent);
}
.rw-icon {
  display: grid;
  place-items: center;
}
.rw-icon.is-ok {
  color: var(--ok);
}
.rw-icon.is-warn {
  color: var(--warn);
}
.rw-title {
  font-size: var(--fs-xl);
  font-weight: 650;
  line-height: 1.3;
  letter-spacing: -0.01em;
}
.rw-title:focus {
  outline: none;
}
.rw-text {
  color: var(--text-2);
}
.rw-sub {
  font-size: var(--fs-sm);
  color: var(--text-3);
}
.rw-time {
  font-variant-numeric: tabular-nums;
}
.rw-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 8px;
  margin-top: 4px;
}
@media (max-width: 460px) {
  .rw-card {
    padding: 22px 16px;
  }
}
</style>
