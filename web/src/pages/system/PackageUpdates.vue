<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { ApiError, isAbort, isHandled } from '../../api/http'
import type { Job, SystemUpdates } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import { useNow } from '../../composables/useNow'
import { toastError } from '../../state/toast'
import { clock, dateTime, num, timeAgo } from '../../utils/format'
import JobDialog from '../database/JobDialog.vue'
import PackageTable from './PackageTable.vue'
import { modeLabel, needsReboot, rebootReason } from './shared'
import UpgradeDialog from './UpgradeDialog.vue'
import UpgradeLog from './UpgradeLog.vue'

// "Cập nhật gói": how many packages have a newer version (and how many of
// them are security fixes), downloading fresh package lists (a job, followed
// in a dialog), and the two upgrades. An upgrade runs outside the panel: this
// card shows its apt output live and reads the status every 5 s until the
// server reports it finished, shrugging off failed requests (a library update
// may restart the panel meanwhile). An upgrade already running when the page
// opens is followed straight away.
const props = defineProps<{ status: SystemUpdates }>()
const emit = defineEmits<{
  /** every answer read while following an upgrade, so the page shows fresh data */
  status: [s: SystemUpdates]
  /** read the status again (package lists downloaded, a start refused) */
  refresh: []
  /** open the reboot dialog */
  reboot: []
}>()

const POLL_MS = 5000
const FIRST_POLL_MS = 1500
/** a restarting panel may accept the connection and never answer */
const REQUEST_MS = 10_000
/** a started upgrade the server still has not reported after this long is given up on */
const UNSEEN_MS = 2 * 60_000
/** package lists older than this are worth downloading again */
const LISTS_OLD_SEC = 24 * 3600

/** idle: nothing followed; running: an upgrade's log; done: its log and outcome */
type Phase = 'idle' | 'running' | 'done'

interface Outcome {
  tone: 'ok' | 'warn' | 'danger'
  label: string
  text: string
}

const now = useNow()
const phase = ref<Phase>('idle')
const runMode = ref('')
/** remounts the log for every run */
const runKey = ref(0)
const runStarted = ref(0)
const outcome = ref<Outcome | null>(null)
/** the last run's log, opened with "Xem nhật ký" */
const viewLast = ref(false)
/** the upgrade dialog, open for that mode */
const ask = ref<'security' | 'all' | ''>('')
const checkJob = shallowRef<Job | null>(null)
const checking = ref(false)

/** upgrade.started before our start; -1: adopted a run already going, so any run counts */
let before = -1
let since = 0
let timer: number | undefined
let checkTimer: number | undefined
let controller: AbortController | null = null
let alive = true

const up = computed(() => props.status.upgrade)
const upgrading = computed(() => phase.value === 'running' || up.value.running)
const checkRunning = computed(() => props.status.check?.state === 'running')
const checkFailed = computed(() => (props.status.check?.state === 'failed' ? props.status.check : null))
const listsAgo = computed(() =>
  props.status.lists_at ? timeAgo(Math.min(props.status.lists_at, now.value), now.value) : 'chưa rõ',
)
const listsOld = computed(() => !props.status.lists_at || now.value - props.status.lists_at > LISTS_OLD_SEC)
/** why the upgrade buttons are off; "" = they are not */
const blocked = computed(() => {
  if (checkRunning.value) return 'Đang tải danh sách gói mới: chờ xong rồi hãy cập nhật.'
  if (props.status.reboot_at > 0) return 'Đang hẹn giờ khởi động lại VPS: hãy hủy hẹn giờ trước khi cập nhật.'
  return ''
})
const lastRun = computed(() => (!up.value.running && up.value.finished > 0 ? up.value : null))
const lastInfo = computed(() =>
  lastRun.value?.ok ? { label: 'Thành công', tone: 'ok' as const } : { label: 'Thất bại', tone: 'danger' as const },
)

function runTitle(mode: string): string {
  return mode === 'security' ? 'Cài bản vá bảo mật' : mode === 'all' ? 'Cập nhật tất cả các gói' : 'Cập nhật gói'
}

// ---- following an upgrade ----

function schedule(ms: number): void {
  window.clearTimeout(timer)
  if (alive && phase.value === 'running') timer = window.setTimeout(() => void poll(), ms)
}

