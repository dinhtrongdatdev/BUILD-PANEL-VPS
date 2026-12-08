<script setup lang="ts">
import { ref } from 'vue'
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
// `compact` renders icon-only buttons (a row of the Ứng dụng list).
const props = defineProps<{ name: string; title: string; running: boolean; disabled?: boolean; compact?: boolean }>()
const emit = defineEmits<{ done: [] }>()

const ACTIONS: { id: ServiceAction; label: string; icon: IconName; done: string }[] = [
  { id: 'start', label: 'Khởi động', icon: 'play', done: 'Đã khởi động' },
  { id: 'stop', label: 'Dừng', icon: 'stop', done: 'Đã dừng' },
  { id: 'restart', label: 'Khởi động lại', icon: 'refresh', done: 'Đã khởi động lại' },
]

const busy = ref<ServiceAction | ''>('')

const can = (a: ServiceAction): boolean => (a === 'start' ? !props.running : props.running || a === 'restart')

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
  <div class="svc-actions" :class="{ 'is-compact': compact }" role="group" :aria-label="`Điều khiển ${title}`">
    <template v-for="a in ACTIONS" :key="a.id">
      <button
        v-if="compact"
        type="button"
        class="icon-btn act"
        :title="a.label"
        :aria-label="`${a.label} ${title}`"
        :aria-busy="busy === a.id || undefined"
        :disabled="disabled || !can(a.id) || (!!busy && busy !== a.id)"
        @click="run(a)"
      >
        <span v-if="busy === a.id" class="spinner" aria-hidden="true" />
        <AppIcon v-else :name="a.icon" />
      </button>
      <BaseButton
        v-else
        size="sm"
        :loading="busy === a.id"
        :disabled="disabled || !can(a.id) || (!!busy && busy !== a.id)"
        @click="run(a)"
      >
        <template #icon><AppIcon :name="a.icon" :size="14" /></template>
        {{ a.label }}
      </BaseButton>
    </template>
  </div>
</template>

<style scoped>
.svc-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.svc-actions.is-compact {
  flex-wrap: nowrap;
  gap: 4px;
}
/* the same icon buttons as a row of the Go Project list */
.act {
  width: 30px;
  height: 30px;
  border: 1px solid var(--border-strong);
  background: var(--surface);
  color: var(--text);
}
.act:hover:not(:disabled) {
  background: var(--surface-3);
}
.act:disabled {
  border-color: var(--border);
}
</style>
