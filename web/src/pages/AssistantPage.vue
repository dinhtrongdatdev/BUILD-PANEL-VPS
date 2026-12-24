<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { AIConf, AIUsage } from '../api/types'
import BaseButton from '../components/ui/BaseButton.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import AiSettings from './assistant/AiSettings.vue'
import ChatTab from './assistant/ChatTab.vue'

// "Trợ lý AI": a conversation about this VPS (?chat=<id> opens one from
// before, ?q= fills in a question), and ?tab=settings for the provider, the
// key and the daily limit.

type TabId = 'chat' | 'settings'
const TABS: { id: TabId; label: string }[] = [
  { id: 'chat', label: 'Trò chuyện' },
  { id: 'settings', label: 'Cài đặt AI' },
]
const route = useRoute()
const router = useRouter()
const tab = computed<TabId>(() => (route.query.tab === 'settings' ? 'settings' : 'chat'))
const tablist = ref<HTMLElement | null>(null)

const conf = ref<AIConf | null>(null)
const error = ref('')
async function load(): Promise<void> {
  error.value = ''
  try {
    conf.value = await api.ai()
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  }
}
onMounted(load)

const setUsed = (u: AIUsage): void => {
  if (conf.value) conf.value = { ...conf.value, used: u }
}
function saved(c: AIConf): void {
  const first = c.on && !conf.value?.on
  conf.value = c
  if (first) void select('chat')
}

async function select(id: TabId): Promise<void> {
  if (id !== tab.value) await router.replace({ query: { ...route.query, tab: id === 'chat' ? undefined : id } })
}

async function onTabKeydown(e: KeyboardEvent): Promise<void> {
  if (!['ArrowRight', 'ArrowLeft', 'Home', 'End'].includes(e.key)) return
  e.preventDefault()
  await select(e.key === 'Home' ? 'chat' : e.key === 'End' ? 'settings' : tab.value === 'chat' ? 'settings' : 'chat')
  await nextTick()
  tablist.value?.querySelector<HTMLElement>('[aria-selected="true"]')?.focus()
}
</script>

<template>
  <div class="page">
    <PageHeader title="Trợ lý AI" description="Hỏi về website, project, cơ sở dữ liệu, bảo mật. AI đọc số liệu của VPS, chỉ ra vấn đề và cách xử lý." />
    <div ref="tablist" class="tabs" role="tablist" aria-label="Các phần của Trợ lý AI" @keydown="onTabKeydown">
      <button
        v-for="t in TABS"
        :id="`aitab-${t.id}`"
        :key="t.id"
        type="button"
        class="tab"
        role="tab"
        :aria-selected="tab === t.id"
        :aria-controls="`aipanel-${t.id}`"
        :tabindex="tab === t.id ? 0 : -1"
        @click="select(t.id)"
      >
        {{ t.label }}
      </button>
    </div>
    <div :id="`aipanel-${tab}`" role="tabpanel" :aria-labelledby="`aitab-${tab}`">
      <div v-if="!conf" class="card">
        <EmptyState v-if="error" icon="alert" title="Không tải được trợ lý AI">
          {{ error }}
          <template #actions><BaseButton @click="load">Thử lại</BaseButton></template>
        </EmptyState>
        <div v-else class="card-pad skeleton-stack" aria-hidden="true"><SkeletonBlock width="40%" /><SkeletonBlock height="220px" /></div>
      </div>
      <AiSettings v-else-if="tab === 'settings'" :conf="conf" @saved="saved" />
      <ChatTab v-else :conf="conf" @used="setUsed" @setup="select('settings')" />
    </div>
  </div>
</template>
