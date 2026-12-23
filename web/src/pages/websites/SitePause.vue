<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../../api'
import type { Site } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import { dateTime } from '../../utils/format'

// One button that shuts a single website (hacked, attacked, unpaid) and one
// that opens it again. Paused, it is a notice at the top of the page.
const props = defineProps<{ site: Site }>()
const emit = defineEmits<{ changed: [] }>()

const busy = ref(false)
const main = computed(() => props.site.domains[0] ?? props.site.name)
const isPhp = computed(() => props.site.kind === 'php')

async function set(on: boolean): Promise<void> {
  if (
    on &&
    !(await confirmDialog({
      title: `Tạm dừng ${main.value}?`,
      message: `Khách sẽ thấy "Website đang bảo trì trong ít phút, vui lòng thử lại sau"${isPhp.value ? ', PHP của website bị tắt hẳn' : ''}. Các website khác không bị ảnh hưởng, dữ liệu giữ nguyên.`,
      confirmText: 'Tạm dừng',
      danger: true,
    }))
  )
    return
  busy.value = true
  try {
    await api.pauseSite(props.site.name, on)
    toast.success(on ? `Đã tạm dừng ${main.value}` : `${main.value} đã chạy lại`)
  } catch (e) {
    toastError(e)
  } finally {
    busy.value = false
    emit('changed')
  }
}
</script>

<template>
  <AlertBox v-if="site.paused_at" tone="warn" class="paused">
    <div class="row">
      <span class="text">
        <strong>Website đang tạm dừng</strong> từ {{ dateTime(site.paused_at) }}: khách chỉ thấy thông báo đang bảo trì{{
          isPhp ? ', PHP đã tắt' : ''
        }}. File và database vẫn sửa được bình thường.
      </span>
      <BaseButton size="sm" variant="primary" :loading="busy" @click="set(false)">
        <template #icon><AppIcon name="play" :size="13" /></template>
        Cho chạy lại
      </BaseButton>
    </div>
  </AlertBox>
  <BaseCard v-else title="Tạm dừng website" subtitle="Khi website bị hack, bị tấn công hoặc cần sửa gấp">
    <template #actions>
      <BaseButton size="sm" :loading="busy" @click="set(true)">
        <template #icon><AppIcon name="pause" :size="13" /></template>
        Tạm dừng
      </BaseButton>
    </template>
    <p class="muted">
      Khách thấy thông báo đang bảo trì, {{ isPhp ? 'PHP của website bị tắt hẳn nên mã độc ngừng chạy, ' : '' }}các website khác
      vẫn chạy bình thường. Không mất dữ liệu, bật lại lúc nào cũng được.
      <template v-if="site.kind === 'project'">
        Project phía sau vẫn chạy: muốn dừng cả nó thì bấm Dừng trong trang project.
      </template>
    </p>
  </BaseCard>
</template>

<style scoped>
.paused {
  margin-bottom: 16px;
}
.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 16px;
}
.text {
  flex: 1 1 260px;
}
.muted {
  margin: 0;
  color: var(--text-2);
  font-size: var(--fs-sm);
}
</style>
