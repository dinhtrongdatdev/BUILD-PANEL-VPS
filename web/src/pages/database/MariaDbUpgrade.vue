<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../../api'
import type { Job, ServiceInfo } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import { confirmDialog } from '../../state/confirm'
import { toastError } from '../../state/toast'
import { compareSeries } from './shared'

// "Có dòng phiên bản mới hơn": moves MariaDB to a newer release series.
// Renders nothing while there is none. The caller follows the job it starts.
// `inset`: a framed box inside a card body instead of a full-width band.
const props = defineProps<{ service: ServiceInfo | null; inset?: boolean; disabled?: boolean }>()
const emit = defineEmits<{ started: [job: Job] }>()

/** newest first */
const upgrades = computed(() => [...(props.service?.upgrades ?? [])].sort((a, b) => compareSeries(b, a)))
const upgradeTo = ref('')
watch(
  upgrades,
  (u) => {
    if (!u.includes(upgradeTo.value)) upgradeTo.value = u[0] ?? ''
  },
  { immediate: true },
)
const upgrading = ref(false)

async function upgrade(): Promise<void> {
  const to = upgradeTo.value
  if (!to || upgrading.value) return
  const from = props.service?.series ? ` ${props.service.series}` : ''
  const ok = await confirmDialog({
    title: `Nâng cấp MariaDB${from} lên ${to}?`,
    message:
      'Trước khi nâng cấp, panel sao lưu mọi database. Sau đó MariaDB được cài bản mới và khởi động lại: các ứng dụng mất kết nối trong chốc lát. ' +
      'Không hỗ trợ quay về dòng phiên bản cũ sau khi đã nâng cấp; nếu cần, chỉ có thể khôi phục dữ liệu từ bản sao lưu.',
    confirmText: `Nâng cấp lên ${to}`,
  })
  if (!ok) return
  upgrading.value = true
  try {
    emit('started', await api.serviceUpgrade('mariadb', to))
  } catch (e) {
    toastError(e)
  } finally {
    upgrading.value = false
  }
}
</script>

<template>
  <div v-if="upgrades.length" class="upgrade" :class="{ 'is-inset': inset }">
    <p class="upgrade-text">
      <AppIcon name="arrow-up" :size="14" />
      Có dòng phiên bản mới hơn{{ upgrades.length > 1 ? ':' : ` (${upgrades[0]}).` }}
    </p>
    <div class="upgrade-acts">
      <select
        v-if="upgrades.length > 1"
        v-model="upgradeTo"
        class="input upgrade-select"
        aria-label="Phiên bản nâng cấp"
        :disabled="disabled"
      >
        <option v-for="(u, i) in upgrades" :key="u" :value="u">MariaDB {{ u }}{{ i === 0 ? ' (mới nhất)' : '' }}</option>
      </select>
      <BaseButton size="sm" variant="primary" :loading="upgrading" :disabled="disabled" @click="upgrade">
        Nâng cấp lên {{ upgradeTo }}
      </BaseButton>
    </div>
  </div>
</template>

<style scoped>
.upgrade {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 6px 12px;
  padding: 8px 16px;
  border-top: 1px solid var(--accent-border);
  background: var(--accent-soft);
}
.upgrade.is-inset {
  padding: 10px 14px;
  border: 1px solid var(--accent-border);
  border-radius: var(--radius);
}
.upgrade-text {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--fs-sm);
  color: var(--accent);
  font-weight: 500;
}
.upgrade-acts {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
.upgrade-select {
  width: auto;
  min-height: 30px;
  padding-top: 3px;
  padding-bottom: 3px;
  font-size: var(--fs-sm);
}
</style>