function follow(mode: string, startedBefore: number, started: number): void {
  phase.value = 'running'
  runMode.value = mode
  runStarted.value = started
  outcome.value = null
  viewLast.value = false
  before = startedBefore
  since = Date.now()
  runKey.value++
  schedule(FIRST_POLL_MS)
}

function finish(o: Outcome): void {
  window.clearTimeout(timer)
  outcome.value = o
  phase.value = 'done'
}

function judge(st: SystemUpdates): void {
  const r = st.upgrade
  const ours = r.running || before < 0 || r.started > before
  if (!ours) {
    if (Date.now() - since > UNSEEN_MS) {
      finish({
        tone: 'warn',
        label: 'Không rõ',
        text: 'Máy chủ chưa báo việc cập nhật đã bắt đầu. Hãy tải lại trang để xem trạng thái mới nhất.',
      })
    }
    return
  }
  if (r.started) runStarted.value = r.started
  if (r.mode) runMode.value = r.mode
  if (r.running) return
  if (r.ok) {
    finish({
      tone: 'ok',
      label: 'Hoàn tất',
      text: r.upgraded > 0 ? `Đã cập nhật ${num(r.upgraded)} gói.` : 'Cập nhật xong: không có gói nào cần thay đổi.',
    })
  } else {
    const part = r.upgraded > 0 ? ` (đã cập nhật ${num(r.upgraded)} gói trước khi dừng)` : ''
    finish({
      tone: 'danger',
      label: 'Thất bại',
      text: `Cập nhật không thành công${part}: ${r.error || 'xem nhật ký ở trên để biết lý do.'}`,
    })
  }
}

async function poll(): Promise<void> {
  const ctl = new AbortController()
  controller = ctl
  const cut = window.setTimeout(() => ctl.abort(), REQUEST_MS)
  try {
    const st = await api.systemUpdates({ signal: ctl.signal })
    if (!alive || phase.value !== 'running') return
    emit('status', st)
    judge(st)
  } catch (e) {
    if (!alive) return
    // signed out, or the entrance gate closed: the app has taken over
    if (!isAbort(e) && isHandled(e)) return
    // otherwise the panel is probably restarting: the log says so, keep asking
  } finally {
    window.clearTimeout(cut)
  }
  schedule(POLL_MS)
}

function onStarted(mode: 'security' | 'all'): void {
  const started = up.value.started
  ask.value = ''
  follow(mode, started, 0)
}

function closeRun(): void {
  phase.value = 'idle'
  outcome.value = null
}

// An upgrade already running when the page opens, or started in another tab.
watch(
  () => props.status.upgrade.running,
  (running) => {
    if (running && phase.value !== 'running') {
      ask.value = ''
      follow(props.status.upgrade.mode, -1, props.status.upgrade.started)
    }
  },
  { immediate: true },
)

// ---- downloading package lists ----

async function check(): Promise<void> {
  if (checking.value) return
  const running = props.status.check
  if (running?.state === 'running') {
    checkJob.value = running
    return
  }
  checking.value = true
  try {
    checkJob.value = await api.systemUpdatesCheck()
  } catch (e) {
    toastError(e)
    if (e instanceof ApiError && (e.status === 400 || e.status === 409)) emit('refresh')
  } finally {
    checking.value = false
  }
}

function closeCheck(): void {
  checkJob.value = null
  emit('refresh')
}

// A download still running without its dialog open: read the status again until it ends.
watch(
  () => [props.status, checkRunning.value, !!checkJob.value] as const,
  () => {
    window.clearTimeout(checkTimer)
    if (checkRunning.value && !checkJob.value) checkTimer = window.setTimeout(() => emit('refresh'), POLL_MS)
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  alive = false
  window.clearTimeout(timer)
  window.clearTimeout(checkTimer)
  controller?.abort()
})
</script>

