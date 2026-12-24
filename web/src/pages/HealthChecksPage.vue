<script setup lang="ts">
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import RouteTabs from '../components/ui/RouteTabs.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import { useHealth } from '../composables/useHealth'
import CheckGroups from './health/CheckGroups.vue'
import { incidentTabs } from './health/tabs'

// "Sự cố", tab "Tất cả kiểm tra" (/health/checks): everything the panel looks
// at every minute, also what is fine.
const { health, error, loading, refresh } = useHealth()
</script>

<template>
  <div class="page">
    <PageHeader title="Sự cố" description="Mọi thứ panel tự kiểm tra mỗi phút, kể cả những mục đang bình thường.">
      <BaseButton :loading="loading && !!health" :disabled="!health && !error" @click="refresh">
        <template #icon><AppIcon name="refresh" :size="14" /></template>
        Kiểm tra lại
      </BaseButton>
    </PageHeader>
    <RouteTabs label="Các phần của Sự cố" :tabs="incidentTabs" />
    <CheckGroups v-if="health" :checks="health.checks" />
    <div v-else-if="error" class="card">
      <EmptyState icon="alert" title="Không tải được các kiểm tra">
        {{ error }}
        <template #actions><BaseButton @click="refresh">Thử lại</BaseButton></template>
      </EmptyState>
    </div>
    <div v-else class="card card-pad skeleton-stack" aria-hidden="true">
      <SkeletonBlock v-for="j in 5" :key="j" :width="`${92 - j * 10}%`" />
    </div>
  </div>
</template>
