<script setup lang="ts">
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import RouteTabs from '../components/ui/RouteTabs.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import { useHealth } from '../composables/useHealth'
import { useNow } from '../composables/useNow'
import AttacksCard from './health/AttacksCard.vue'
import { trafficTabs } from './health/tabs'

// "Lưu lượng", tab "Dò mật khẩu 24 giờ" (/health/attacks): the attacks summary that comes
// with the health summary (the shared, polled copy), on a page of its own.
const { health, error, stale, loading, refresh } = useHealth()
const now = useNow(15_000)
</script>

<template>
  <div class="page">
    <PageHeader
      title="Lưu lượng"
      description="Ai đang dò mật khẩu SSH và panel trong 24 giờ qua."
    >
      <span v-if="stale" class="stale" role="status">
        <span class="stale-dot" aria-hidden="true" />
        Mất kết nối, đang thử lại…
      </span>
      <BaseButton :loading="loading && !!health" :disabled="!health && !error" @click="refresh">
        <template #icon><AppIcon name="refresh" :size="14" /></template>
        Làm mới
      </BaseButton>
    </PageHeader>

    <RouteTabs label="Các phần của Lưu lượng" :tabs="trafficTabs" />

    <div v-if="!health && error" class="card">
      <EmptyState icon="alert" title="Không tải được thống kê tấn công">
        {{ error }}
        <template #actions>
          <BaseButton @click="refresh">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Thử lại
          </BaseButton>
        </template>
      </EmptyState>
    </div>

    <AttacksCard v-else-if="health" :attacks="health.attacks" :now="now" @changed="refresh" />

    <div v-else class="stack" aria-hidden="true">
      <div class="card card-pad skeleton-stack">
        <SkeletonBlock width="25%" height="18px" />
        <SkeletonBlock width="100%" height="64px" />
      </div>
      <div class="card card-pad skeleton-stack">
        <SkeletonBlock width="30%" />
        <SkeletonBlock v-for="j in 4" :key="j" :width="`${92 - j * 10}%`" />
      </div>
    </div>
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
</style>
