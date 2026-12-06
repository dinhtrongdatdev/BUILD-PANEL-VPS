<script setup lang="ts">
import { ref } from 'vue'
import { api } from '../../api'
import type { ProjectAction, ProjectStatus } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import type { IconName } from '../../components/ui/icons'
import { toast, toastError } from '../../state/toast'

// Start / Stop / Restart for one project. `compact` renders icon-only buttons
// (a row of the list); otherwise labelled buttons (the detail header).
const props = defineProps<{ name: string; state: string; compact?: boolean }>()
const emit = defineEmits<{ done: [status: ProjectStatus] }>()

const ACTIONS: { id: ProjectAction; label: string; icon: IconName; done: string }[] = [
  { id: 'start', label: 'Chạy', icon: 'play', done: 'Đã khởi chạy' },
  { id: 'stop', label: 'Dừng', icon: 'stop', done: 'Đã dừng' },
  { id: 'restart', label: 'Khởi động lại', icon: 'refresh', done: 'Đã khởi động lại' },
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

function hint(label: string): string {
  return props.state === 'no_binary' ? `${label} (chưa có bản nào, hãy tải binary hoặc gói lên trước)` : label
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
    toastError(e)
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <div class="actions" :class="{ 'is-compact': compact }" role="group" :aria-label="`Điều khiển ${name}`">
    <template v-for="a in ACTIONS" :key="a.id">
      <button
        v-if="compact"
        type="button"
        class="icon-btn act"
        :title="hint(a.label)"
        :aria-label="`${a.label} ${name}`"
        :aria-busy="busy === a.id || undefined"
        :disabled="!can(a.id) || (!!busy && busy !== a.id)"
        @click="run(a)"
      >
        <span v-if="busy === a.id" class="spinner" aria-hidden="true" />
        <AppIcon v-else :name="a.icon" />
      </button>
      <BaseButton
        v-else
        :title="state === 'no_binary' ? hint(a.label) : undefined"
        :loading="busy === a.id"
        :disabled="!can(a.id) || (!!busy && busy !== a.id)"
        @click="run(a)"
      >
        <template #icon><AppIcon :name="a.icon" :size="14" /></template>
        {{ a.label }}
      </BaseButton>
    </template>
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
