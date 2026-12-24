<script setup lang="ts">
import { ref } from 'vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import RouteTabs from '../components/ui/RouteTabs.vue'
import SuspectsCard from './health/SuspectsCard.vue'
import { trafficTabs } from './health/tabs'

// "Lưu lượng", tab "IP nghi tấn công" (/health/suspects): the addresses that
// send far more than the busiest visitor usually does, and banning them.
const card = ref<InstanceType<typeof SuspectsCard> | null>(null)
</script>

<template>
  <div class="page">
    <PageHeader title="Lưu lượng" description="IP gửi dồn dập vào các website và cách chặn chúng.">
      <BaseButton @click="card?.refresh()">
        <template #icon><AppIcon name="refresh" :size="14" /></template>
        Làm mới
      </BaseButton>
    </PageHeader>
    <RouteTabs label="Các phần của Lưu lượng" :tabs="trafficTabs" />
    <SuspectsCard ref="card" />
  </div>
</template>
