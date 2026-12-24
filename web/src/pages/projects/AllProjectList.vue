<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { useRoute, useRouter, type RouteLocationRaw } from 'vue-router'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Project } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { usePolling } from '../../composables/usePolling'
import { fromMB, num } from '../../utils/format'
import { projectBadge as nodeBadge, runLine as nodeRun } from '../node/shared'
import { projectBadge as pyBadge, runLine as pyRun } from '../python/shared'
import { isUp, stateInfo, type BadgeTone } from './shared'

// The "Tất cả" tab of "Project": every project, whatever it runs on, in one
// list with its kind, state, version and domains; filtered by kind, state
// and text, sorted by name, memory or port. The filters live in the address
// (?kind=&state=&q=&sort=), so a filtered list can be bookmarked or shared.
const route = useRoute()
const router = useRouter()

const projects = shallowRef<Project[] | null>(null)
const domains = shallowRef<Map<string, string[]>>(new Map())
const error = ref('')
const stale = ref(false)

const poll = usePolling(async (signal) => {
  try {
    const [r, s] = await Promise.all([api.projects({ signal }, 'all'), api.sites({ signal }).catch(() => null)])
    projects.value = r.projects
    if (s) {
      const m = new Map<string, string[]>()
      for (const site of s.sites) {
        if (site.kind === 'project' && site.project && !site.detached_at) m.set(site.project, [...(m.get(site.project) ?? []), ...site.domains.slice(0, 1)])
      }
      domains.value = m
    }
    error.value = ''
    stale.value = false
  } catch (e) {
    if (isHandled(e)) return
    if (projects.value) stale.value = true
    else error.value = errorMessage(e)
  }
}, 5000)

// ---- what each project is ----

type Kind = 'go' | 'python' | 'node' | 'cmd'
const KINDS: { id: Kind; label: string; tab: string }[] = [
  { id: 'go', label: 'Go', tab: 'go' },
  { id: 'python', label: 'Python', tab: 'python' },
  { id: 'node', label: 'Node.js', tab: 'node' },
  { id: 'cmd', label: 'Lệnh riêng', tab: 'node' },
]

function kindOf(p: Project): Kind {
  if (p.runtime === 'python') return 'python'
  if (p.runtime === 'node') return p.node ? 'node' : 'cmd'
  return 'go'
}
const kindLabel = (k: Kind): string => KINDS.find((x) => x.id === k)?.label ?? k

function badge(p: Project): { label: string; tone: BadgeTone } {
  if (p.runtime === 'python') return pyBadge(p)
  if (p.runtime === 'node') return nodeBadge(p)
  return stateInfo(p.status.state)
}

function version(p: Project): string {
  if (p.runtime === 'python') return p.venv_python || p.python || ''
  if (p.runtime === 'node') return p.node ? p.node_version || `${p.node} (chưa cài)` : ''
  return ''
}

function runs(p: Project): string {
  if (p.runtime === 'python') return pyRun(p)
  if (p.runtime === 'node') return nodeRun(p)
  return p.exec.split('/').pop() ?? p.exec
}

function detail(p: Project): RouteLocationRaw {
  const name = p.runtime === 'python' ? 'python-project-detail' : p.runtime === 'node' ? 'node-project-detail' : 'project-detail'
  return { name, params: { name: p.name } }
}

// ---- states ----

type StateFilter = '' | 'up' | 'failed' | 'stopped' | 'waiting'
const STATES: { id: StateFilter; label: string }[] = [
  { id: '', label: 'Mọi trạng thái' },
  { id: 'up', label: 'Đang chạy' },
  { id: 'failed', label: 'Lỗi' },
  { id: 'stopped', label: 'Đã dừng' },
  { id: 'waiting', label: 'Chưa chạy được' },
]

function stateGroup(p: Project): StateFilter {
  const s = p.status.state
  if (s === 'running') return 'up'
  if (s === 'failed' || (s === 'starting' && p.status.restarts > 2)) return 'failed'
  if (s === 'starting') return 'up'
  if (s === 'no_binary' || badge(p).tone === 'warn') return 'waiting'
  return 'stopped'
}

