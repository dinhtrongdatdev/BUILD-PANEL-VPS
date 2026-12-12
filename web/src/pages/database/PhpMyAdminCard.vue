<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Job, PmaStatus } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { usePolling } from '../../composables/usePolling'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import { copyText } from '../../utils/clipboard'
import JobDialog from './JobDialog.vue'
import PmaDialog from './PmaDialog.vue'
import { isRunning } from './shared'

// phpMyAdmin under the databases: install it, open it, change its port,
// PHP version, allowed addresses or secret path, update it, remove it.
const status = shallowRef<PmaStatus | null>(null)
const error = ref('')

async function load(signal?: AbortSignal): Promise<void> {
  try {
    const s = await api.pma({ signal })
    status.value = s
    error.value = ''
    if (s.job && isRunning(s.job) && !job.value) job.value = s.job
  } catch (e) {
    if (!isHandled(e) && !status.value) error.value = errorMessage(e)
  }
}

const poll = usePolling((signal) => load(signal), 15_000)

/** https://<the host the panel is opened on>:<port>/<token>/ */
const url = computed(() => {
  const s = status.value
  if (!s?.installed) return ''
  const host = location.hostname.includes(':') ? `[${location.hostname}]` : location.hostname
  return `https://${host}:${s.port}${s.path}`
})
const running = computed(() => status.value?.state === 'active')
const outdated = computed(() => !!status.value?.installed && !!status.value.latest && status.value.version !== status.value.latest)

const dialog = ref<'install' | 'settings' | null>(null)
const job = ref<Job | null>(null)

function onStarted(j: Job): void {
  dialog.value = null
  job.value = j
}

function onSaved(s: PmaStatus): void {
  dialog.value = null
  status.value = s
  toast.success('Đã lưu cài đặt phpMyAdmin')
}

function onJobFinished(j: Job): void {
  if (j.state === 'done') toast.success(`${j.title}: hoàn tất`)
  void poll.refresh()
}

function closeJob(): void {
  job.value = null
  void poll.refresh()
}

const updating = ref(false)

async function update(): Promise<void> {
  if (updating.value) return
  updating.value = true
  try {
    job.value = (await api.pmaInstall({ php: '', port: 0, allow: [] })).job
  } catch (e) {
    toastError(e)
  } finally {
    updating.value = false
  }
}

async function copyLink(): Promise<void> {
  if (await copyText(url.value)) toast.success('Đã sao chép link phpMyAdmin')
  else toast.error('Trình duyệt không cho sao chép. Hãy chọn và sao chép thủ công.')
}

const removing = ref(false)

async function remove(): Promise<void> {
  if (removing.value) return
  const ok = await confirmDialog({
    title: 'Gỡ phpMyAdmin?',
    message:
      'Panel gỡ server nginx, php-fpm và file của phpMyAdmin, đóng cổng trên tường lửa. Database không bị ảnh hưởng. Có thể cài lại bất cứ lúc nào (đường dẫn bí mật sẽ khác).',
    confirmText: 'Gỡ',
    danger: true,
  })
  if (!ok) return
  removing.value = true
  try {
    await api.pmaUninstall()
    toast.success('Đã gỡ phpMyAdmin')
  } catch (e) {
    toastError(e)
  } finally {
    removing.value = false
    void poll.refresh()
  }
}
</script>

<template>
  <BaseCard
    title="phpMyAdmin"
    subtitle="Quản lý database trên trình duyệt. Chạy bằng nginx và PHP mà panel đã cài, trên cổng riêng với đường dẫn bí mật."
  >
    <template v-if="status?.installed" #actions>
      <a class="btn btn-primary btn-sm" :href="url" target="_blank" rel="noopener noreferrer">
        <AppIcon name="external" :size="14" />
        Mở phpMyAdmin
      </a>
    </template>

    <div v-if="!status && error" class="pma-body">
      <p class="is-muted">Không tải được trạng thái phpMyAdmin: {{ error }}</p>
      <BaseButton size="sm" @click="poll.refresh()">Thử lại</BaseButton>
    </div>

    <div v-else-if="!status" class="skeleton-stack" aria-hidden="true">
      <SkeletonBlock width="60%" />
      <SkeletonBlock width="40%" />
    </div>

    <div v-else-if="!status.installed" class="pma-body">
      <p class="pma-text">
        Chưa cài. Panel tải bản chính thức {{ status.latest }} (có kiểm tra SHA-256), chạy nó bằng một bản PHP đã cài và mở
        trên một cổng riêng, chỉ ai có link bí mật mới tới được trang đăng nhập.
      </p>
      <BaseButton variant="primary" size="sm" @click="dialog = 'install'">
        <template #icon><AppIcon name="plus" :size="14" /></template>
        Cài phpMyAdmin
      </BaseButton>
    </div>

    <div v-else class="pma-body">
      <div class="facts">
        <BaseBadge :tone="running ? 'ok' : 'danger'">
          <span class="state-dot" aria-hidden="true" />
          {{ running ? 'Đang chạy' : 'Không chạy' }}
        </BaseBadge>
        <span class="fact"><span class="fact-k">Phiên bản</span> {{ status.version }}</span>
        <span class="fact"><span class="fact-k">PHP</span> {{ status.php }}</span>
        <span class="fact"><span class="fact-k">Cổng</span> <code>{{ status.port }}</code></span>
        <span class="fact">
          <span class="fact-k">IP được vào</span>
          {{ status.allow.length ? status.allow.join(', ') : 'mọi IP' }}
        </span>
      </div>
      <div class="link">
        <code class="link-url">{{ url }}</code>
        <button type="button" class="icon-btn icon-btn-sm" title="Sao chép link" aria-label="Sao chép link phpMyAdmin" @click="copyLink">
          <AppIcon name="copy" :size="14" />
        </button>
      </div>
      <p class="pma-note">
        Giữ link này như mật khẩu. Đăng nhập bằng user của database (không dùng được <code>root</code>). Trình duyệt có thể
        cảnh báo chứng chỉ giống khi mở panel: panel dùng chung chứng chỉ của nó.
      </p>
      <div class="acts">
        <BaseButton v-if="outdated" size="sm" variant="primary" :loading="updating" @click="update">
          <template #icon><AppIcon name="refresh" :size="14" /></template>
          Cập nhật lên {{ status.latest }}
        </BaseButton>
        <BaseButton size="sm" @click="dialog = 'settings'">
          <template #icon><AppIcon name="settings" :size="14" /></template>
          Cài đặt
        </BaseButton>
        <BaseButton size="sm" variant="ghost" :loading="removing" @click="remove">
          <template #icon><AppIcon name="trash" :size="14" /></template>
          Gỡ
        </BaseButton>
      </div>
    </div>

    <PmaDialog :mode="dialog" :status="status" @close="dialog = null" @started="onStarted" @saved="onSaved" />
    <JobDialog :job="job" @close="closeJob" @finished="onJobFinished" />
  </BaseCard>
</template>

<style scoped>
.pma-body {
  display: grid;
  gap: 12px;
  justify-items: start;
}
.pma-text,
.pma-note {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.facts {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 18px;
}
.fact {
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
.fact-k {
  color: var(--text-2);
}
code {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.state-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}
.link {
  display: flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
}
.link-url {
  padding: 4px 8px;
  border-radius: var(--radius);
  background: var(--surface-2);
  overflow-wrap: anywhere;
}
.acts {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
</style>
