<script setup lang="ts">
const props = withDefaults(
  defineProps<{
    variant?: 'primary' | 'secondary' | 'danger' | 'ghost'
    size?: 'sm' | 'md'
    type?: 'button' | 'submit'
    loading?: boolean
    disabled?: boolean
    block?: boolean
  }>(),
  { variant: 'secondary', size: 'md', type: 'button' },
)

// While loading the button stays focusable (aria-disabled, not disabled) so
// keyboard focus is not thrown back to <body>; clicks are swallowed instead.
function guard(e: MouseEvent): void {
  if (props.loading) {
    e.preventDefault()
    e.stopImmediatePropagation()
  }
}
</script>

<template>
  <button
    class="btn"
    :class="[`btn-${variant}`, `btn-${size}`, { 'btn-block': block, 'is-loading': loading }]"
    :type="type"
    :disabled="disabled"
    :aria-disabled="loading || undefined"
    :aria-busy="loading || undefined"
    @click="guard"
  >
    <span v-if="loading" class="spinner" aria-hidden="true" />
    <slot v-else name="icon" />
    <span class="btn-label"><slot /></span>
  </button>
</template>