// ---- filters, kept in the address ----

const kind = computed(() => (KINDS.some((k) => k.id === route.query.kind) ? (route.query.kind as Kind) : ''))
const state = computed(() => (STATES.some((s) => s.id === route.query.state) ? (route.query.state as StateFilter) : ''))
const query = computed(() => String(route.query.q ?? ''))
type SortKey = 'name' | 'ram' | 'port' | 'kind'
const sort = computed<SortKey>(() => (['ram', 'port', 'kind'].includes(String(route.query.sort)) ? (route.query.sort as SortKey) : 'name'))

function setQuery(key: string, value: string): void {
  void router.replace({ query: { ...route.query, [key]: value || undefined } })
}

const counts = computed(() => {
  const c: Record<string, number> = { '': 0 }
  for (const p of projects.value ?? []) {
    c[''] = (c[''] ?? 0) + 1
    c[kindOf(p)] = (c[kindOf(p)] ?? 0) + 1
  }
  return c
})

const summary = computed(() => {
  const s = { up: 0, failed: 0, stopped: 0, waiting: 0 }
  for (const p of projects.value ?? []) {
    const g = stateGroup(p)
    if (g) s[g]++
  }
  return s
})

const rows = computed(() => {
  const q = query.value.trim().toLowerCase()
  const list = (projects.value ?? []).filter((p) => {
    if (kind.value && kindOf(p) !== kind.value) return false
    if (state.value && stateGroup(p) !== state.value) return false
    if (!q) return true
    const hay = [p.name, p.dir, p.exec, String(p.port), runs(p), ...(domains.value.get(p.name) ?? [])].join(' ').toLowerCase()
    return hay.includes(q)
  })
  const byName = (a: Project, b: Project): number => a.name.localeCompare(b.name)
  switch (sort.value) {
    case 'ram':
      return [...list].sort((a, b) => (isUp(b.status.state) ? b.status.memory_mb : -1) - (isUp(a.status.state) ? a.status.memory_mb : -1) || byName(a, b))
    case 'port':
      return [...list].sort((a, b) => a.port - b.port)
    case 'kind':
      return [...list].sort((a, b) => kindOf(a).localeCompare(kindOf(b)) || byName(a, b))
  }
  return [...list].sort(byName)
})

function memory(p: Project): string {
  return isUp(p.status.state) ? fromMB(p.status.memory_mb) : '–'
}

function clearFilters(): void {
  const q = { ...route.query }
  delete q.kind
  delete q.state
  delete q.q
  void router.replace({ query: q })
}

// ---- new project: which kind ----

const choosing = ref(false)
const CREATE: { tab: string; label: string; desc: string; icon: 'box' | 'code' }[] = [
  { tab: 'go', label: 'Go', desc: 'Một chương trình Go đã build cho Linux, tải lên rồi trỏ tới file chạy.', icon: 'box' },
  { tab: 'python', label: 'Python', desc: 'Flask, Django, FastAPI… với môi trường .venv riêng.', icon: 'code' },
  { tab: 'node', label: 'Node.js & khác', desc: 'Next.js, NestJS, Express… hoặc bất kỳ mã nguồn nào chạy bằng một lệnh (Rust…).', icon: 'code' },
]
function create(tab: string): void {
  choosing.value = false
  void router.push({ name: 'projects', query: { tab, create: '1' } })
}
</script>

