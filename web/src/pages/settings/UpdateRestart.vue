<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { api } from '../../api'
import { isAbort, isHandled } from '../../api/http'
import type { Job, UpdateStatus } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import { useNow } from '../../composables/useNow'
import { duration, nowSec } from '../../utils/format'
import { bareVersion, UPDATE_LOG, versionLabel } from './update'

// Once the new binary is in place the panel restarts (both services): for
// 10-60 s nothing answers and the job log is gone. This asks GET /api/update
// every few seconds, shrugging off failures, until the new version answers and
// the restart step confirms it, the update is rolled back, or GIVE_UP_MS
// passes. The caller unmounts it on any outcome but `status`.
const props = defineProps<{
  /** the release tag being installed ("v0.5.0") */
  target: string
  /** the update job this page followed, if any */
  job: Job | null
}>()
const emit = defineEmits<{
  /** every answer, so the card shows fresh data */
  status: [s: UpdateStatus]
  success: [s: UpdateStatus]
  /** `restarted`: the panel was restarted for it (so a failed rollback needs a look on the VPS) */
  failed: [error: string, rolledBack: boolean, restarted: boolean]
  /** the job still runs (the log only lost the connection for a moment): follow it again */
  resume: [job: Job]
}>()

const POLL_MS = 3000
const REQUEST_MS = 10_000
const GIVE_UP_MS = 3 * 60_000

/** down: no answer; old: the old version still answers; settling: the new one answers, not confirmed yet */
type Stage = 'down' | 'old' | 'settling' | 'timeout'

const stage = ref<Stage>('old')
const since = ref(nowSec())
const now = useNow(1000)

let begun = Date.now()
let timer: number | undefined
let controller: AbortController | null = null
let alive = true

/** Reads one answer; true when it settles the matter (an event was emitted). */
function judge(st: UpdateStatus): boolean {
  const j = st.job
  if (j?.state === 'running') {
    emit('resume', j)
    return true
  }
  // Failed before the restart step (download, checksum…): same process, nothing restarted.
  if (j && props.job && j.id === props.job.id && j.state === 'failed') {
    emit('failed', j.error || 'Tác vụ cập nhật không thành công.', false, false)
    return true
  }

  const want = bareVersion(props.target)
  const last = st.last
  // A result about this attempt (not an older one for the same version).
  const fresh = !!last && bareVersion(last.to) === want && last.started >= (props.job?.started ?? 0)
  if (fresh && last.finished) {
    if (last.ok) emit('success', st)
    else emit('failed', last.error, last.rolled_back, true)
    return true
  }
  if (bareVersion(st.current) === want) {
    if (!st.in_progress) {
      emit('success', st)
      return true
    }
    stage.value = 'settling'
    return false
  }
  if (!st.in_progress && !fresh) {
    emit(
      'failed',
      'Panel đang chạy nhưng không có bản cập nhật nào đang được cài (có thể panel vừa khởi động lại vì lý do khác). Hãy kiểm tra lại rồi cập nhật lần nữa.',
      false,
      false,
    )
    return true
  }
  stage.value = 'old'
  return false
}

async function poll(): Promise<void> {
  window.clearTimeout(timer)
  const ctl = new AbortController()
  controller = ctl
  // A restarting server may accept the connection and never answer.
  const cut = window.setTimeout(() => ctl.abort(), REQUEST_MS)
  try {
    const st = await api.updateStatus(false, { signal: ctl.signal })
    if (!alive) return
    emit('status', st)
    if (judge(st)) return
  } catch (e) {
    if (!alive) return
    // Signed out, or the entrance gate closed: the app has taken over.
    if (!isAbort(e) && isHandled(e)) return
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
  stage.value = 'old'
  void poll()
}

function reload(): void {
  window.location.reload()
}

onMounted(() => void poll())
onBeforeUnmount(() => {
  alive = false
  window.clearTimeout(timer)
  controller?.abort()
})

const tag = computed(() => versionLabel(props.target))
const elapsed = computed(() => duration(Math.max(0, now.value - since.value)))
const text = computed(() => {
  switch (stage.value) {
    case 'down':
      return 'Panel tạm thời không trả lời, việc này là bình thường trong lúc khởi động lại.'
    case 'settling':
      return `Bản ${tag.value} đã chạy, đang chờ xác nhận panel chạy ổn định.`
    default:
      return `Đang cài ${tag.value} và khởi động lại các dịch vụ của panel.`
  }
})
</script>

<template>
  <div v-if="stage === 'timeout'" class="restart-timeout">
    <AlertBox tone="warn">
      Sau 3 phút vẫn chưa thấy panel chạy {{ tag }}. Hãy đăng nhập VPS và chạy <code>vpanel doctor</code> (quyền root)
      để kiểm tra; nhật ký cập nhật nằm ở <code>{{ UPDATE_LOG }}</code>.
    </AlertBox>
    <div class="form-actions">
      <BaseButton variant="primary" @click="keepWaiting">Tiếp tục chờ</BaseButton>
      <BaseButton @click="reload">Tải lại trang</BaseButton>
    </div>
  </div>
  <div v-else class="restart">
    <span class="spinner restart-spin" aria-hidden="true" />
    <div class="restart-text">
      <p class="restart-title" role="status">Đang khởi động lại panel…</p>
      <p class="restart-sub">{{ text }}</p>
      <p class="restart-sub">
        Thường mất khoảng 30 giây, trang sẽ tự tải lại khi xong. Đã chờ <span class="restart-time">{{ elapsed }}</span>.
      </p>
    </div>
  </div>
</template>

<style scoped>
.restart {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 14px 16px;
  border: 1px solid var(--accent-border);
  border-radius: var(--radius);
  background: var(--accent-soft);
}
.restart-spin {
  flex: none;
  width: 18px;
  height: 18px;
  margin-top: 1px;
  color: var(--accent);
}
.restart-text {
  display: grid;
  gap: 3px;
  min-width: 0;
}
.restart-title {
  font-weight: 600;
  color: var(--accent);
}
.restart-sub {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.restart-time {
  font-variant-numeric: tabular-nums;
}
.restart-timeout {
  display: grid;
  gap: 12px;
}
.restart-timeout code {
  font-family: var(--font-mono);
  font-size: 0.95em;
  overflow-wrap: anywhere;
}
</style>
