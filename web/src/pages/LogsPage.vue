<script setup lang="ts">
import { nextTick, ref } from 'vue'
import PageHeader from '../components/ui/PageHeader.vue'
import AuditLog from './logs/AuditLog.vue'
import LoginLog from './logs/LoginLog.vue'
import RequestLog from './logs/RequestLog.vue'
import SystemLog from './logs/SystemLog.vue'

type TabId = 'audit' | 'logins' | 'system' | 'requests'

const TABS: { id: TabId; label: string }[] = [
  { id: 'audit', label: 'Thao tác' },
  { id: 'logins', label: 'Đăng nhập' },
  { id: 'system', label: 'Hệ thống' },
  { id: 'requests', label: 'Request panel' },
]

const tab = ref<TabId>('audit')
const tablist = ref<HTMLElement | null>(null)

// Arrow keys move between tabs (roving tabindex), as in the ARIA tabs pattern.
async function onKeydown(e: KeyboardEvent): Promise<void> {
  const i = TABS.findIndex((t) => t.id === tab.value)
  let next = i
  if (e.key === 'ArrowRight') next = (i + 1) % TABS.length
  else if (e.key === 'ArrowLeft') next = (i - 1 + TABS.length) % TABS.length
  else if (e.key === 'Home') next = 0
  else if (e.key === 'End') next = TABS.length - 1
  else return
  e.preventDefault()
  tab.value = TABS[next].id
  await nextTick()
  tablist.value?.querySelector<HTMLElement>('[aria-selected="true"]')?.focus()
}
</script>

<template>
  <div class="page">
    <PageHeader
      title="Nhật ký"
      description="Thao tác và lần đăng nhập trên panel, nhật ký hệ thống của máy chủ và các request tới panel."
    />

    <div ref="tablist" class="tabs" role="tablist" aria-label="Loại nhật ký" @keydown="onKeydown">
      <button
        v-for="t in TABS"
        :id="`tab-${t.id}`"
        :key="t.id"
        type="button"
        class="tab"
        role="tab"
        :aria-selected="tab === t.id"
        :aria-controls="`tabpanel-${t.id}`"
        :tabindex="tab === t.id ? 0 : -1"
        @click="tab = t.id"
      >
        {{ t.label }}
      </button>
    </div>

    <div :id="`tabpanel-${tab}`" class="tabpanel" role="tabpanel" :aria-labelledby="`tab-${tab}`">
      <KeepAlive>
        <AuditLog v-if="tab === 'audit'" />
        <LoginLog v-else-if="tab === 'logins'" />
        <SystemLog v-else-if="tab === 'system'" />
        <RequestLog v-else />
      </KeepAlive>
    </div>
  </div>
</template>

<style scoped>
/* Four tabs do not fit a phone screen: the row scrolls sideways instead of
   the page. The base line is drawn inside the row (inset shadow), so the
   scroll box does not clip the underline of the selected tab. */
.tabs {
  overflow-x: auto;
  scrollbar-width: none;
  border-bottom: 0;
  box-shadow: inset 0 -1px 0 var(--border);
}
.tabs::-webkit-scrollbar {
  display: none;
}
.tab {
  flex: none;
  margin-bottom: 0;
  white-space: nowrap;
}
/* inside the scroll box an outline drawn outside the tab would be cut off */
.tab:focus-visible {
  outline-offset: -2px;
}
</style>
