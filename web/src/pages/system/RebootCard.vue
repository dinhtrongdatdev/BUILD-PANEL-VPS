<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../../api'
import type { SystemUpdates } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import { useNow } from '../../composables/useNow'
import { toast, toastError } from '../../state/toast'
import { clock } from '../../utils/format'
import { countdown, nameList, needsReboot, rebootReason } from './shared'

// "Khởi động lại VPS": what a reboot does, the buttons that open the reboot
// dialog (now, or scheduled), and while one is scheduled a countdown with
// "Hủy". When the countdown reaches zero the page takes over (`due`).
const props = defineProps<{ status: SystemUpdates }>()
const emit = defineEmits<{
  /** open the reboot dialog with this delay preselected (seconds) */
  ask: [delaySec: number]
  /** the scheduled reboot was cancelled */
  cancelled: []
  /** the scheduled moment has come */
  due: [at: number]
}>()

/** a moment further in the past than this did not lead to a reboot: say so instead of waiting for it */
const OVERDUE_SEC = 120

const now = useNow(1000)
const cancelling = ref(false)

const at = computed(() => props.status.reboot_at)
const left = computed(() => (at.value > 0 ? at.value - now.value : 0))
const overdue = computed(() => at.value > 0 && left.value <= -OVERDUE_SEC)
const upgrading = computed(() => props.status.upgrade.running)
const reboot = computed(() => needsReboot(props.status))

// Once per scheduled moment.
let fired = 0
watch(
  [at, left],
  () => {
    if (at.value > 0 && left.value <= 0 && !overdue.value && fired !== at.value) {
      fired = at.value
      emit('due', at.value)
    }
  },
  { immediate: true },
)

async function cancel(): Promise<void> {
  if (cancelling.value) return
  cancelling.value = true
  try {
    await api.systemRebootCancel()
    toast.success('Đã hủy hẹn giờ khởi động lại')
    emit('cancelled')
  } catch (e) {
    toastError(e)
  } finally {
    cancelling.value = false
  }
}
</script>

<template>
  <BaseCard title="Khởi động lại VPS" subtitle="Cần sau khi cài kernel mới hoặc một số bản vá bảo mật">
    <div class="rb">
      <div v-if="at > 0" class="rb-timer" role="timer" aria-live="off">
        <AppIcon name="clock" :size="18" />
        <p v-if="overdue" class="rb-timer-text">
          Đã hẹn khởi động lại lúc {{ clock(at, true) }} nhưng VPS chưa khởi động lại.
        </p>
        <p v-else class="rb-timer-text">
          VPS sẽ khởi động lại sau <strong class="rb-left">{{ countdown(left) }}</strong>
          <span class="rb-at">(lúc {{ clock(at, true) }})</span>
        </p>
        <BaseButton size="sm" :loading="cancelling" @click="cancel">Hủy</BaseButton>
      </div>

      <AlertBox v-else-if="reboot" tone="warn">
        <strong>VPS cần khởi động lại {{ rebootReason(status) }}.</strong>
        <template v-if="status.reboot_packages.length">
          Do các gói: <span class="rb-mono">{{ nameList(status.reboot_packages) }}</span>.
        </template>
      </AlertBox>

      <p class="rb-text">
        Sau khi VPS khởi động xong, các dịch vụ của panel, website (nginx), MariaDB, Redis và các Go project tự chạy lại.
        Việc này thường mất 1–2 phút; trong lúc đó website và panel không truy cập được, các phiên SSH bị ngắt.
      </p>

      <AlertBox v-if="upgrading" tone="info">Đang cập nhật gói: chờ cập nhật xong rồi hãy khởi động lại.</AlertBox>

      <div class="form-actions">
        <BaseButton variant="danger" :disabled="upgrading || at > 0" @click="emit('ask', 0)">
          <template #icon><AppIcon name="restore" :size="14" /></template>
          Khởi động lại ngay
        </BaseButton>
        <BaseButton :disabled="upgrading || at > 0" @click="emit('ask', 300)">
          <template #icon><AppIcon name="clock" :size="14" /></template>
          Hẹn giờ…
        </BaseButton>
      </div>
    </div>
  </BaseCard>
</template>

<style scoped>
.rb {
  display: grid;
  gap: 12px;
}
.rb-timer {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  padding: 10px 14px;
  border: 1px solid var(--warn-border);
  border-radius: var(--radius);
  background: var(--warn-soft);
}
.rb-timer > .icon {
  color: var(--warn);
}
.rb-timer-text {
  flex: 1 1 200px;
  min-width: 0;
}
.rb-left {
  font-size: var(--fs-lg);
  font-variant-numeric: tabular-nums;
}
.rb-at {
  margin-left: 4px;
  font-size: var(--fs-sm);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.rb-mono {
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
.rb-text {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
</style>
