<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../../api'
import type { ServiceAction } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import type { IconName } from '../../components/ui/icons'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'

// Start / Stop / Restart for a service (MariaDB, Redis, …). Stopping asks
// first: every application that uses the service loses its connection.
// `disabled`: a job (upgrade, uninstall) is working on the service.
// `compact` (a row of the Ứng dụng list) leaves out what cannot be done now.
const props = defineProps<{ name: string; title: string; running: boolean; disabled?: boolean; compact?: boolean }>()
const emit = defineEmits<{ done: [] }>()

const ACTIONS: { id: ServiceAction; label: string; icon: IconName; done: string }[] = [
  { id: 'start', label: 'Khởi động', icon: 'play', done: 'Đã khởi động' },
  { id: 'stop', label: 'Dừng', icon: 'stop', done: 'Đã dừng' },
  { id: 'restart', label: 'Khởi động lại', icon: 'restart', done: 'Đã khởi động lại' },
]

const busy = ref<ServiceAction | ''>('')

const can = (a: ServiceAction): boolean => (a === 'start' ? !props.running : props.running || a === 'restart')
const shown = computed(() => (props.compact ? ACTIONS.filter((a) => (a.id === 'start') !== props.running) : ACTIONS))

async function run(a: (typeof ACTIONS)[number]): Promise<void> {
  if (busy.value || props.disabled || !can(a.id)) return
  if (a.id !== 'start') {
    const ok = await confirmDialog({
      title: `${a.label} ${props.title}?`,
      message:
        a.id === 'stop'
          ? `Các ứng dụng đang dùng ${props.title} sẽ mất kết nối cho tới khi bạn khởi động lại.`
          : `Các kết nối đang mở tới ${props.title} sẽ bị ngắt trong vài giây.`,
      confirmText: a.label,
      danger: a.id === 'stop',
    })
    if (!ok) return
  }
  busy.value = a.id
  try {
    await api.serviceAction(props.name, a.id)
    toast.success(`${a.done} ${props.title}`)
  } catch (e) {
    toastError(e)
  } finally {
    busy.value = ''
    emit('done')
  }
}
</script>

<template>
  <div class="svc-actions" role="group" :aria-label="`Điều khiển ${title}`">
    <BaseButton
      v-for="a in shown"
      :key="a.id"
      size="sm"
      :aria-label="`${a.label} ${title}`"
      :loading="busy === a.id"
      :disabled="disabled || !can(a.id) || (!!busy && busy !== a.id)"
      @click="run(a)"
    >
      <template #icon><AppIcon :name="a.icon" :size="14" /></template>
      {{ a.label }}
    </BaseButton>
  </div>
</template>

<style scoped>
.svc-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
</style>
