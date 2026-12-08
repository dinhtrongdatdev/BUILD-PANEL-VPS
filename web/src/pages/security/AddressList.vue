<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import { canonicalPrefix, displayPrefix, parseAddr, parsePrefix, prefixContains, prefixError } from './net'

// A list of addresses / CIDR blocks edited in place: a field to add one, the
// entries as chips with a remove button. Entries are stored the way the
// server spells them ("203.0.113.7/32"); a single address is shown without
// its length. `mark` flags the entries that cover one address (the
// caller's own), in the tone that fits the list.
const model = defineModel<string[]>({ required: true })
const props = defineProps<{
  label: string
  placeholder?: string
  emptyText: string
  disabled?: boolean
  mark?: { ip: string; tone: 'ok' | 'danger'; label: string }
}>()

const text = ref('')
const error = ref('')
const inputId = useId()
const errorId = useId()

const markAddr = computed(() => (props.mark?.ip ? parseAddr(props.mark.ip) : null))

const entries = computed(() =>
  model.value.map((s) => {
    const p = parsePrefix(s)
    return { raw: s, shown: displayPrefix(s), marked: !!(p && markAddr.value && prefixContains(p, markAddr.value)) }
  }),
)

/** Adds an entry; returns false (and says why) when it is not one. */
function add(value: string): boolean {
  const v = value.trim()
  const err = prefixError(v)
  if (err) {
    error.value = err
    return false
  }
  const canon = canonicalPrefix(v)!
  if (model.value.some((s) => canonicalPrefix(s) === canon)) {
    error.value = `${displayPrefix(canon)} đã có trong danh sách.`
    return false
  }
  model.value = [...model.value, canon]
  error.value = ''
  return true
}

function submit(): void {
  if (add(text.value)) text.value = ''
}

function remove(raw: string): void {
  model.value = model.value.filter((s) => s !== raw)
}

defineExpose({ add })
</script>

<template>
  <div class="al">
    <div class="al-add">
      <label class="sr-only" :for="inputId">{{ label }}</label>
      <input
        :id="inputId"
        v-model="text"
        class="input al-input"
        type="text"
        inputmode="text"
        autocomplete="off"
        autocapitalize="none"
        spellcheck="false"
        :placeholder="placeholder ?? 'IP hoặc CIDR: 203.0.113.7, 10.0.0.0/8'"
        :disabled="disabled"
        :aria-invalid="!!error || undefined"
        :aria-describedby="error ? errorId : undefined"
        @input="error = ''"
        @keydown.enter.prevent="submit"
      />
      <BaseButton :disabled="disabled || !text.trim()" @click="submit">
        <template #icon><AppIcon name="plus" :size="14" /></template>
        Thêm
      </BaseButton>
      <slot name="actions" />
    </div>
    <p v-if="error" :id="errorId" class="field-error" role="alert">
      <AppIcon name="alert" :size="14" />
      <span>{{ error }}</span>
    </p>
    <ul v-if="entries.length" class="al-list" :aria-label="label">
      <li v-for="e in entries" :key="e.raw" class="al-item" :class="{ [`is-${mark?.tone}`]: e.marked }">
        <span class="al-addr">{{ e.shown }}</span>
        <span v-if="e.marked" class="al-tag">{{ mark?.label }}</span>
        <button
          type="button"
          class="icon-btn icon-btn-sm"
          :aria-label="`Xóa ${e.shown} khỏi danh sách`"
          title="Xóa"
          :disabled="disabled"
          @click="remove(e.raw)"
        >
          <AppIcon name="close" :size="13" />
        </button>
      </li>
    </ul>
    <p v-else class="al-empty">{{ emptyText }}</p>
  </div>
</template>

<style scoped>
.al {
  display: grid;
  gap: 8px;
  min-width: 0;
}
.al-add {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.al-input {
  flex: 1 1 220px;
  max-width: 360px;
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.al-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.al-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  padding: 2px 2px 2px 10px;
  border: 1px solid var(--border);
  border-radius: 999px;
  background: var(--surface-2);
}
.al-addr {
  min-width: 0;
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
.al-tag {
  font-size: var(--fs-xs);
  font-weight: 600;
}
.al-item.is-ok {
  border-color: var(--ok-border);
  background: var(--ok-soft);
}
.al-item.is-ok .al-tag {
  color: var(--ok);
}
.al-item.is-danger {
  border-color: var(--danger-border);
  background: var(--danger-soft);
}
.al-item.is-danger .al-tag {
  color: var(--danger);
}
.al-empty {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
</style>
