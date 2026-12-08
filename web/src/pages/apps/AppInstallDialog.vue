<script setup lang="ts">
import { computed, nextTick, ref, shallowRef, useId, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Job, ServiceInfo } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import JobLog from '../database/JobLog.vue'
import { isInstallJob, isRunning } from '../database/shared'
import { appInfo, appTitle } from './catalog'
import InstallPlan from './InstallPlan.vue'

// "Cài đặt" on the Ứng dụng list, as one dialog from start to end: what
// installing does and the release to install, then the install log, then
// what to do next. Closing it while the install runs only stops watching.
// `job`: an install that is already running when the dialog opens (started
// here before, or in another tab) is followed straight away.
const props = defineProps<{ open: boolean; service: ServiceInfo | null; job?: Job | null }>()
const emit = defineEmits<{ close: []; started: [job: Job]; finished: [job: Job] }>()

const router = useRouter()
const formId = useId()
const closeId = useId()

/** the app, kept while the dialog fades out after the caller let go of it */
const app = shallowRef<ServiceInfo | null>(props.service)
watch(
  () => props.service,
  (s) => {
    if (s) app.value = s
  },
)

const name = computed(() => app.value?.name ?? '')
const title = computed(() => (app.value ? appTitle(app.value) : ''))
const info = computed(() => appInfo(name.value))

const version = ref('')
const job = ref<Job | null>(null)
/** how the followed install ended: '' while it runs */
const result = ref<'' | 'done' | 'failed'>('')
const starting = ref(false)
const error = ref('')

watch(
  () => props.open,
  (open) => {
    if (!open) return
    const s = props.service
    const running = [props.job, s?.job].find((j) => isInstallJob(j) && isRunning(j))
    job.value = running ?? null
    result.value = ''
    starting.value = false
    error.value = ''
    version.value = s?.versions[0] ?? ''
  },
  { immediate: true },
)

// An install started elsewhere (another tab) while the first step is shown: follow it.
watch(
  () => props.job,
  (j) => {
    if (props.open && !job.value && !starting.value && isInstallJob(j) && isRunning(j)) job.value = j
  },
)

// The list of releases can change under an open dialog (a fresher answer).
watch(
  () => app.value?.versions,
  (v) => {
    if (!job.value && v && !v.includes(version.value)) version.value = v[0] ?? ''
  },
)

type Step = 'plan' | 'running' | 'done' | 'failed'
const step = computed<Step>(() => (!job.value ? 'plan' : result.value || 'running'))

/** the previous install, when it failed and nothing runs now */
const lastFailed = computed(() => {
  const j = app.value?.job
  return step.value === 'plan' && isInstallJob(j) && j.state === 'failed' ? j : null
})

const what = computed(() => (version.value ? `${title.value} ${version.value}` : title.value))

const heading = computed(() => {
  switch (step.value) {
    case 'plan':
      return `Cài đặt ${title.value}`
    case 'done':
      return `Đã cài đặt ${title.value}`
    case 'failed':
      return `Chưa cài được ${title.value}`
    default:
      return job.value?.title || `Đang cài đặt ${title.value}`
  }
})

async function focusFooter(): Promise<void> {
  await nextTick()
  document.getElementById(closeId)?.focus()
}

async function install(): Promise<void> {
  if (starting.value || !name.value) return
  starting.value = true
  error.value = ''
  try {
    const started = await api.serviceInstall(name.value, version.value)
    result.value = ''
    job.value = started
    emit('started', started)
    void focusFooter()
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    starting.value = false
  }
}

function onFinished(j: Job): void {
  job.value = j
  result.value = j.state === 'done' ? 'done' : 'failed'
  emit('finished', j)
  void focusFooter()
}

/** Back to the first step, with the release still chosen. */
function retry(): void {
  job.value = null
  result.value = ''
  error.value = ''
}

function close(): void {
  if (!starting.value) emit('close')
}

/** The next step of the app (or its own page), once it is installed. */
function goNext(): void {
  const to = info.value.next?.to ?? { name: 'app-detail', params: { name: name.value } }
  emit('close')
  void router.push(to)
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="heading"
    :size="step === 'plan' ? 'md' : 'lg'"
    :dismissible="!starting"
    :close-on-backdrop="false"
    @close="close"
  >
    <form v-if="step === 'plan'" :id="formId" novalidate @submit.prevent="install">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <AlertBox v-else-if="lastFailed" tone="warn">
        Lần cài trước không thành công{{ lastFailed.error ? `: ${lastFailed.error}` : '.' }} Bạn có thể cài lại.
      </AlertBox>
      <InstallPlan v-model:version="version" :name="name" :title="title" :service="app" :disabled="starting" />
      <p class="note">
        <AppIcon name="clock" :size="14" />
        <span>Thường mất 1–3 phút. Có thể đóng cửa sổ trong lúc cài: việc cài đặt vẫn tiếp tục trên máy chủ.</span>
      </p>
    </form>

    <div v-else-if="job" class="run">
      <JobLog :key="job.id" :job="job" :show-title="false" @finished="onFinished" />
      <p v-if="step === 'running'" class="note">
        <AppIcon name="clock" :size="14" />
        <span>Thường mất 1–3 phút. Có thể đóng cửa sổ này: việc cài đặt vẫn tiếp tục trên máy chủ.</span>
      </p>
      <section v-else-if="step === 'done'" class="offer" aria-label="Bước tiếp theo">
        <span class="offer-icon" aria-hidden="true"><AppIcon name="check-circle" :size="20" /></span>
        <div class="offer-text">
          <h3 class="offer-title">{{ title }} đã sẵn sàng</h3>
          <p>{{ info.next?.text ?? `Bật tắt, cấu hình và xem nhật ký trong trang quản lý ${title}.` }}</p>
        </div>
      </section>
    </div>

    <template #footer>
      <template v-if="step === 'plan'">
        <BaseButton :disabled="starting" @click="close">Huỷ</BaseButton>
        <BaseButton type="submit" :form="formId" variant="primary" :loading="starting" data-autofocus>
          <template #icon><AppIcon name="download" :size="14" /></template>
          Cài đặt {{ what }}
        </BaseButton>
      </template>
      <BaseButton v-else-if="step === 'running'" :id="closeId" @click="close">Đóng</BaseButton>
      <template v-else-if="step === 'done'">
        <BaseButton @click="close">Đóng</BaseButton>
        <BaseButton :id="closeId" variant="primary" @click="goNext">
          {{ info.next?.label ?? `Quản lý ${title}` }}
        </BaseButton>
      </template>
      <template v-else>
        <BaseButton @click="close">Đóng</BaseButton>
        <BaseButton :id="closeId" variant="primary" @click="retry">
          <template #icon><AppIcon name="refresh" :size="14" /></template>
          Cài lại
        </BaseButton>
      </template>
    </template>
  </BaseModal>
</template>

<style scoped>
.run {
  display: grid;
  gap: 12px;
  min-width: 0;
}
.note {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.note .icon {
  flex: none;
  margin-top: 3px;
}
.offer {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 12px 14px;
  border: 1px solid var(--ok-border);
  border-radius: var(--radius);
  background: var(--ok-soft);
}
.offer-icon {
  flex: none;
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  border-radius: var(--radius);
  background: var(--surface);
  color: var(--ok);
}
.offer-text {
  display: grid;
  gap: 2px;
  min-width: 0;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.offer-title {
  font-size: var(--fs-md);
  font-weight: 600;
  color: var(--text);
}
</style>
