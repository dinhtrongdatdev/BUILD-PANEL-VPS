<script setup lang="ts">
import { ref } from 'vue'
import type { Job } from '../api/types'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import { toast } from '../state/toast'
import AppCard from './apps/AppCard.vue'
import { useServices } from './apps/useServices'
import JobDialog from './database/JobDialog.vue'

// "Ứng dụng": the server software the panel installs and manages (MariaDB,
// Redis, and whatever /api/services lists later), one card each.
const { services, error, stale, refresh, patch, track, settle, jobOf } = useServices(5000)

/** the job whose log is open */
const shown = ref<Job | null>(null)

function onStarted(name: string, job: Job): void {
  track(name, job)
  shown.value = job
  refresh()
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

    <div v-else-if="!services" class="apps" aria-hidden="true">
      <div v-for="i in 2" :key="i" class="card card-pad skeleton-stack">
        <SkeletonBlock width="45%" />
        <SkeletonBlock width="70%" />
        <SkeletonBlock width="55%" />
        <SkeletonBlock height="30px" />
      </div>
    </div>

    <div v-else-if="services.length === 0" class="card">
      <EmptyState icon="apps" title="Chưa có ứng dụng nào">Phiên bản panel này chưa quản lý ứng dụng nào.</EmptyState>
    </div>

    <div v-else class="apps">
      <AppCard
        v-for="s in services"
        :key="s.name"
        :service="s"
        :job="jobOf(s)"
        @changed="refresh"
        @enabled="patch(s.name, { enabled: $event })"
        @started="onStarted(s.name, $event)"
        @open="shown = $event"
      />
    </div>

    <JobDialog :job="shown" @close="closeJob" @finished="onFinished" />
  </div>
</template>

<style scoped>
.apps {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 340px), 1fr));
  gap: 14px;
  align-items: stretch;
}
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
</style>
