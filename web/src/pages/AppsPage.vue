<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Job } from '../api/types'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonRows from '../components/ui/SkeletonRows.vue'
import { useNow } from '../composables/useNow'
import { toast } from '../state/toast'
import { duration, fromMB } from '../utils/format'
import AppInstallDialog from './apps/AppInstallDialog.vue'
import { appInfo, appTitle, isServiceUp, jobVerb, serviceState, versionText } from './apps/catalog'
import ServiceBootSwitch from './apps/ServiceBootSwitch.vue'
import { useServices } from './apps/useServices'
import JobDialog from './database/JobDialog.vue'
import ServiceControls from './database/ServiceControls.vue'
import { isInstallJob } from './database/shared'

// "Ứng dụng": the server software the panel installs and manages (MariaDB,
// Redis, nginx, and whatever /api/services lists later), one row each, laid
// out as the Website and Go Project lists. An app that is not installed has
// one button, which opens the install dialog.
const { services, error, stale, refresh, patch, track, settle, jobOf } = useServices(5000)
const now = useNow(1000)

const rows = computed(() =>
  (services.value ?? []).map((s) => {
    const job = jobOf(s)
    return {
      s,
      info: appInfo(s.name),
      title: appTitle(s),
      state: serviceState(s),
      up: s.installed && isServiceUp(s.state),
      version: versionText(s),
      /** the job running on it (install, upgrade, uninstall) */
      job,
      /** the last install failed and nothing runs now */
      failed: !s.installed && !job && isInstallJob(s.job) && s.job.state === 'failed',
      /** PHP has its own page: versions are installed and removed one by one there */
      own: s.name === 'php',
      to: s.name === 'php' ? { name: 'app-php' } : { name: 'app-detail', params: { name: s.name } },
    }
  }),
)

// ---- install: one dialog from the choice of release to the result ----

/** name of the app whose install dialog is open */
const installing = ref('')
const installTarget = computed(() => services.value?.find((s) => s.name === installing.value) ?? null)
const installJob = computed(() => (installTarget.value ? jobOf(installTarget.value) : null))

function onInstallStarted(job: Job): void {
  track(installing.value, job)
  refresh()
}

function onInstallFinished(job: Job): void {
  settle(job)
  refresh()
}

function closeInstall(): void {
  installing.value = ''
  refresh()
}

// ---- the other jobs (upgrade, uninstall): their log in a dialog ----

/** the job whose log is open */
const shown = ref<Job | null>(null)

/** "Xem tiến trình": an install goes back to its own dialog. */
function openJob(name: string, installed: boolean, job: Job): void {
  if (!installed && isInstallJob(job)) installing.value = name
  else shown.value = job
}

function onFinished(job: Job): void {
  settle(job)
  if (job.state === 'done') toast.success(`${job.title || 'Tác vụ'}: hoàn tất`)
  refresh()
}

function closeJob(): void {
  shown.value = null
  refresh()
}
</script>