<template>
  <BaseCard title="Cập nhật gói" subtitle="Các gói phần mềm của hệ điều hành, cài qua apt" flush>
    <template #actions>
      <BaseButton size="sm" :loading="checking" :disabled="upgrading" @click="check">
        <template #icon><AppIcon name="refresh" :size="14" /></template>
        Kiểm tra bản mới
      </BaseButton>
    </template>

    <div v-if="status.total > 0 || checkRunning || checkFailed || phase !== 'idle' || lastRun" class="pk">
      <div v-if="status.total > 0" class="pk-head">
        <div class="pk-summary">
          <p class="pk-count">
            <strong>{{ num(status.total) }}</strong> gói có bản mới<template v-if="status.security"
              >, trong đó <strong class="is-sec">{{ num(status.security) }}</strong> bản vá bảo mật</template
            >
          </p>
          <p class="pk-meta">
            Danh sách gói tải về:
            <span :title="status.lists_at ? dateTime(status.lists_at) : undefined">{{ listsAgo }}</span>
            <template v-if="listsOld && !checkRunning"> · nên bấm “Kiểm tra bản mới” trước khi cập nhật</template>
          </p>
        </div>
        <div v-if="phase !== 'running'" class="pk-actions">
          <BaseButton
            :variant="status.security > 0 ? 'primary' : 'secondary'"
            :disabled="!status.security || !!blocked || upgrading"
            @click="ask = 'security'"
          >
            <template #icon><AppIcon name="shield" :size="14" /></template>
            Cài bản vá bảo mật ({{ num(status.security) }})
          </BaseButton>
          <BaseButton
            :variant="status.security > 0 ? 'secondary' : 'primary'"
            :disabled="!!blocked || upgrading"
            @click="ask = 'all'"
          >
            <template #icon><AppIcon name="download" :size="14" /></template>
            Cập nhật tất cả ({{ num(status.total) }})
          </BaseButton>
        </div>
      </div>
      <p v-if="blocked && status.total > 0 && phase !== 'running'" class="pk-note">
        <AppIcon name="info" :size="14" />
        <span>{{ blocked }}</span>
      </p>

      <p v-if="checkRunning" class="pk-note is-busy" role="status">
        <span class="spinner pk-spin" aria-hidden="true" />
        <span>
          Đang tải danh sách gói mới…
          <button type="button" class="link" @click="check">Xem tiến trình</button>
        </span>
      </p>
      <p v-else-if="checkFailed" class="pk-note is-warn">
        <AppIcon name="alert" :size="14" />
        <span>
          Lần tải danh sách gói gần nhất không thành công{{ checkFailed.error ? `: ${checkFailed.error}` : '.' }}
          <button type="button" class="link" @click="checkJob = checkFailed">Xem nhật ký</button>
        </span>
      </p>

      <!-- the upgrade being followed -->
      <section v-if="phase !== 'idle'" class="run" aria-label="Tiến trình cập nhật">
        <div class="run-head">
          <span class="run-title">{{ runTitle(runMode) }}</span>
          <span class="run-meta" role="status">
            <BaseBadge v-if="phase === 'running'" tone="accent">
              <span class="spinner run-spin" aria-hidden="true" />
              Đang chạy
            </BaseBadge>
            <BaseBadge v-else-if="outcome" :tone="outcome.tone">{{ outcome.label }}</BaseBadge>
            <span v-if="runStarted" class="run-time">Bắt đầu lúc {{ clock(runStarted, true) }}</span>
          </span>
        </div>
        <UpgradeLog :key="runKey" :live="phase === 'running'" />
        <p v-if="phase === 'running'" class="pk-hint">
          Có thể rời trang này: việc cập nhật vẫn chạy trên máy chủ. Trong lúc cài, nginx, MariaDB, Redis hoặc SSH có
          thể khởi động lại vài giây.
        </p>
        <template v-else>
          <AlertBox v-if="outcome" :tone="outcome.tone">{{ outcome.text }}</AlertBox>
          <div v-if="needsReboot(status)" class="pk-reboot">
            <p class="pk-reboot-text">
              <AppIcon name="alert" :size="16" />
              <span>
                <strong>VPS cần khởi động lại {{ rebootReason(status) }}.</strong>
                Chọn lúc ít người dùng; website và panel gián đoạn khoảng 1–2 phút.
              </span>
            </p>
            <BaseButton variant="primary" size="sm" @click="emit('reboot')">
              <template #icon><AppIcon name="restore" :size="14" /></template>
              Khởi động lại VPS…
            </BaseButton>
          </div>
          <div class="form-actions">
            <BaseButton size="sm" @click="closeRun">Đóng nhật ký</BaseButton>
          </div>
        </template>
      </section>

      <!-- the last upgrade, when nothing is followed -->
      <div v-else-if="lastRun" class="last">
        <p class="last-line">
          <span>Lần cập nhật gần nhất ({{ modeLabel(lastRun.mode) }}):</span>
          <BaseBadge :tone="lastInfo.tone">{{ lastInfo.label }}</BaseBadge>
          <span class="last-meta">
            <span :title="dateTime(lastRun.finished)">{{ timeAgo(Math.min(lastRun.finished, now), now) }}</span>
            <template v-if="lastRun.upgraded"> · {{ num(lastRun.upgraded) }} gói</template>
          </span>
          <button type="button" class="link" :aria-expanded="viewLast" @click="viewLast = !viewLast">
            {{ viewLast ? 'Ẩn nhật ký' : 'Xem nhật ký' }}
          </button>
        </p>
        <p v-if="!lastRun.ok && lastRun.error" class="last-error">{{ lastRun.error }}</p>
        <UpgradeLog v-if="viewLast" :live="false" />
      </div>
    </div>

    <PackageTable v-if="status.total > 0" :packages="status.packages" />
    <EmptyState v-else icon="check-circle" title="Hệ thống đã cập nhật đầy đủ" class="pk-empty">
      Không có gói nào có bản mới, theo danh sách gói tải về {{ listsAgo }}.
      <template v-if="listsOld && !checkRunning">Bấm “Kiểm tra bản mới” để tải danh sách mới nhất.</template>
    </EmptyState>

    <UpgradeDialog
      :mode="ask"
      :status="status"
      @close="ask = ''"
      @started="onStarted"
      @refresh="emit('refresh')"
    />
    <JobDialog :job="checkJob" @close="closeCheck" @finished="emit('refresh')" />
  </BaseCard>
