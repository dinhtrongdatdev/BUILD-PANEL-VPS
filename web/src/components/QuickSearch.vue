<script setup lang="ts">
import { computed, nextTick, ref, shallowRef, watch } from 'vue'
import { useRouter, type RouteLocationRaw } from 'vue-router'
import { api } from '../api'
import { navItems } from '../nav'
import { found } from '../utils/search'
import AppIcon from './ui/AppIcon.vue'
import BaseModal from './ui/BaseModal.vue'
import type { IconName } from './ui/icons'

// "Tìm nhanh" (Ctrl+K): a page, a website by any of its domains, a project or
// something to do, by a few letters with or without the accents. Arrow keys
// choose, Enter opens. The websites and projects are read when it opens.
const props = defineProps<{ open: boolean }>()
const emit = defineEmits<{ close: [] }>()
const router = useRouter()

interface Entry {
  id: string
  label: string
  /** what kind of thing it is, shown at the right */
  kind: string
  icon: IconName
  to: RouteLocationRaw
  /** more words it is found by */
  words?: string
}

const SHOWN = 12
const PAGES: Entry[] = [
  ...navItems.map((i) => ({ id: `page-${i.name}`, label: i.label, kind: 'Trang', icon: i.icon, to: { name: i.name } })),
  { id: 'suspects', label: 'IP nghi tấn công', kind: 'Trang', icon: 'ban', to: { name: 'health-suspects' }, words: 'chặn ddos cloudflare' },
  { id: 'attacks', label: 'Dò mật khẩu 24 giờ', kind: 'Trang', icon: 'shield', to: { name: 'health-attacks' }, words: 'ssh tấn công' },
  { id: 'incidents', label: 'Nhật ký sự cố', kind: 'Trang', icon: 'history', to: { name: 'health-incidents' } },
  { id: 'alert-rules', label: 'Ngưỡng cảnh báo riêng', kind: 'Trang', icon: 'bell', to: { name: 'alerts', query: { tab: 'rules' } }, words: 'phản hồi chậm giới hạn báo khi' },
  { id: 'alert-quiet', label: 'Giờ yên lặng và bảo trì', kind: 'Trang', icon: 'clock', to: { name: 'alerts', query: { tab: 'quiet' } }, words: 'tắt thông báo ban đêm' },
  { id: 'alert-reports', label: 'Báo cáo ngày, tuần', kind: 'Trang', icon: 'bars', to: { name: 'alerts', query: { tab: 'reports' } }, words: 'tổng kết telegram email' },
  { id: 'server-info', label: 'Thông tin máy chủ', kind: 'Trang', icon: 'server', to: { name: 'system', query: { tab: 'info' } }, words: 'cpu ram tiến trình biểu đồ mạng' },
  { id: 'panel-update', label: 'Cập nhật VPanel', kind: 'Trang', icon: 'download', to: { name: 'settings' }, words: 'phiên bản mới' },
  { id: 'sessions', label: 'Phiên đăng nhập', kind: 'Trang', icon: 'devices', to: { name: 'settings', query: { tab: 'sessions' } } },
  { id: 'password', label: 'Đổi mật khẩu panel', kind: 'Trang', icon: 'key', to: { name: 'settings', query: { tab: 'account' } }, words: '2fa mã khôi phục' },
]
const ACTIONS: Entry[] = [
  { id: 'new-go', label: 'Tạo project Go', kind: 'Việc cần làm', icon: 'plus', to: { name: 'projects', query: { tab: 'go', create: '1' } } },
  { id: 'new-python', label: 'Tạo project Python', kind: 'Việc cần làm', icon: 'plus', to: { name: 'projects', query: { tab: 'python', create: '1' } } },
  { id: 'new-node', label: 'Tạo project Node.js', kind: 'Việc cần làm', icon: 'plus', to: { name: 'projects', query: { tab: 'node', create: '1' } } },
  { id: 'reboot', label: 'Cập nhật hệ điều hành, khởi động lại VPS', kind: 'Việc cần làm', icon: 'restart', to: { name: 'system' }, words: 'ubuntu reboot gói' },
]

const query = ref('')
const at = ref(0)
const own = shallowRef<Entry[]>([])
const input = ref<HTMLInputElement | null>(null)
const listEl = ref<HTMLElement | null>(null)

const DETAIL: Record<string, string> = { python: 'python-project-detail', node: 'node-project-detail' }

