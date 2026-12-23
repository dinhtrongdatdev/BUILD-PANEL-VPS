<script setup lang="ts">
import { ref } from 'vue'
import { api } from '../../api'
import type { HealthCheck } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import { toastError } from '../../state/toast'
import { dateTime } from '../../utils/format'
import { levelMeta } from './levels'

// Problems the administrator chose to ignore, folded away; "Theo dõi lại"
// brings one back.
defineProps<{ checks: HealthCheck[] }>()
const emit = defineEmits<{ changed: [] }>()

const busy = ref('')

async function watchAgain(keys: string[], id: string): Promise<void> {
  if (busy.value) return
  busy.value = id
  try {
    await api.healthIgnore(keys, false)
    emit('changed')
  } catch (e) {
    toastError(e)
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <details class="card ignored">
    <summary>
      <AppIcon name="eye-off" :size="15" />
      Đang bỏ qua {{ checks.length }} mục
      <span class="muted">không tính vào cảnh báo, không gửi tin</span>
    </summary>
    <ul>
      <li v-for="c in checks" :key="c.key">
        <span class="text">
          <strong>{{ c.where }}</strong> · {{ c.title }}
          <span class="muted">({{ levelMeta(c.level).label.toLowerCase() }})</span>
          <span class="muted until">{{ c.ignored_until ? `đến ${dateTime(c.ignored_until)}` : 'đến khi bật lại' }}</span>
        </span>
        <BaseButton size="sm" :loading="busy === c.key" :disabled="!!busy && busy !== c.key" @click="watchAgain([c.key], c.key)">
          Theo dõi lại
          <span class="sr-only">: {{ c.where }}, {{ c.title }}</span>
        </BaseButton>
      </li>
    </ul>
    <p v-if="checks.length > 1" class="all">
      <BaseButton size="sm" variant="ghost" :loading="busy === '*'" @click="watchAgain(checks.map((c) => c.key), '*')">
        Theo dõi lại tất cả
      </BaseButton>
    </p>
  </details>
</template>

<style scoped>
summary {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 8px;
  padding: 11px 16px;
  font-weight: 600;
  cursor: pointer;
}
summary .icon {
  color: var(--text-3);
}
ul {
  margin: 0;
  padding: 0;
  list-style: none;
}
li {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 8px 16px;
  border-top: 1px solid var(--border);
}
.text {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}
.until {
  display: block;
}
.muted {
  color: var(--text-2);
  font-size: var(--fs-sm);
  font-weight: 400;
}
.all {
  margin: 0;
  padding: 8px 16px;
  border-top: 1px solid var(--border);
  text-align: right;
}
</style>
