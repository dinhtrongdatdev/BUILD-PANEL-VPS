<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import PageHeader from '../components/ui/PageHeader.vue'
import NodeProjectList from './node/NodeProjectList.vue'
import AllProjectList from './projects/AllProjectList.vue'
import GoProjectList from './projects/GoProjectList.vue'
import PythonProjectList from './python/PythonProjectList.vue'

// "Project": every project together ("Tất cả", the default), then the Go,
// Python and Node.js ones, one tab each (?tab=go|python|node), as on the Cơ
// sở dữ liệu page. A project's own page is /projects/<name> (Go)
// or /projects/python/<name>, /projects/node/<name>; the old /python addresses redirect here.
type TabId = 'all' | 'go' | 'python' | 'node'
const TABS: { id: TabId; label: string }[] = [
  { id: 'all', label: 'Tất cả' },
  { id: 'go', label: 'Go' },
  { id: 'python', label: 'Python' },
  { id: 'node', label: 'Node.js & khác' },
]

const route = useRoute()
const router = useRouter()

const tab = computed<TabId>(() => TABS.find((t) => t.id === route.query.tab)?.id ?? 'all')

async function select(id: TabId): Promise<void> {
  if (id === tab.value) return
  // the filters of one tab mean nothing in another
  await router.replace({ query: { tab: id === 'all' ? undefined : id } })
}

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
  await select(TABS[next].id)
  await nextTick()
  tablist.value?.querySelector<HTMLElement>('[aria-selected="true"]')?.focus()
}
</script>

<template>
  <div class="page">
    <PageHeader
      title="Project"
      description="Chạy ứng dụng Go, Python hoặc Node.js như một dịch vụ trên VPS."
    />

    <div ref="tablist" class="tabs" role="tablist" aria-label="Loại project" @keydown="onKeydown">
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
        @click="select(t.id)"
      >
        {{ t.label }}
      </button>
    </div>

    <div :id="`tabpanel-${tab}`" class="tabpanel" role="tabpanel" :aria-labelledby="`tab-${tab}`">
      <PythonProjectList v-if="tab === 'python'" />
      <NodeProjectList v-else-if="tab === 'node'" />
      <GoProjectList v-else-if="tab === 'go'" />
      <AllProjectList v-else />
    </div>
  </div>
</template>
