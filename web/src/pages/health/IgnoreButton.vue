<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../../api'
import type { HealthCheck } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import ContextMenu, { type MenuAt } from '../../components/ui/ContextMenu.vue'
import { toast, toastError } from '../../state/toast'

// "Bỏ qua": known problems leave the counts, the dashboard and the alerts,
// for a while or until they are watched again. Needs 2FA (API layer).
const props = defineProps<{ checks: HealthCheck[] }>()
const emit = defineEmits<{ changed: [] }>()

type Choice = '24' | '168' | '0'

const root = ref<HTMLElement | null>(null)
const at = ref<MenuAt | null>(null)
const busy = ref(false)
const what = computed(() =>
  props.checks.length === 1 ? `${props.checks[0].where}, ${props.checks[0].title}` : `${props.checks.length} mục`,
)

function toggle(): void {
  if (at.value || !root.value) {
    at.value = null
    return
  }
  const r = root.value.getBoundingClientRect()
  at.value = { left: r.left, top: r.top, width: r.width, height: r.height }
}

function close(back: boolean): void {
  at.value = null
  if (back) root.value?.querySelector('button')?.focus()
}

async function pick(id: Choice): Promise<void> {
  close(true)
  busy.value = true
  try {
    await api.healthIgnore(props.checks.map((c) => c.key), true, Number(id))
    toast.success('Đã bỏ qua. Nặng lên hoặc có dấu hiệu mới thì vẫn hiện lại')
    emit('changed')
  } catch (e) {
    toastError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <span ref="root" class="ignore">
    <BaseButton size="sm" :loading="busy" aria-haspopup="menu" :aria-expanded="!!at" @click="toggle">
      <template #icon><AppIcon name="eye-off" :size="13" /></template>
      Bỏ qua{{ checks.length > 1 ? ' tất cả' : '' }}
      <span class="sr-only">: {{ what }}</span>
    </BaseButton>
    <ContextMenu
      :groups="[[
        { id: '24', label: 'Trong 1 ngày' },
        { id: '168', label: 'Trong 7 ngày' },
        { id: '0', label: 'Đến khi tôi bật lại' },
      ] as { id: Choice; label: string }[]]"
      :at="at"
      align="end"
      label="Bỏ qua trong bao lâu"
      :anchor="root"
      :trigger="root"
      @pick="pick"
      @close="close"
    />
  </span>
</template>

<style scoped>
.ignore {
  display: inline-flex;
}
</style>
