<script setup lang="ts">
import { ref } from 'vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import { useHealth } from '../composables/useHealth'
import { useNow } from '../composables/useNow'
import HealthTabs from './health/HealthTabs.vue'
import IncidentLog from './health/IncidentLog.vue'

// "Giám sát", tab "Nhật ký sự cố" (/health/incidents): every period a check spent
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
      title="Giám sát"
      description="Những gì đang bất thường trên VPS, ở đâu và cách xử lý. Panel tự kiểm tra lại mỗi phút."
    >
      <BaseButton @click="reloadKey++">
        <template #icon><AppIcon name="refresh" :size="14" /></template>
        Làm mới
      </BaseButton>
    </PageHeader>

    <HealthTabs />

    <IncidentLog :key="reloadKey" :checked-at="health?.checked_at ?? 0" :now="now" />
  </div>
</template>
