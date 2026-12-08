<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../../api'
import type { Job, ServiceInfo } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import type { IconName } from '../../components/ui/icons'
import { toastError } from '../../state/toast'
import InstallPlan from '../apps/InstallPlan.vue'
import JobLog from './JobLog.vue'
import { isInstallJob, isRunning } from './shared'

// A service that is not installed yet, as a card of the page: what installing
// does, the button, and then the install log. An install that is already
// running (started from another tab, or before a reload) is followed straight
// away. The Ứng dụng list offers the same in a dialog (AppInstallDialog).
const props = defineProps<{
  name: string
  title: string
  service: ServiceInfo | null
  /** instead of the catalog's (apps/catalog.ts) */
  points?: string[]
  icon?: IconName
}>()
const emit = defineEmits<{ installed: [] }>()

/** the service's job, when it is an install */
const installJob = (j: Job | null | undefined): Job | null => (isInstallJob(j) ? j : null)

const job = ref<Job | null>(isRunning(installJob(props.service?.job)) ? props.service!.job! : null)
/** the previous install, when it failed and nothing runs now */
const lastFailed = ref(!job.value && installJob(props.service?.job)?.state === 'failed' ? props.service!.job! : null)
const starting = ref(false)
const result = ref('')

/** release series to pick from (MariaDB); the first is the default */
const versions = computed(() => props.service?.versions ?? [])
const version = ref(versions.value[0] ?? '')
watch(versions, (v) => {
  if (!job.value && !v.includes(version.value)) version.value = v[0] ?? ''
})

const what = computed(() => (version.value ? `${props.title} ${version.value}` : props.title))

// A fresher service list arrived with an install running: follow it.
watch(
  () => props.service?.job,
  (j) => {
    if (!job.value && j && isRunning(installJob(j))) {
      lastFailed.value = null
      job.value = j
    }
  },
)

async function install(): Promise<void> {
  if (starting.value) return
  starting.value = true
  try {
    result.value = ''
    lastFailed.value = null
    job.value = await api.serviceInstall(props.name, version.value)
  } catch (e) {
    toastError(e)
  } finally {
    starting.value = false
  }
}

function onFinished(j: Job): void {
  result.value = j.state
}
</script>

<template>
  <section class="card install" :aria-label="`Cài đặt ${title}`">
    <InstallPlan
      v-model:version="version"
      :name="name"
      :title="title"
      :service="service"
      :heading="`${title} chưa được cài đặt`"
      :level="2"
      :points="points"
      :icon="icon"
      :disabled="starting || (!!job && result !== 'failed')"
    />

    <AlertBox v-if="lastFailed" tone="warn">
      Lần cài trước không thành công{{ lastFailed.error ? `: ${lastFailed.error}` : '.' }} Bạn có thể cài lại.
    </AlertBox>

    <template v-if="job">
      <JobLog :key="job.id" :job="job" @finished="onFinished" />
      <AlertBox v-if="result === 'done'" tone="ok">Đã cài đặt xong {{ title }}.</AlertBox>
    </template>

    <div class="install-actions">
      <BaseButton v-if="result === 'done'" variant="primary" @click="emit('installed')">Xong</BaseButton>
      <BaseButton v-else-if="!job || result === 'failed'" variant="primary" :loading="starting" @click="install">
        <template #icon><AppIcon :name="result === 'failed' ? 'refresh' : 'download'" :size="14" /></template>
        {{ result === 'failed' ? 'Cài lại' : 'Cài đặt' }} {{ what }}
      </BaseButton>
      <p v-if="!job || result === 'failed'" class="install-wait">Thường mất 1–3 phút.</p>
      <p v-else-if="result !== 'done'" class="install-wait">
        Đang cài đặt, thường mất 1–3 phút. Có thể rời trang này: việc cài đặt vẫn tiếp tục.
      </p>
    </div>
  </section>
</template>

<style scoped>
.install {
  display: grid;
  gap: 14px;
  padding: 20px;
}
.install-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
}
.install-wait {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
</style>
