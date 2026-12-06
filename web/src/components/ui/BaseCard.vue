<script setup lang="ts">
import { useId } from 'vue'

defineProps<{ title?: string; subtitle?: string; flush?: boolean }>()
const id = useId()
</script>

<template>
  <section class="card" :aria-labelledby="title ? id : undefined">
    <header v-if="title || $slots.actions" class="card-head">
      <div class="card-heading">
        <h2 v-if="title" :id="id" class="card-title">{{ title }}</h2>
        <p v-if="subtitle" class="card-sub">{{ subtitle }}</p>
      </div>
      <div v-if="$slots.actions" class="card-actions"><slot name="actions" /></div>
    </header>
    <div class="card-body" :class="{ 'is-flush': flush }"><slot /></div>
  </section>
</template>
