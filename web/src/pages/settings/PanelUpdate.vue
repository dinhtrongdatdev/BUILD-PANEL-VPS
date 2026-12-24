<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, useId } from 'vue'
import { api } from '../../api'
import { ApiError, errorMessage, isHandled } from '../../api/http'
import type { Job, UpdateStatus } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { useNow } from '../../composables/useNow'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import { dateTime, timeAgo } from '../../utils/format'
import CopyValue from '../database/CopyValue.vue'
import JobDialog from '../database/JobDialog.vue'
import JobLog from '../database/JobLog.vue'
import UpdateAuto from './UpdateAuto.vue'
import UpdateRestart from './UpdateRestart.vue'
import { INSTALL_COMMAND, safeUrl, versionLabel } from './update'

// "Cập nhật VPanel": the running version against the newest release, the
// button that installs it, then the job log, the wait while the panel
// restarts and the outcome (a success reloads the page so the new UI loads).
// Beside it: automatic updates and the last update's result. An update that
// is already under way when the page opens is followed straight away.

/** idle: nothing running; job: the download/install log; restart: waiting for the panel; done: reloading */
type Phase = 'idle' | 'job' | 'restart' | 'done'

const RELOAD_MS = 2500

const now = useNow()
const status = shallowRef<UpdateStatus | null>(null)
const loadError = ref('')
const checking = ref(false)
const starting = ref(false)

const phase = ref<Phase>('idle')
/** the update job being followed (also tells the restart wait which attempt it is) */
const job = shallowRef<Job | null>(null)
const jobFailed = ref(false)
/** the release tag being installed */
const target = ref('')
/** how the attempt followed here ended */
const outcome = ref<{ tone: 'ok' | 'danger'; text: string; note: string } | null>(null)
/** an earlier job opened with "Xem nhật ký" */
const viewJob = shallowRef<Job | null>(null)
const lastTitleId = useId()

const pageUrl = computed(() => safeUrl(status.value?.page ?? ''))
const busy = computed(() => phase.value !== 'idle')
/** an update job that failed before the restart step (download, checksum…) */
const failedJob = computed(() => (status.value?.job?.state === 'failed' ? status.value.job : null))

const last = computed(() => status.value?.last ?? null)
const lastInfo = computed(() => {
  const l = last.value
  if (!l) return null
  if (!l.finished) return { label: 'Đang cài', tone: 'accent' as const }
  return l.ok ? { label: 'Thành công', tone: 'ok' as const } : { label: 'Thất bại', tone: 'danger' as const }
})
const lastBy = computed(() => {
  const a = last.value?.actor ?? ''
  return a === 'tự động' ? 'Tự động' : a ? `Bởi ${a}` : ''
})

function follow(j: Job): void {
  job.value = j
  jobFailed.value = false
  outcome.value = null
  phase.value = 'job'
}

/** An update started elsewhere (another tab, automatically) or before a reload: follow it. */
function adopt(st: UpdateStatus): void {
  if (phase.value !== 'idle') return
  if (st.in_progress) {
    target.value = st.last?.to || st.latest
    job.value = null
    outcome.value = null
    phase.value = 'restart'
  } else if (st.job?.state === 'running') {
    target.value = st.latest
    follow(st.job)
  }
}

/** `refresh`: ask GitHub now instead of the server's answer of the last hours. */
async function load(refresh = false): Promise<UpdateStatus | null> {
  try {
    const st = await api.updateStatus(refresh)
    status.value = st
    loadError.value = ''
    adopt(st)
    return st
  } catch (e) {
    if (!isHandled(e)) {
      if (status.value) toastError(e)
      else loadError.value = errorMessage(e)
    }
    return null
  }
}

async function check(): Promise<void> {
  if (checking.value) return
  checking.value = true
  const st = await load(true)
  checking.value = false
  if (!st || st.check_error) return
  if (st.available) toast.info(`Có bản mới: ${versionLabel(st.latest)}`)
  else toast.success('Panel đang là bản mới nhất')
}

