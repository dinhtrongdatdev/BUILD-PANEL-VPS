<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import { toast } from '../../state/toast'
import { copyText } from '../../utils/clipboard'

// One value to copy into an application's config: label, the value in a
// monospace box and a copy button. A secret is masked until "Hiện" is pressed
// (the copy button always copies the real value).
const props = defineProps<{ label: string; value: string; secret?: boolean; display?: string }>()

const shown = ref(false)
const id = useId()
const masked = computed(() => '•'.repeat(Math.min(Math.max(props.value.length, 8), 24)))
const text = computed(() => (props.secret && !shown.value ? (props.display ?? masked.value) : props.value))

async function copy(): Promise<void> {
  if (await copyText(props.value)) toast.success(`Đã sao chép ${props.label.toLowerCase()}`)
  else toast.error('Trình duyệt không cho sao chép. Hãy chọn và sao chép thủ công.')
}
</script>

<template>
  <div class="cv">
    <span :id="id" class="cv-label">{{ label }}</span>
    <div class="cv-row">
      <code class="cv-value" :class="{ 'is-masked': secret && !shown }" :aria-labelledby="id">{{ text }}</code>
      <button
        v-if="secret"
        type="button"
        class="icon-btn icon-btn-sm"
        :aria-label="shown ? `Ẩn ${label.toLowerCase()}` : `Hiện ${label.toLowerCase()}`"
        :title="shown ? 'Ẩn' : 'Hiện'"
        :aria-pressed="shown"
        @click="shown = !shown"
      >
        <AppIcon :name="shown ? 'eye-off' : 'eye'" :size="15" />
      </button>
      <button
        type="button"
        class="icon-btn icon-btn-sm"
        :aria-label="`Sao chép ${label.toLowerCase()}`"
        title="Sao chép"
        @click="copy"
      >
        <AppIcon name="copy" :size="15" />
      </button>
    </div>
  </div>
</template>

<style scoped>
.cv {
  display: grid;
  gap: 3px;
  min-width: 0;
}
.cv-label {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.cv-row {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
}
.cv-value {
  flex: 1;
  min-width: 0;
  padding: 5px 9px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--surface-2);
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  color: var(--text);
  overflow-wrap: anywhere;
  user-select: all;
}
.cv-value.is-masked {
  letter-spacing: 0.08em;
  color: var(--text-2);
  user-select: none;
}
</style>
