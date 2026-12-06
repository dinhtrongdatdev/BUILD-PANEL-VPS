<script setup lang="ts">
import { onMounted, ref } from 'vue'

// Single field for a 6-digit TOTP code: numeric keypad on phones, OS one-time
// code autofill, non-digits stripped (so "123 456" pastes fine), and a
// `complete` event as soon as six digits are in.
const model = defineModel<string>({ required: true })
const props = defineProps<{
  id?: string
  disabled?: boolean
  invalid?: boolean
  describedby?: string
  autofocus?: boolean
}>()
const emit = defineEmits<{ complete: [code: string] }>()

const el = ref<HTMLInputElement | null>(null)

function onInput(e: Event): void {
  const input = e.target as HTMLInputElement
  const digits = input.value.replace(/\D/g, '').slice(0, 6)
  if (input.value !== digits) input.value = digits
  model.value = digits
  if (digits.length === 6) emit('complete', digits)
}

onMounted(() => {
  if (props.autofocus) el.value?.focus()
})

defineExpose({ focus: () => el.value?.focus() })
</script>

<template>
  <input
    :id="id"
    ref="el"
    class="input otp-input"
    type="text"
    inputmode="numeric"
    autocomplete="one-time-code"
    pattern="[0-9]*"
    spellcheck="false"
    placeholder="000000"
    :value="model"
    :disabled="disabled"
    :aria-invalid="invalid || undefined"
    :aria-describedby="describedby"
    :data-autofocus="autofocus ? '' : undefined"
    @input="onInput"
  />
</template>
