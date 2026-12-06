<script setup lang="ts">
import { computed, useId } from 'vue'
import AppIcon from './AppIcon.vue'

const props = defineProps<{ label: string; error?: string; hint?: string }>()

const id = useId()
const errorId = `${id}-error`
const hintId = `${id}-hint`
const describedby = computed(
  () => [props.hint ? hintId : '', props.error ? errorId : ''].filter(Boolean).join(' ') || undefined,
)
</script>

<!--
  Usage: the control goes in the default slot and binds the ids it is handed:
  <FormField v-slot="f" label="…" :error="…">
    <input :id="f.id" class="input" :aria-invalid="f.invalid || undefined" :aria-describedby="f.describedby" />
  </FormField>
-->
<template>
  <div class="field" :class="{ 'has-error': !!error }">
    <label class="field-label" :for="id">{{ label }}</label>
    <slot :id="id" :describedby="describedby" :invalid="!!error" />
    <p v-if="hint" :id="hintId" class="field-hint">{{ hint }}</p>
    <p v-if="error" :id="errorId" class="field-error" role="alert">
      <AppIcon name="alert" :size="14" />
      <span>{{ error }}</span>
    </p>
  </div>
</template>