</template>

<style scoped>
.pk {
  display: grid;
  gap: 12px;
  padding: 16px;
}
.pk-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px 16px;
}
.pk-summary {
  flex: 1 1 280px;
  display: grid;
  gap: 2px;
  min-width: 0;
}
.pk-count {
  font-size: var(--fs-lg);
  line-height: 1.35;
}
.pk-count strong {
  font-size: var(--fs-xl);
  font-variant-numeric: tabular-nums;
}
.pk-count .is-sec {
  color: var(--warn);
}
.pk-meta {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.pk-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.pk-note {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  font-size: var(--fs-sm);
  color: var(--text-2);
  overflow-wrap: anywhere;
}
.pk-note > .icon,
.pk-note > .spinner {
  margin-top: 2px;
}
.pk-note.is-warn {
  color: var(--warn);
}
.pk-note .link {
  margin-left: 4px;
}
.pk-spin {
  width: 12px;
  height: 12px;
  border-width: 1.5px;
  color: var(--accent);
}
.pk-hint {
  font-size: var(--fs-sm);
  color: var(--text-2);
}

.run {
  display: grid;
  gap: 10px;
  min-width: 0;
  padding-top: 12px;
  border-top: 1px solid var(--border);
}
.pk > .run:first-child {
  padding-top: 0;
  border-top: 0;
}
.run-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 6px 12px;
}
.run-title {
  font-weight: 600;
}
.run-meta {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 10px;
  margin-left: auto;
}
.run-spin {
  width: 10px;
  height: 10px;
  border-width: 1.5px;
}
.run-time {
  font-size: var(--fs-sm);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}

.pk-reboot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px 16px;
  padding: 10px 14px;
  border: 1px solid var(--warn-border);
  border-radius: var(--radius);
  background: var(--warn-soft);
}
.pk-reboot-text {
  flex: 1 1 260px;
  display: flex;
  align-items: flex-start;
  gap: 8px;
  min-width: 0;
  font-size: var(--fs-sm);
}
.pk-reboot-text > .icon {
  margin-top: 1px;
  color: var(--warn);
}

.last {
  display: grid;
  gap: 8px;
  min-width: 0;
  padding-top: 12px;
  border-top: 1px solid var(--border);
}
.pk > .last:first-child {
  padding-top: 0;
  border-top: 0;
}
.last-line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 8px;
  font-size: var(--fs-sm);
}
.last-meta {
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.last-error {
  font-size: var(--fs-sm);
  color: var(--danger);
  overflow-wrap: anywhere;
}
.pk-empty {
  border-top: 1px solid var(--border);
}
.pk-empty:first-child {
  border-top: 0;
}
</style>
