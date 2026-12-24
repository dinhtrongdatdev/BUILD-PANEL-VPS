<script setup lang="ts">
import PageHeader from '../components/ui/PageHeader.vue'
import AlertSettings from './settings/AlertSettings.vue'

// "Cảnh báo" (/alerts, also /settings?tab=alerts from before): where problems
// are sent, and which ones.
</script>

<template>
  <div class="page">
    <PageHeader title="Cảnh báo" description="Khi có sự cố, panel nhắn cho bạn qua Telegram hoặc email. Chọn nơi nhận và mức báo ở đây." />
    <AlertSettings />
  </div>
</template>
