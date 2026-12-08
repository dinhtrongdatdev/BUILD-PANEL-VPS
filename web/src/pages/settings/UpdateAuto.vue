<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { api } from '../../api'
import type { UpdateSettings, UpdateStatus } from '../../api/types'
import { toast, toastError } from '../../state/toast'
import { hourLabel } from './update'

// "Tự động cập nhật": on/off and the hour, each saved as soon as it changes
// (the server asks for the 2FA code first when needed). While a save runs the
// controls show the requested value; a failed or cancelled one snaps back.
const props = defineProps<{ settings: UpdateSettings; disabled?: boolean }>()
const emit = defineEmits<{ saved: [status: UpdateStatus] }>()

const HOURS = Array.from({ length: 24 }, (_, h) => h)

const pending = ref<UpdateSettings | null>(null)
const view = computed(() => pending.value ?? props.settings)
const hourId = useId()
const hintId = useId()

async function save(next: UpdateSettings): Promise<void> {
  if (pending.value) return
  pending.value = next
  try {
    emit('saved', await api.updateSettings(next))
    if (!next.auto) toast.success('Đã tắt tự động cập nhật')
    else toast.success(`Panel sẽ tự cập nhật lúc ${hourLabel(next.hour)} (giờ máy chủ) khi có bản mới`)
  } catch (e) {
    toastError(e)
  } finally {
    pending.value = null
  }
}

function onToggle(e: Event): void {
  void save({ auto: (e.target as HTMLInputElement).checked, hour: view.value.hour })
}

function onHour(e: Event): void {
  void save({ auto: view.value.auto, hour: Number((e.target as HTMLSelectElement).value) })
}
</script>

<template>
  <div class="auto">
    <label class="switch">
      <input
        type="checkbox"
        role="switch"
        :checked="view.auto"
        :disabled="disabled || !!pending"
        :aria-busy="!!pending || undefined"
        :aria-describedby="hintId"
        @change="onToggle"
      />
      <span class="switch-track" aria-hidden="true"><span class="switch-thumb" /></span>
      <span class="switch-text">
        <span class="switch-label">Tự động cập nhật</span>
        <span :id="hintId" class="switch-hint">
          Mỗi ngày một lần, vào giờ đã chọn, panel tự cài bản phát hành mới nếu có; bản nào đã cài lỗi một lần sẽ không
          được tự cài lại.
        </span>
      </span>
    </label>
    <div class="field auto-hour">
      <label class="field-label" :for="hourId">Giờ cập nhật</label>
      <select
        :id="hourId"
        class="input"
        :value="view.hour"
        :disabled="disabled || !!pending || !view.auto"
        @change="onHour"
      >
        <option v-for="h in HOURS" :key="h" :value="h">{{ hourLabel(h) }} (giờ máy chủ)</option>
      </select>
    </div>
  </div>
</template>

<style scoped>
.auto {
  display: grid;
  gap: 12px;
}
.auto-hour {
  max-width: 240px;
  padding-left: 46px;
}
@container page (max-width: 480px) {
  .auto-hour {
    max-width: none;
    padding-left: 0;
  }
}
</style>