async function load(): Promise<void> {
  const [sites, projects] = await Promise.all([
    api.sites().then((r) => r.sites, () => []),
    api.projects(undefined, 'all').then((r) => r.projects, () => []),
  ])
  own.value = [
    ...sites.map((s): Entry => ({
      id: `site-${s.name}`,
      label: s.domains[0] ?? s.name,
      kind: 'Website',
      icon: 'globe',
      to: { name: 'website-detail', params: { name: s.name } },
      words: `${s.name} ${s.domains.join(' ')}`,
    })),
    ...projects.map((p): Entry => ({
      id: `project-${p.name}`,
      label: p.name,
      kind: 'Project',
      icon: 'box',
      to: { name: DETAIL[p.runtime ?? ''] ?? 'project-detail', params: { name: p.name } },
      words: String(p.port),
    })),
  ]
}

watch(
  () => props.open,
  async (open) => {
    if (!open) return
    query.value = ''
    at.value = 0
    void load()
    await nextTick()
    input.value?.focus()
  },
)

const results = computed(() => {
  const q = query.value.trim()
  if (!q) return PAGES.slice(0, SHOWN)
  const hits = [...own.value, ...PAGES, ...ACTIONS].filter((e) => found(`${e.label} ${e.kind} ${e.words ?? ''}`, q))
  // what is named so comes before what only has the words somewhere
  return [...hits.filter((e) => found(e.label, q)), ...hits.filter((e) => !found(e.label, q))].slice(0, SHOWN)
})
watch(results, () => (at.value = 0))

function go(e: Entry | undefined): void {
  if (!e) return
  emit('close')
  void router.push(e.to)
}

async function onKeydown(e: KeyboardEvent): Promise<void> {
  if (e.isComposing) return // Vietnamese typing: Enter ends the word
  const n = results.value.length
  if (e.key === 'Enter') {
    e.preventDefault()
    go(results.value[at.value])
    return
  }
  if ((e.key !== 'ArrowDown' && e.key !== 'ArrowUp') || !n) return
  e.preventDefault()
  at.value = (at.value + (e.key === 'ArrowDown' ? 1 : n - 1)) % n
  await nextTick()
  listEl.value?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' })
}
</script>

<template>
  <BaseModal :open="open" title="Tìm nhanh" size="md" @close="emit('close')">
    <div class="search box">
      <AppIcon name="search" />
      <input
        ref="input"
        v-model="query"
        class="input"
        type="text"
        role="combobox"
        aria-label="Tìm trang, website, project hoặc việc cần làm"
        aria-controls="quick-list"
        aria-expanded="true"
        :aria-activedescendant="results.length ? `quick-${results[at]?.id}` : undefined"
        placeholder="Gõ tên website, project, trang…"
        autocomplete="off"
        autocapitalize="none"
        spellcheck="false"
        @keydown="onKeydown"
      />
    </div>
    <div class="box-list">
      <ul id="quick-list" ref="listEl" class="list" role="listbox" aria-label="Kết quả">
        <li
          v-for="(e, i) in results"
          :id="`quick-${e.id}`"
          :key="e.id"
          class="item"
          role="option"
          :aria-selected="i === at"
          @mousemove="at = i"
          @click="go(e)"
        >
          <AppIcon :name="e.icon" :size="17" />
          <span class="label">{{ e.label }}</span>
          <span class="kind">{{ e.kind }}</span>
        </li>
      </ul>
      <p v-if="!results.length" class="none" role="status">Không tìm thấy “{{ query }}”.</p>
    </div>
  </BaseModal>
</template>

<style scoped>
.box {
  max-width: none;
}
/* the same height whatever is found, so the dialog does not jump */
.box-list {
  height: min(420px, 50vh);
  margin-top: 10px;
  overflow-y: auto;
}
.list {
  margin: 0;
  padding: 0;
  list-style: none;
}
.item {
  display: flex;
  align-items: center;
  gap: 12px;
  min-height: 40px;
  padding: 6px 12px;
  border-radius: var(--radius);
  color: var(--text);
  cursor: pointer;
}
.item > .icon {
  flex: none;
  color: var(--text-2);
}
.item[aria-selected='true'] {
  background: var(--accent-soft);
}
.label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.kind {
  flex: none;
  margin-left: auto;
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.none {
  padding: 24px 0;
  text-align: center;
  color: var(--text-2);
}
</style>