async function apply(): Promise<void> {
  const st = status.value
  if (!st?.available || starting.value || busy.value) return
  const tag = st.latest
  const label = versionLabel(tag)
  const ok = await confirmDialog({
    title: `Cập nhật VPanel lên ${label}?`,
    message:
      'Panel tải bản mới, kiểm tra mã SHA-256 rồi tự khởi động lại: trong khoảng 30 giây trang này không truy cập được. ' +
      'Các project, database và dữ liệu trên VPS không bị ảnh hưởng. Nếu bản mới không chạy ổn định, bản đang dùng sẽ tự được khôi phục.',
    confirmText: `Cập nhật lên ${label}`,
  })
  if (!ok || busy.value) return
  starting.value = true
  try {
    const j = await api.updateApply(tag)
    target.value = tag
    follow(j)
  } catch (e) {
    toastError(e)
    // No longer the newest, or something else is running: show what is true now.
    if (e instanceof ApiError && (e.status === 400 || e.status === 409)) void load()
  } finally {
    starting.value = false
  }
}

function onJobFinished(j: Job): void {
  if (phase.value !== 'job') return
  if (j.state === 'done') phase.value = 'restart'
  else jobFailed.value = true
}

// The log stopped answering (or lost the job): the panel is most likely
// restarting. The restart wait goes back to the log if the job still runs.
function onJobInterrupted(): void {
  if (phase.value === 'job' && !jobFailed.value) phase.value = 'restart'
}

function closeJob(): void {
  phase.value = 'idle'
  job.value = null
  void load()
}

function onSuccess(st: UpdateStatus): void {
  status.value = st
  phase.value = 'done'
  outcome.value = {
    tone: 'ok',
    text: `Đã cập nhật lên ${versionLabel(target.value || st.current)}.`,
    note: 'Đang tải lại trang để dùng giao diện mới…',
  }
  // Also when the user has moved to another page meanwhile: the loaded UI is the old one.
  window.setTimeout(() => window.location.reload(), RELOAD_MS)
}

function onFailed(error: string, rolledBack: boolean, restarted: boolean): void {
  const running = versionLabel(status.value?.current ?? '')
  let note = ''
  if (rolledBack) note = `Đã quay lại bản cũ: panel vẫn chạy ${running}.`
  else if (restarted) note = 'Hãy đăng nhập VPS và chạy vpanel doctor (quyền root) để kiểm tra.'
  outcome.value = {
    tone: 'danger',
    text: `Cập nhật lên ${versionLabel(target.value)} không thành công${error ? `: ${error}` : '.'}`,
    note,
  }
  phase.value = 'idle'
  job.value = null
  void load()
}

function onSaved(st: UpdateStatus): void {
  status.value = st
}

onMounted(() => void load())
</script>