<template>
  <div>
    <div class="tab-head">
      <p class="tab-desc">
        Mọi project trên VPS, dù chạy bằng Go, Python, Node.js hay lệnh riêng. Bấm vào một project để quản lý; các tab bên
        cạnh chỉ hiện từng loại.
      </p>
      <div class="tab-actions">
        <span v-if="stale" class="stale" role="status">
          <span class="stale-dot" aria-hidden="true" />
          Mất kết nối, đang thử lại…
        </span>
        <BaseButton variant="primary" @click="choosing = true">
          <template #icon><AppIcon name="plus" :size="14" /></template>
          Tạo project
        </BaseButton>
      </div>
    </div>

    <div v-if="!projects && error" class="card">
      <EmptyState icon="alert" title="Không tải được danh sách project">
        {{ error }}
        <template #actions><BaseButton @click="poll.refresh()">Thử lại</BaseButton></template>
      </EmptyState>
    </div>

    <div v-else-if="projects && projects.length === 0" class="card">
      <EmptyState icon="box" title="Chưa có project nào">
        Tạo project Go, Python hoặc Node.js để chạy ứng dụng như một dịch vụ của VPS.
        <template #actions>
          <BaseButton variant="primary" @click="choosing = true">
            <template #icon><AppIcon name="plus" :size="14" /></template>
            Tạo project
          </BaseButton>
        </template>
      </EmptyState>
    </div>

    <section v-else class="card" aria-label="Tất cả project">
      <div class="bar">
        <div class="seg" role="radiogroup" aria-label="Loại project">
          <button type="button" class="seg-btn" role="radio" :aria-checked="!kind" :aria-pressed="!kind" @click="setQuery('kind', '')">
            Tất cả <span class="count">{{ num(counts[''] ?? 0) }}</span>
          </button>
          <template v-for="k in KINDS" :key="k.id">
            <button v-if="counts[k.id]" type="button" class="seg-btn" role="radio" :aria-checked="kind === k.id"
              :aria-pressed="kind === k.id" @click="setQuery('kind', k.id)">
              {{ k.label }} <span class="count">{{ num(counts[k.id]) }}</span>
            </button>
          </template>
        </div>
        <label class="sr-only" for="proj-state">Trạng thái</label>
        <select id="proj-state" class="input pick" :value="state" @change="setQuery('state', ($event.target as HTMLSelectElement).value)">
          <option v-for="s in STATES" :key="s.id" :value="s.id">{{ s.label }}</option>
        </select>
        <label class="sr-only" for="proj-q">Tìm project</label>
        <input id="proj-q" class="input search" type="search" placeholder="Tìm tên, thư mục, port, tên miền…" :value="query"
          @input="setQuery('q', ($event.target as HTMLInputElement).value)" />
        <label class="sr-only" for="proj-sort">Sắp xếp</label>
        <select id="proj-sort" class="input pick" :value="sort" @change="setQuery('sort', ($event.target as HTMLSelectElement).value === 'name' ? '' : ($event.target as HTMLSelectElement).value)">
          <option value="name">Tên A → Z</option>
          <option value="kind">Theo loại</option>
          <option value="ram">RAM nhiều nhất</option>
          <option value="port">Theo port</option>
        </select>
      </div>
      <p v-if="projects" class="summary">
        <button type="button" class="link" @click="setQuery('state', 'up')">{{ num(summary.up) }} đang chạy</button>
        <template v-if="summary.failed"> · <button type="button" class="link bad" @click="setQuery('state', 'failed')">{{ num(summary.failed) }} lỗi</button></template>
        <template v-if="summary.waiting"> · <button type="button" class="link" @click="setQuery('state', 'waiting')">{{ num(summary.waiting) }} chưa chạy được</button></template>
        <template v-if="summary.stopped"> · <button type="button" class="link" @click="setQuery('state', 'stopped')">{{ num(summary.stopped) }} đã dừng</button></template>
      </p>

      <div class="table-wrap">
        <table class="table">
          <thead>
            <tr>
              <th scope="col">Project</th>
              <th scope="col">Loại</th>
              <th scope="col">Trạng thái</th>
              <th scope="col" class="col-run">Chạy</th>
              <th scope="col">Tên miền</th>
              <th scope="col" class="is-num">Port</th>
              <th scope="col" class="is-num">RAM</th>
            </tr>
          </thead>
          <tbody>
            <template v-if="projects">
              <tr v-for="p in rows" :key="p.name" class="row-link" @click="router.push(detail(p))">
                <td>
                  <RouterLink class="name" :to="detail(p)" @click.stop>{{ p.name }}</RouterLink>
                  <span class="cell-sub mono path" :title="p.dir || p.exec">{{ p.dir || p.exec }}</span>
                </td>
                <td>
                  <span class="kind" :data-kind="kindOf(p)">{{ kindLabel(kindOf(p)) }}</span>
                  <span v-if="version(p)" class="cell-sub">{{ version(p) }}</span>
                </td>
                <td>
                  <BaseBadge :tone="badge(p).tone">{{ badge(p).label }}</BaseBadge>
                  <span v-if="p.status.state === 'failed' && p.status.last_exit" class="cell-sub">{{ p.status.last_exit }}</span>
                </td>
                <td class="mono run col-run" :title="runs(p)">{{ runs(p) }}</td>
                <td>
                  <template v-if="domains.get(p.name)?.length">
                    <span class="dom" :title="domains.get(p.name)!.join(', ')">{{ domains.get(p.name)![0] }}</span>
                    <span v-if="domains.get(p.name)!.length > 1" class="cell-sub">+{{ domains.get(p.name)!.length - 1 }} website</span>
                  </template>
                  <span v-else class="muted">–</span>
                </td>
                <td class="is-num mono">{{ p.port }}</td>
                <td class="is-num">
                  {{ memory(p) }}
                  <span v-if="p.memory_max_mb > 0" class="cell-sub">/ {{ fromMB(p.memory_max_mb) }}</span>
                </td>
              </tr>
              <tr v-if="!rows.length">
                <td colspan="7" class="muted">
                  Không có project nào khớp bộ lọc.
                  <button type="button" class="link" @click="clearFilters">Bỏ lọc</button>
                </td>
              </tr>
            </template>
            <SkeletonRows v-else :cols="7" :rows="4" />
          </tbody>
        </table>
      </div>
    </section>

    <BaseModal :open="choosing" title="Tạo project loại nào?" @close="choosing = false">
      <div class="choices">
        <button v-for="c in CREATE" :key="c.tab" type="button" class="choice" @click="create(c.tab)">
          <AppIcon :name="c.icon" :size="18" />
          <span>
            <strong>{{ c.label }}</strong>
            <span class="choice-desc">{{ c.desc }}</span>
          </span>
        </button>
      </div>
    </BaseModal>
  </div>
