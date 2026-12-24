<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../../api'
import type { Site } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import { toast, toastError } from '../../state/toast'
import { dateTime } from '../../utils/format'

// A website whose last domain was taken off its project: it is still there,
// so it can come back in one click, or be deleted for good.
const props = defineProps<{ site: Site }>()
const emit = defineEmits<{ attached: [site: Site] }>()

const busy = ref(false)
const main = computed(() => props.site.domains[0] ?? props.site.name)

async function attach(): Promise<void> {
  busy.value = true
  try {
    const s = await api.detachSite(props.site.name, false)
    toast.success(`Đã gắn lại ${main.value} vào project ${s.project}`)
    emit('attached', s)
  } catch (e) {
    toastError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <AlertBox tone="warn">
    <div class="row">
      <span class="text">
        <strong>{{ main }} đã gỡ khỏi project {{ site.project }}, nhưng website vẫn còn</strong> (gỡ lúc
        {{ dateTime(site.detached_at) }}). Khách vào sẽ thấy thông báo đang bảo trì; SSL và cài đặt được giữ nguyên. Gỡ
        nhầm thì gắn lại, không dùng nữa thì xóa website.
      </span>
      <span class="acts">
        <BaseButton size="sm" variant="primary" :loading="busy" @click="attach">
          <template #icon><AppIcon name="restore" :size="13" /></template>
          Gắn lại
        </BaseButton>
        <RouterLink
          class="btn btn-secondary btn-sm"
          :to="{ name: 'website-detail', params: { name: site.name }, hash: '#xoa-website' }"
        >
          <AppIcon name="trash" :size="13" />
          <span class="btn-label">Xóa website</span>
        </RouterLink>
      </span>
    </div>
  </AlertBox>
</template>

<style scoped>
.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 16px;
}
.text {
  flex: 1 1 260px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.acts {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
</style>
