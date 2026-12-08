<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../../api'
import { toast, toastError } from '../../state/toast'

// "Tự chạy khi khởi động máy": systemctl enable / disable for a service. The
// switch shows the requested state while the request runs; the caller gets
// the new state (`changed`) and puts it into its copy of the service.
// `compact` (a row of the Ứng dụng list): the switch alone, its text kept
// for screen readers and as the tooltip.
const props = defineProps<{ name: string; title: string; enabled: boolean; disabled?: boolean; compact?: boolean }>()
const emit = defineEmits<{ changed: [enabled: boolean] }>()

const pending = ref<boolean | null>(null)
const checked = computed(() => pending.value ?? props.enabled)
const hint = computed(() =>
  checked.value
    ? `${props.title} tự khởi động mỗi khi VPS khởi động lại.`
    : `Sau khi VPS khởi động lại, ${props.title} phải được bật bằng tay.`,
)

async function toggle(e: Event): Promise<void> {
  const want = (e.target as HTMLInputElement).checked
  if (pending.value !== null) return
  pending.value = want
  try {
    await api.serviceAction(props.name, want ? 'enable' : 'disable')
    emit('changed', want)
    toast.success(
      want ? `${props.title} sẽ tự chạy khi máy khởi động` : `${props.title} sẽ không tự chạy khi máy khởi động`,
    )
  } catch (err) {
    toastError(err)
  } finally {
    pending.value = null
  }
}
</script>

<template>
  <label class="switch" :title="compact ? hint : undefined">
    <input
      type="checkbox"
      role="switch"
      :checked="checked"
      :disabled="disabled || pending !== null"
      :aria-busy="pending !== null || undefined"
      @change="toggle"
    />
    <span class="switch-track" aria-hidden="true"><span class="switch-thumb" /></span>
    <span class="switch-text" :class="{ 'sr-only': compact }">
      <span class="switch-label">Tự chạy khi khởi động máy</span>
      <span class="switch-hint">{{ hint }}</span>
    </span>
  </label>
</template>