</template>

<style scoped>
.tab-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px 16px;
  margin-bottom: 14px;
}
.tab-desc {
  flex: 1 1 360px;
  max-width: 72ch;
  margin: 0;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.tab-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.bar {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
  padding: 12px 14px 0;
}
.count {
  margin-left: 4px;
  color: var(--text-3);
  font-variant-numeric: tabular-nums;
}
.search {
  flex: 1 1 200px;
  min-width: 0;
}
.pick {
  width: auto;
}
.summary {
  margin: 10px 14px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.summary .bad {
  color: var(--danger);
}
.name {
  font-weight: 600;
}
.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.run {
  max-width: 200px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.kind {
  display: inline-block;
  white-space: nowrap;
  padding: 1px 8px;
  border: 1px solid var(--border-strong);
  border-radius: 999px;
  font-size: var(--fs-xs);
  font-weight: 600;
  color: var(--text-2);
}
.dom {
  display: block;
  max-width: 180px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.path {
  display: block;
  max-width: 200px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.row-link {
  cursor: pointer;
}
/* narrow screens: what runs is on the project's own page */
@media (max-width: 1180px) {
  .col-run {
    display: none;
  }
}
.muted {
  color: var(--text-2);
}
.choices {
  display: grid;
  gap: 8px;
}
.choice {
  display: flex;
  gap: 12px;
  align-items: flex-start;
  padding: 12px 14px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius);
  background: var(--surface);
  color: var(--text);
  text-align: left;
  cursor: pointer;
}
.choice:hover,
.choice:focus-visible {
  border-color: var(--accent);
}
.choice > span {
  display: grid;
  gap: 2px;
}
.choice-desc {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
</style>