<template>
  <div class="page">
    <PageHeader
      title="Ứng dụng"
      description="Phần mềm máy chủ cho các ứng dụng trên VPS này: cài đặt, bật tắt, cấu hình và xem nhật ký."
    >
      <span v-if="stale" class="stale" role="status">
        <span class="stale-dot" aria-hidden="true" />
        Mất kết nối, đang thử lại…
      </span>
    </PageHeader>

    <div v-if="!services && error" class="card">
      <EmptyState icon="alert" title="Không tải được danh sách ứng dụng">
        {{ error }}
        <template #actions>
          <BaseButton @click="refresh">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Thử lại
          </BaseButton>
        </template>
      </EmptyState>
    </div>

    <div v-else-if="services && services.length === 0" class="card">
      <EmptyState icon="apps" title="Chưa có ứng dụng nào">Phiên bản panel này chưa quản lý ứng dụng nào.</EmptyState>
    </div>

    <section v-else class="card" aria-label="Danh sách ứng dụng">
      <div class="table-wrap">
        <!-- explicit roles: below 860px the rows are laid out as cards (display: grid) -->
        <table class="table atable" role="table">
          <thead role="rowgroup">
            <tr role="row">
              <th role="columnheader" scope="col">Ứng dụng</th>
              <th role="columnheader" scope="col">Trạng thái</th>
              <th role="columnheader" scope="col">Phiên bản</th>
              <th role="columnheader" scope="col" class="is-num">RAM</th>
              <th role="columnheader" scope="col" title="Tự chạy khi khởi động máy">Tự khởi động</th>
              <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
            </tr>
          </thead>
          <tbody role="rowgroup">
            <template v-if="services">
              <tr v-for="r in rows" :key="r.s.name" role="row" :class="{ 'is-absent': !r.s.installed }">
                <td role="cell" class="is-name">
                  <div class="app">
                    <span class="app-icon" aria-hidden="true"><AppIcon :name="r.info.icon" :size="18" /></span>
                    <div class="app-text">
                      <RouterLink class="alink" :to="r.to">{{ r.title }}</RouterLink>
                      <span v-if="r.info.description" class="cell-sub">{{ r.info.description }}</span>
                    </div>
                  </div>
                </td>
                <td role="cell" class="is-state">
                  <template v-if="r.job">
                    <BaseBadge tone="accent">
                      <span class="spinner state-spin" aria-hidden="true" />
                      {{ jobVerb(r.job) }}
                    </BaseBadge>
                    <span v-if="r.job.started" class="cell-sub is-time">
                      {{ duration(Math.max(0, now - r.job.started)) }}
                    </span>
                  </template>
                  <template v-else>
                    <BaseBadge :tone="r.state.tone">
                      <span class="state-dot" aria-hidden="true" />
                      {{ r.state.label }}
                    </BaseBadge>
                    <span v-if="r.failed" class="cell-sub is-warn">Lần cài trước lỗi</span>
                  </template>
                </td>
                <td
                  role="cell"
                  class="is-nowrap is-num-left"
                  :class="{ 'is-blank': !r.s.installed }"
                  data-label="Phiên bản"
                >
                  {{ (r.s.installed && r.version) || '–' }}
                </td>
                <td role="cell" class="is-num is-ram" :class="{ 'is-blank': !r.s.installed }" data-label="RAM">
                  {{ r.up ? fromMB(r.s.memory_mb) : '–' }}
                </td>
                <td
                  role="cell"
                  class="is-boot"
                  :class="{ 'is-blank': !r.s.installed }"
                  data-label="Tự chạy khi khởi động máy"
                >
                  <ServiceBootSwitch
                    v-if="r.s.installed && !r.own"
                    compact
                    :name="r.s.name"
                    :title="r.title"
                    :enabled="r.s.enabled"
                    :disabled="!!r.job"
                    @changed="patch(r.s.name, { enabled: $event })"
                  />
                  <template v-else>–</template>
                </td>
                <td role="cell" class="is-action">
                  <div class="actions">
                    <BaseButton v-if="r.job" size="sm" @click="openJob(r.s.name, r.s.installed, r.job)">
                      Xem tiến trình
                    </BaseButton>
                    <RouterLink v-else-if="r.own && !r.s.installed" class="btn btn-primary btn-sm" :to="r.to">
                      <AppIcon name="download" :size="14" />
                      <span class="btn-label">Cài đặt</span>
                    </RouterLink>
                    <ServiceControls
                      v-else-if="r.s.installed && !r.own"
                      compact
                      :name="r.s.name"
                      :title="r.title"
                      :running="r.up"
                      @done="refresh"
                    />
                    <BaseButton v-else-if="!r.s.installed" variant="primary" size="sm" @click="installing = r.s.name">
                      <template #icon><AppIcon name="download" :size="14" /></template>
                      Cài đặt
                    </BaseButton>
                    <RouterLink
                      v-if="r.s.installed"
                      class="btn btn-secondary btn-sm"
                      :to="r.to"
                      :aria-label="`Quản lý ${r.title}`"
                    >
                      <AppIcon name="settings" :size="14" />
                      <span class="btn-label">Quản lý</span>
                    </RouterLink>
                  </div>
                </td>
              </tr>
            </template>
            <SkeletonRows v-else :cols="6" :rows="3" />
          </tbody>
        </table>
      </div>
    </section>

    <AppInstallDialog
      :open="!!installing"
      :service="installTarget"
      :job="installJob"
      @close="closeInstall"
      @started="onInstallStarted"
      @finished="onInstallFinished"
    />
    <JobDialog :job="shown" @close="closeJob" @finished="onFinished" />
  </div>
</template>

<style scoped>
.stale {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--fs-sm);
  color: var(--warn);
}
.stale-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--meter-warn);
}

.app {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}
.app-icon {
  flex: none;
  display: grid;
  place-items: center;
  width: 34px;
  height: 34px;
  border: 1px solid transparent;
  border-radius: var(--radius);
  background: var(--accent-soft);
  color: var(--accent);
}
/* not installed: hollow, so it differs by shape as well as colour */
.is-absent .app-icon {
  border: 1px dashed var(--border-strong);
  background: transparent;
  color: var(--text-3);
}
.app-text {
  min-width: 0;
}
.alink {
  font-weight: 600;
  color: var(--text);
  text-decoration: none;
  border-radius: 2px;
}
.alink:hover {
  color: var(--accent);
}
.state-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}
.state-spin {
  width: 10px;
  height: 10px;
  border-width: 1.5px;
}
.cell-sub.is-time {
  margin-top: 2px;
  font-variant-numeric: tabular-nums;
}
.cell-sub.is-warn {
  margin-top: 2px;
  color: var(--warn);
}
.atable .is-blank {
  color: var(--text-3);
}
.actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 6px;
}

/* Narrow content column: every app becomes a card instead of a wide row
   (earlier than the Website list: the action column here is wider).
   :deep() so the skeleton rows (a child component) fold the same way. */
@container page (max-width: 860px) {
  .atable,
  .atable tbody,
  .atable :deep(td) {
    display: block;
  }
  .atable thead {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
  }
  .atable tbody :deep(tr) {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto;
    gap: 12px;
    padding: 14px 16px;
    border-bottom: 1px solid var(--border);
  }
  .atable tbody :deep(tr:last-child) {
    border-bottom: 0;
  }
  .atable tbody tr:not(.skeleton-row):hover td {
    background: transparent;
  }
  .atable :deep(td),
  .atable :deep(td:first-child),
  .atable :deep(td:last-child) {
    width: auto;
    padding: 0;
    border: 0;
    text-align: left;
  }
  .atable td[data-label]::before {
    content: attr(data-label);
    display: block;
    font-size: var(--fs-xs);
    color: var(--text-2);
  }
  .atable .is-name {
    grid-column: 1 / 3;
    font-size: var(--fs-md);
  }
  .atable .is-state {
    grid-column: 3;
    justify-self: end;
    text-align: right;
  }
  .atable .is-ram {
    grid-column: 2 / -1;
  }
  .atable .is-boot {
    grid-column: 1 / -1;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
  }
  .atable .is-action {
    grid-column: 1 / -1;
  }
  /* nothing to say about an app that is not installed */
  .atable td.is-blank {
    display: none;
  }
  .actions {
    flex-wrap: wrap;
    justify-content: flex-start;
  }
}
</style>
