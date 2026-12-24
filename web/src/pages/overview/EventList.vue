<script setup lang="ts">
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import { useNow } from '../../composables/useNow'
import { dateTime, timeAgo } from '../../utils/format'
import type { EventView } from './events'

// "Vừa xảy ra": what was done on the panel and what broke or came back, newest
// first. The same moments are the upright lines of the chart beside it.
withDefaults(defineProps<{ events: EventView[]; range: string; title?: string; none?: string }>(), { title: 'Vừa xảy ra', none: '' })
const now = useNow(30_000)
</script>

<template>
  <BaseCard :title="title" flush>
    <template #actions>
      <RouterLink class="all" :to="{ name: 'logs' }">Xem nhật ký</RouterLink>
    </template>
    <ul v-if="events.length" class="events" tabindex="0" aria-label="Việc vừa xảy ra, mới nhất ở trên">
      <li v-for="e in events" :key="e.id">
        <RouterLink class="event" :to="e.to">
          <span class="mark" :class="`is-${e.tone}`" aria-hidden="true"><AppIcon :name="e.icon" :size="14" /></span>
          <span class="text">
            <span class="title">{{ e.title }}</span>
            <span v-if="e.target || e.sub" class="sub">{{ [e.target, e.sub].filter(Boolean).join(' · ') }}</span>
          </span>
          <time class="when" :datetime="new Date(e.t * 1000).toISOString()" :title="dateTime(e.t)">{{ timeAgo(Math.min(e.t, now), now) }}</time>
        </RouterLink>
      </li>
    </ul>
    <p v-else class="none">{{ none || `Không có thao tác hay sự cố nào trong ${range} qua.` }}</p>
  </BaseCard>
</template>

<style scoped>
.all {
  font-size: var(--fs-sm);
}
.events {
  max-height: 264px;
  margin: 0;
  padding: 0 0 6px;
  overflow-y: auto;
  list-style: none;
}
.event {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 8px 16px;
  color: var(--text);
  text-decoration: none;
}
.event:hover {
  background: var(--surface-2);
}
.event:focus-visible {
  outline-offset: -2px;
}
.mark {
  flex: none;
  display: grid;
  place-items: center;
  width: 26px;
  height: 26px;
  border-radius: 50%;
  background: var(--surface-3);
  color: var(--text-2);
}
.mark.is-ok {
  background: var(--ok-soft);
  color: var(--ok);
}
.mark.is-warn {
  background: var(--warn-soft);
  color: var(--warn);
}
.mark.is-danger {
  background: var(--danger-soft);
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
.sub {
  overflow: hidden;
  font-size: var(--fs-xs);
  color: var(--text-2);
  text-overflow: ellipsis;
  white-space: nowrap;
}
.when {
  flex: none;
  font-size: var(--fs-xs);
  color: var(--text-2);
  white-space: nowrap;
}
.none {
  padding: 16px;
  color: var(--text-2);
}
</style>