<template>
  <BaseCard title="Cập nhật VPanel" subtitle="Phiên bản VPanel đang chạy và bản phát hành mới nhất">
    <template v-if="status?.supported" #actions>
      <BaseButton size="sm" :loading="checking" :disabled="busy" @click="check">
        <template #icon><AppIcon name="refresh" :size="14" /></template>
        Kiểm tra bản mới
      </BaseButton>
    </template>

    <EmptyState v-if="!status && loadError" icon="alert" title="Không tải được thông tin cập nhật">
      {{ loadError }}
      <template #actions><BaseButton @click="load()">Thử lại</BaseButton></template>
    </EmptyState>

    <div v-else-if="!status" class="upd-loading">
      <SkeletonBlock width="220px" height="40px" />
      <SkeletonBlock width="70%" />
    </div>

    <div v-else class="upd" :class="{ 'has-side': status.supported || last }">
      <div class="upd-main">
        <div class="upd-versions">
          <div class="upd-ver">
            <span class="upd-ver-label">Đang chạy</span>
            <span class="upd-ver-value">{{ versionLabel(status.current) }}</span>
          </div>
          <template v-if="status.supported">
            <AppIcon v-if="status.available" class="upd-ver-arrow" name="chevron-right" :size="18" />
            <div class="upd-ver">
              <span class="upd-ver-label">Bản mới nhất</span>
              <span class="upd-ver-value">
                {{ status.latest ? versionLabel(status.latest) : '–' }}
                <BaseBadge v-if="status.available" tone="accent">Có bản mới</BaseBadge>
                <BaseBadge v-else-if="status.latest" tone="ok">Đang là bản mới nhất</BaseBadge>
              </span>
            </div>
          </template>
        </div>

        <p v-if="status.supported" class="upd-meta">
          <span>
            Kiểm tra lần cuối:
            <span :title="status.checked_at ? dateTime(status.checked_at) : undefined">
              {{ status.checked_at ? timeAgo(status.checked_at, now) : 'chưa kiểm tra' }}
            </span>
          </span>
          <span v-if="status.source">Nguồn: <span class="upd-mono">{{ status.source }}</span></span>
          <a v-if="pageUrl" class="link" :href="pageUrl" target="_blank" rel="noopener noreferrer">
            Xem thay đổi<span class="sr-only"> (mở trang mới)</span>
          </a>
        </p>

        <AlertBox v-if="status.supported && status.check_error && phase === 'idle'" tone="warn">
          {{ status.check_error }}
        </AlertBox>

        <AlertBox v-if="outcome" :tone="outcome.tone">
          {{ outcome.text }}
          <span v-if="outcome.note" class="upd-note">{{ outcome.note }}</span>
        </AlertBox>

        <!-- this installation cannot replace itself -->
        <template v-if="!status.supported">
          <AlertBox tone="info">{{ status.reason || 'Bản cài đặt này không tự cập nhật được.' }}</AlertBox>
          <CopyValue label="Lệnh cập nhật" :value="INSTALL_COMMAND" />
          <p class="upd-hint">Chạy lại lệnh cài đặt trên VPS (quyền root) để lên bản mới nhất.</p>
        </template>

        <template v-else-if="phase === 'idle'">
          <div v-if="status.available" class="upd-cta">
            <div class="upd-cta-text">
              <p class="upd-cta-title">Có bản mới {{ versionLabel(status.latest) }}</p>
              <p class="upd-cta-sub">
                Panel khởi động lại trong khoảng 30 giây; project, database và dữ liệu không bị ảnh hưởng. Nếu bản mới
                lỗi, bản cũ tự được khôi phục.
              </p>
            </div>
            <BaseButton variant="primary" :loading="starting" @click="apply">
              <template #icon><AppIcon name="download" :size="14" /></template>
              Cập nhật lên {{ versionLabel(status.latest) }}
            </BaseButton>
          </div>
          <p v-if="failedJob" class="upd-failed">
            <AppIcon name="alert" :size="14" />
            <span>
              Lần tải bản cập nhật gần nhất không thành công{{ failedJob.error ? `: ${failedJob.error}` : '.' }}
              <button type="button" class="link" @click="viewJob = failedJob">Xem nhật ký</button>
            </span>
          </p>
        </template>

        <div v-else-if="phase === 'job' && job" class="upd-run">
          <JobLog :key="job.id" :job="job" @finished="onJobFinished" @interrupted="onJobInterrupted" />
          <div v-if="jobFailed" class="form-actions">
            <BaseButton @click="closeJob">Đóng</BaseButton>
          </div>
          <p v-else class="upd-hint">
            Có thể rời trang này: việc cập nhật vẫn tiếp tục trên máy chủ. Sau khi cài xong, panel tự khởi động lại.
          </p>
        </div>

        <UpdateRestart
          v-else-if="phase === 'restart'"
          :target="target"
          :job="job"
          @status="status = $event"
          @success="onSuccess"
          @failed="onFailed"
          @resume="follow"
        />
      </div>

      <div v-if="status.supported || last" class="upd-side">
        <UpdateAuto
          v-if="status.supported"
          :settings="status.settings"
          :disabled="phase === 'restart' || phase === 'done'"
          @saved="onSaved"
        />

        <section v-if="last && lastInfo" class="upd-last" :aria-labelledby="lastTitleId">
          <h3 :id="lastTitleId" class="upd-h">Lần cập nhật gần nhất</h3>
          <p class="upd-last-head">
            <BaseBadge :tone="lastInfo.tone">{{ lastInfo.label }}</BaseBadge>
            <span class="upd-last-ver">{{ versionLabel(last.from) }} → {{ versionLabel(last.to) }}</span>
          </p>
          <p class="upd-last-meta">
            <template v-if="lastBy">{{ lastBy }} · </template>
            <span :title="dateTime(last.finished || last.started)">{{ timeAgo(last.finished || last.started, now) }}</span>
          </p>
          <p v-if="last.finished && !last.ok && last.error" class="upd-last-error">{{ last.error }}</p>
          <p v-if="last.rolled_back" class="upd-last-meta">Đã quay lại bản {{ versionLabel(last.from) }}.</p>
        </section>
      </div>
    </div>

    <JobDialog :job="viewJob" @close="viewJob = null" />
  </BaseCard>
