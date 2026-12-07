<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../../api'
import type { Job, ServiceInfo, ServiceName } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import FormField from '../../components/ui/FormField.vue'
import { toastError } from '../../state/toast'
import JobLog from './JobLog.vue'
import { isRunning } from './shared'

// A service that is not installed yet: what installing does, the button, and
// then the install log. An install that is already running (started from
// another tab, or before a reload) is followed straight away.
const props = defineProps<{ name: ServiceName; title: string; service: ServiceInfo | null; points: string[] }>()
const emit = defineEmits<{ installed: [] }>()

const job = ref<Job | null>(isRunning(props.service?.job) ? props.service!.job! : null)
/** the previous install, when it failed and nothing runs now */
const lastFailed = ref(!job.value && props.service?.job?.state === 'failed' ? props.service.job : null)
const starting = ref(false)
const result = ref('')

/** release series to pick from (MariaDB); the first is the default */
const versions = computed(() => props.service?.versions ?? [])
const version = ref(versions.value[0] ?? '')
watch(versions, (v) => {
  if (!v.includes(version.value)) version.value = v[0] ?? ''
})

// A fresher service list arrived with an install running: follow it.
watch(
  () => props.service?.job,
  (j) => {
    if (!job.value && j && isRunning(j)) {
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
    <div class="install-head">
      <span class="install-icon" aria-hidden="true"><AppIcon name="database" :size="22" /></span>
      <div class="install-heading">
        <h2 class="install-title">{{ title }} chưa được cài đặt</h2>
        <p class="install-sub">Khi bấm “Cài đặt”, panel sẽ:</p>
        <p v-if="service?.source" class="install-source">Nguồn: {{ service.source }}</p>
      </div>
    </div>
    <ul class="install-points">
      <li v-for="p in points" :key="p">
        <AppIcon name="check" :size="14" />
        <span>{{ p }}</span>
      </li>
    </ul>

    <FormField
      v-if="versions.length"
      v-slot="f"
      class="install-version"
      label="Phiên bản"
      hint="Các bản LTS được hỗ trợ dài hạn; bản vá bảo mật trong cùng dòng được tự động cài."
    >
      <select
        :id="f.id"
        v-model="version"
        class="input"
        :disabled="!!job && result !== 'failed'"
        :aria-describedby="f.describedby"
      >
        <option v-for="(v, i) in versions" :key="v" :value="v">
          {{ title }} {{ v }}{{ i === 0 ? ' (mới nhất, khuyên dùng)' : '' }}
        </option>
      </select>
    </FormField>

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
        {{ result === 'failed' ? 'Cài lại' : 'Cài đặt' }}
      </BaseButton>
      <p v-else class="install-wait">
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
.install-head {
  display: flex;
  align-items: flex-start;
  gap: 12px;
}
.install-icon {
  flex: none;
  display: grid;
  place-items: center;
  width: 40px;
  height: 40px;
  border-radius: var(--radius);
  background: var(--accent-soft);
  color: var(--accent);
}
.install-heading {
  min-width: 0;
}
.install-title {
  font-size: var(--fs-lg);
  font-weight: 600;
}
.install-sub {
  margin-top: 2px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.install-source {
  margin-top: 2px;
  font-size: var(--fs-xs);
  color: var(--text-3);
  overflow-wrap: anywhere;
}
.install-version {
  max-width: 360px;
}
.install-points {
  display: grid;
  gap: 6px;
  margin: 0;
  padding: 0;
  list-style: none;
  font-size: var(--fs-sm);
}
.install-points li {
  display: flex;
  align-items: flex-start;
  gap: 8px;
}
.install-points .icon {
  flex: none;
  margin-top: 3px;
  color: var(--ok);
}
.install-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
}
.install-wait {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
</style>
