<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../../api'
import type { ProjectAction, ProjectStatus } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import type { IconName } from '../../components/ui/icons'
import { ApiError } from '../../api/http'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'

// Start / Stop / Restart for one project. `compact` (a row of the list) makes
// them small and leaves out what cannot be done now.
const props = defineProps<{ name: string; state: string; compact?: boolean }>()
const emit = defineEmits<{ done: [status: ProjectStatus] }>()

const ACTIONS: { id: ProjectAction; label: string; icon: IconName; done: string }[] = [
  { id: 'start', label: 'Khởi động', icon: 'play', done: 'Đã khởi động' },
  { id: 'stop', label: 'Dừng', icon: 'stop', done: 'Đã dừng' },
  { id: 'restart', label: 'Khởi động lại', icon: 'restart', done: 'Đã khởi động lại' },
]

const busy = ref<ProjectAction | ''>('')

function can(action: ProjectAction): boolean {
  switch (props.state) {
    case 'no_binary':
      return false
    case 'stopped':
      return action === 'start'
    case 'running':
    case 'starting':
      return action !== 'start'
    default:
      // failed (start it again, or stop a restart loop), or a state this build does not know
      return true
  }
}

const shown = computed(() => (props.compact && props.state !== 'no_binary' ? ACTIONS.filter((a) => can(a.id)) : ACTIONS.filter((a) => !props.compact || a.id === 'start')))

function hint(label: string): string {
  return props.state === 'no_binary' ? `${label} (chưa có file chạy hợp lệ)` : label
}

async function run(action: (typeof ACTIONS)[number]): Promise<void> {
  if (busy.value || !can(action.id)) return
  busy.value = action.id
  try {
    const status = await api.projectAction(props.name, action.id)
    emit('done', status)
    if (action.id !== 'stop' && status.state === 'failed') {
      const why = status.last_exit ? ` (${status.last_exit})` : ''
      toast.error(`${props.name} không khởi động được${why}. Xem nhật ký để biết lý do.`)
    } else {
      toast.success(`${action.done} ${props.name}`)
    }
  } catch (e) {
    if (e instanceof ApiError && e.code === 'port_busy') {
      await offerFreePort(e.message)
    } else {
      toastError(e)
    }
  } finally {
    busy.value = ''
  }
}

// Another program holds the project's port: say what it is and offer to
// stop it (the server never stops a system service).
async function offerFreePort(message: string): Promise<void> {
  const ok = await confirmDialog({
    title: 'Port của project đang bị chiếm',
    message: `${message}

Giải phóng port sẽ dừng chương trình đó rồi khởi động ${props.name}.`,
    confirmText: 'Giải phóng port',
    danger: true,
  })
  if (!ok) return
  try {
    const status = await api.projectFreePort(props.name)
    emit('done', status)
    toast.success(`Đã giải phóng port và khởi động ${props.name}`)
  } catch (e) {
    toastError(e)
  }
}
</script>

<template>
  <div class="actions" :class="{ 'is-compact': compact }" role="group" :aria-label="`Điều khiển ${name}`">
    <BaseButton
      v-for="a in shown"
      :key="a.id"
      :size="compact ? 'sm' : 'md'"
      :title="state === 'no_binary' ? hint(a.label) : undefined"
      :aria-label="`${a.label} ${name}`"
      :loading="busy === a.id"
      :disabled="!can(a.id) || (!!busy && busy !== a.id)"
      @click="run(a)"
    >
      <template #icon><AppIcon :name="a.icon" :size="14" /></template>
      {{ a.label }}
    </BaseButton>
  </div>
</template>

<style scoped>
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.actions.is-compact {
  flex-wrap: nowrap;
  gap: 4px;
}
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
