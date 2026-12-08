<script setup lang="ts">
import { computed } from 'vue'
import type { Site } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import { certState, isSslRunning } from './shared'

// A site's certificate in one badge ("Let's Encrypt · YR1", "Tải lên",
// "Chưa có"), coloured by the days left, with the expiry date under it.
const props = withDefaults(defineProps<{ site: Site; now: number; detail?: boolean }>(), { detail: true })

const running = computed(() => isSslRunning(props.site))
const st = computed(() => certState(props.site.cert, props.now))

const sub = computed(() => {
  const s = st.value
  if (s.has) return `hết hạn ${s.expires} · ${s.left}`
  if (props.site.cert.last_error) return 'lần xin gần nhất thất bại'
  return ''
})
</script>

<template>
  <span class="ssl">
    <BaseBadge v-if="running" tone="accent">
      <span class="spinner ssl-spin" aria-hidden="true" />
      Đang xin chứng chỉ…
    </BaseBadge>
    <BaseBadge v-else :tone="st.tone">
      <AppIcon :name="st.has ? 'lock' : 'globe'" :size="12" />
      {{ st.label }}
    </BaseBadge>
    <span v-if="detail && sub" class="ssl-sub" :class="st.has ? `is-${st.tone}` : 'is-danger'">{{ sub }}</span>
    <span v-if="detail && st.test" class="ssl-sub is-warn">chứng chỉ thử (trình duyệt không tin)</span>
  </span>
</template>

<style scoped>
.ssl {
  display: inline-grid;
  justify-items: start;
  gap: 3px;
  min-width: 0;
}
.ssl-spin {
  width: 10px;
  height: 10px;
  border-width: 1.5px;
}
.ssl-sub {
  font-size: var(--fs-xs);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.ssl-sub.is-warn {
  color: var(--warn);
}
.ssl-sub.is-danger {
  color: var(--danger);
}
</style>
