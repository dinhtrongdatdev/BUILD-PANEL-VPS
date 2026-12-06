<script setup lang="ts">
import { nextTick, ref } from 'vue'
import PageHeader from '../components/ui/PageHeader.vue'
import AuditLog from './logs/AuditLog.vue'
import LoginLog from './logs/LoginLog.vue'

type TabId = 'audit' | 'logins'

const TABS: { id: TabId; label: string }[] = [
  { id: 'audit', label: 'Thao tác' },
  { id: 'logins', label: 'Đăng nhập' },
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
    <PageHeader title="Nhật ký" description="Mọi thao tác trên panel và mọi lần đăng nhập đều được ghi lại." />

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
        <LoginLog v-else />
      </KeepAlive>
    </div>
  </div>
</template>
