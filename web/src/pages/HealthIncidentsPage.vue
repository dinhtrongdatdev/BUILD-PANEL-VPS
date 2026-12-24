<script setup lang="ts">
import { ref } from 'vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import RouteTabs from '../components/ui/RouteTabs.vue'
import { useHealth } from '../composables/useHealth'
import { useNow } from '../composables/useNow'
import { incidentTabs } from './health/tabs'
import IncidentLog from './health/IncidentLog.vue'

// "Sự cố", tab "Nhật ký sự cố" (/health/incidents): every period a check spent
// at warn or crit. The log follows the shared health summary (a new
// evaluation fetches its newest page again); "Làm mới" reloads it outright.
const { health } = useHealth()
const now = useNow(15_000)
/** bumped by "Làm mới": the log is mounted again and reads its first page */
const reloadKey = ref(0)
</script>

<template>
  <div class="page">
    <PageHeader
      title="Sự cố"
      description="Mỗi lần có sự cố: bắt đầu, kết thúc và kéo dài bao lâu."
    >
      <BaseButton @click="reloadKey++">
        <template #icon><AppIcon name="refresh" :size="14" /></template>
        Làm mới
      </BaseButton>
    </PageHeader>

    <RouteTabs label="Các phần của Sự cố" :tabs="incidentTabs" />

    <IncidentLog :key="reloadKey" :checked-at="health?.checked_at ?? 0" :now="now" />
  </div>
</template>
