<script setup lang="ts">
import type { Incident } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import { useNow } from '../../composables/useNow'
import { dateTime } from '../../utils/format'
import { lasted, levelMeta } from '../health/levels'

// The incidents of one website or project, newest first.
defineProps<{ items: Incident[] }>()
const now = useNow(30_000)
</script>

<template>
  <BaseCard title="Sự cố trong 30 ngày" flush>
    <template #actions>
      <RouterLink class="all" :to="{ name: 'health-incidents' }">Xem tất cả</RouterLink>
    </template>
    <ul v-if="items.length" class="list">
      <li v-for="i in items" :key="i.id">
        <RouterLink class="line" :to="{ name: 'incident', params: { id: i.id } }">
          <AppIcon :name="levelMeta(i.level).icon" :size="16" :class="`is-${levelMeta(i.level).tone}`" />
          <span class="sr-only">{{ levelMeta(i.level).label }}:</span>
          <span class="text">
            <span class="title">{{ i.title }}</span>
            <span class="sub">{{ dateTime(i.started) }}</span>
          </span>
          <span class="when">{{ i.ended ? lasted(i.started, i.ended) : `Chưa hết, ${lasted(i.started, Math.max(now, i.started))}` }}</span>
        </RouterLink>
      </li>
    </ul>
    <p v-else class="none">Không có sự cố nào trong 30 ngày qua.</p>
  </BaseCard>
</template>

<style scoped>
.all {
  font-size: var(--fs-sm);
}
.list {
  max-height: 264px;
  margin: 0;
  padding: 0 0 6px;
  overflow-y: auto;
  list-style: none;
}
.line {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 8px 16px;
  color: var(--text);
  text-decoration: none;
}
.line:hover {
  background: var(--surface-2);
}
.line:focus-visible {
  outline-offset: -2px;
}
.line .icon {
  flex: none;
  margin-top: 1px;
}
.is-warn {
  color: var(--warn);
}
.is-danger {
  color: var(--danger);
}
.text {
  flex: 1 1 auto;
  display: grid;
  min-width: 0;
  line-height: 1.35;
}
.title {
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
.sub,
.when {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.when {
  flex: none;
  max-width: 45%;
  text-align: right;
}
.none {
  padding: 16px;
  color: var(--text-2);
}
</style>