</template>

<style scoped>
.upd-loading {
  display: grid;
  gap: 12px;
}
.upd {
  display: grid;
  gap: 18px 28px;
}
.upd.has-side {
  grid-template-columns: minmax(0, 1fr) minmax(240px, 320px);
}
.upd-main {
  display: grid;
  gap: 14px;
  align-content: start;
  min-width: 0;
}
.upd-side {
  display: grid;
  gap: 18px;
  align-content: start;
  min-width: 0;
  padding-left: 28px;
  border-left: 1px solid var(--border);
}
.upd-versions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 20px;
}
.upd-ver {
  display: grid;
  gap: 2px;
  min-width: 0;
}
.upd-ver-label {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.upd-ver-value {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 10px;
  font-size: var(--fs-xl);
  font-weight: 650;
  line-height: 1.3;
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}
.upd-ver-arrow {
  color: var(--text-3);
}
.upd-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 18px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.upd-mono {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}
.upd-note {
  display: block;
  margin-top: 2px;
}
.upd-hint {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.upd-cta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px 16px;
  padding: 12px 16px;
  border: 1px solid var(--accent-border);
  border-radius: var(--radius);
  background: var(--accent-soft);
}
.upd-cta-text {
  flex: 1 1 260px;
  display: grid;
  gap: 2px;
  min-width: 0;
}
.upd-cta-title {
  font-weight: 600;
  color: var(--accent);
}
.upd-cta-sub {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.upd-failed {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  font-size: var(--fs-sm);
  color: var(--warn);
  overflow-wrap: anywhere;
}
.upd-failed > .icon {
  flex: none;
  margin-top: 2px;
}
.upd-failed .link {
  margin-left: 4px;
}
.upd-run {
  display: grid;
  gap: 10px;
  min-width: 0;
}
.upd-h {
  font-size: var(--fs-md);
  font-weight: 600;
}
.upd-last {
  display: grid;
  gap: 6px;
  padding-top: 16px;
  border-top: 1px solid var(--border);
}
.upd-last:first-child {
  padding-top: 0;
  border-top: 0;
}
.upd-last-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 10px;
}
.upd-last-ver {
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.upd-last-meta {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.upd-last-error {
  font-size: var(--fs-sm);
  color: var(--danger);
  overflow-wrap: anywhere;
}

@container page (max-width: 760px) {
  .upd.has-side {
    grid-template-columns: minmax(0, 1fr);
  }
  .upd-side {
    padding-top: 16px;
    padding-left: 0;
    border-top: 1px solid var(--border);
    border-left: 0;
  }
}
</style>
