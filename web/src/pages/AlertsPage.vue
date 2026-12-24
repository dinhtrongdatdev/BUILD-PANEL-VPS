<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import BaseButton from '../components/ui/BaseButton.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import QuietTab from './alerts/QuietTab.vue'
import ReportsTab from './alerts/ReportsTab.vue'
import RulesTab from './alerts/RulesTab.vue'
import { usePlan } from './alerts/plan'
import AlertSettings from './settings/AlertSettings.vue'

// "Cảnh báo" (/alerts, also /settings?tab=alerts from before): where problems
// are sent, then ?tab=rules (the administrator's own thresholds), quiet
// (quiet hours, maintenance) and reports. ?add=site:<name> opens the dialog
// of the tab for that website or project.

type TabId = 'send' | 'rules' | 'quiet' | 'reports'
const TABS: { id: TabId; label: string }[] = [
  { id: 'send', label: 'Nơi nhận' },
  { id: 'rules', label: 'Ngưỡng riêng' },
  { id: 'quiet', label: 'Giờ yên lặng và bảo trì' },
  { id: 'reports', label: 'Báo cáo' },
]
const route = useRoute()
const router = useRouter()
const tab = computed<TabId>(() => TABS.find((t) => t.id === route.query.tab)?.id ?? 'send')
const add = computed(() => (typeof route.query.add === 'string' && /^(site|project):/.test(route.query.add) ? route.query.add : ''))
const tablist = ref<HTMLElement | null>(null)

const p = usePlan()
const { plan, error } = p
onMounted(p.load)

async function select(id: TabId): Promise<void> {
  if (id === tab.value) return
  await router.replace({ query: { tab: id === 'send' ? undefined : id } })
  // the channels may just have been switched on
  void p.load()
}
const added = (): void => void router.replace({ query: { tab: route.query.tab } })

// Arrow keys move between tabs (roving tabindex), as in the ARIA tabs pattern.
async function onTabKeydown(e: KeyboardEvent): Promise<void> {
  const i = TABS.findIndex((t) => t.id === tab.value)
  const next = { ArrowRight: i + 1, ArrowLeft: i - 1 + TABS.length, Home: 0, End: TABS.length - 1 }[e.key]
  if (next === undefined) return
  e.preventDefault()
  await select(TABS[next % TABS.length].id)
  await nextTick()
  tablist.value?.querySelector<HTMLElement>('[aria-selected="true"]')?.focus()
}
</script>

<template>
  <div class="page">
    <PageHeader title="Cảnh báo" description="Khi có sự cố, panel nhắn cho bạn qua Telegram hoặc email. Chọn nơi nhận, ngưỡng, giờ yên lặng và báo cáo ở đây." />
    <div ref="tablist" class="tabs" role="tablist" aria-label="Các phần của Cảnh báo" @keydown="onTabKeydown">
      <button
        v-for="t in TABS"
        :id="`alerttab-${t.id}`"
        :key="t.id"
        type="button"
        class="tab"
        role="tab"
        :aria-selected="tab === t.id"
        :aria-controls="`alertpanel-${t.id}`"
        :tabindex="tab === t.id ? 0 : -1"
        @click="select(t.id)"
      >
        {{ t.label }}
      </button>
    </div>
    <div :id="`alertpanel-${tab}`" role="tabpanel" :aria-labelledby="`alerttab-${tab}`">
      <AlertSettings v-if="tab === 'send'" />
      <div v-else-if="!plan" class="card">
        <EmptyState v-if="error" icon="alert" title="Không tải được cài đặt">
          {{ error }}
          <template #actions><BaseButton @click="p.load">Thử lại</BaseButton></template>
        </EmptyState>
        <div v-else class="card-pad skeleton-stack" aria-hidden="true"><SkeletonBlock width="40%" /><SkeletonBlock height="120px" /></div>
      </div>
      <RulesTab v-else-if="tab === 'rules'" :p="p" :add="add" @added="added" />
      <QuietTab v-else-if="tab === 'quiet'" :p="p" :add="add" @added="added" />
      <ReportsTab v-else :p="p" />
    </div>
  </div>
</template>
