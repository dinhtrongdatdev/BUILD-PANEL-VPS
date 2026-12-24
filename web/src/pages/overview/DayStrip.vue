<script setup lang="ts">
import { computed } from 'vue'
import { num, shortDate } from '../../utils/format'

// How a website or project was doing on each of the last 30 days, today at
// the right. A bad day is a shorter bar as well as another colour; a day it
// was not watched is only a stub.
const props = defineProps<{ days: number[]; up: number }>()

const bars = computed(() => {
  const today = Date.now() / 1000
  return props.days.map((v, i) => {
    const day = shortDate(today - (props.days.length - 1 - i) * 86400)
    const tone = v < 0 ? 'none' : v >= 99.9 ? 'ok' : v >= 95 ? 'warn' : 'danger'
    return { tone, title: v < 0 ? `${day}: chưa theo dõi` : `${day}: hoạt động ${num(v, 2)}% thời gian` }
  })
})
const label = computed(() => (props.up < 0 ? 'Chưa theo dõi' : `Hoạt động ${num(props.up, 2)}% trong 30 ngày qua`))
</script>

<template>
  <span class="strip" role="img" :aria-label="label">
    <span v-for="(b, i) in bars" :key="i" class="day" :class="`is-${b.tone}`" :title="b.title" />
  </span>
</template>

<style scoped>
.strip {
  display: inline-flex;
  align-items: flex-end;
  gap: 1px;
  height: 20px;
}
.day {
  width: 4px;
  height: 4px;
  border-radius: 1px;
  background: var(--border-strong);
}
.is-ok {
  height: 20px;
  background: var(--ok-solid);
}
.is-warn {
  height: 14px;
  background: var(--meter-warn);
}
.is-danger {
  height: 9px;
  background: var(--danger-solid);
}
</style>
