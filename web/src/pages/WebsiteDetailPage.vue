<script setup lang="ts">
import { computed, nextTick, onMounted, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { ApiError, errorMessage, isHandled } from '../api/http'
import type { Site, WebServer } from '../api/types'
import LogViewer, { type LogLoader, type LogSource } from '../components/LogViewer.vue'
import AlertBox from '../components/ui/AlertBox.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseCard from '../components/ui/BaseCard.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import { useNow } from '../composables/useNow'
import { usePolling } from '../composables/usePolling'
import { toast } from '../state/toast'
import { dateTime } from '../utils/format'
import MonitorPanel from './monitor/MonitorPanel.vue'
import SiteCustomDomains from './websites/SiteCustomDomains.vue'
import SiteApis from './websites/SiteApis.vue'
import SiteCloudflare from './websites/SiteCloudflare.vue'
import SiteDanger from './websites/SiteDanger.vue'
import SiteDetached from './websites/SiteDetached.vue'
import SiteNginx from './websites/SiteNginx.vue'
import SitePause from './websites/SitePause.vue'
import SitePhpCard from './websites/SitePhpCard.vue'
import SiteRedis from './websites/SiteRedis.vue'
import SiteRateLimit from './websites/SiteRateLimit.vue'
import SiteSettingsCard from './websites/SiteSettingsCard.vue'
import SiteSsl from './websites/SiteSsl.vue'
import SiteSslBadge from './websites/SiteSslBadge.vue'
import { rateText } from './websites/rateLimit'
import { KINDS, LOG_SOURCES, siteLink } from './websites/shared'

// One website (/websites/<name>), a tab per question: Tổng quan (what it is),
// Cài đặt (change, pause, delete it), Bảo vệ (who may open it, how fast), then
// ?tab=ssl|customers|apis|redis|nginx|logs. ?issue=1 with the SSL tab opens the Let's Encrypt dialog
// once (from "Xin SSL miễn phí ngay" after creating the site).

type TabId = 'overview' | 'settings' | 'protect' | 'apis' | 'ssl' | 'customers' | 'redis' | 'nginx' | 'logs'
const ALL_TABS: { id: TabId; label: string }[] = [
  { id: 'overview', label: 'Tổng quan' },
  { id: 'settings', label: 'Cài đặt' },
  { id: 'protect', label: 'Bảo vệ' },
  { id: 'ssl', label: 'SSL' },
  { id: 'customers', label: 'Tên miền khách' },
  { id: 'apis', label: 'Theo dõi API' },
  { id: 'redis', label: 'Redis' },
  { id: 'nginx', label: 'Cấu hình nginx' },
  { id: 'logs', label: 'Nhật ký' },
]

const route = useRoute()
const router = useRouter()
const name = computed(() => String(route.params.name ?? ''))

const site = shallowRef<Site | null>(null)
const server = shallowRef<WebServer | null>(null)
// a project's website has its project's Redis keys, a static one none
const TABS = computed(() => ALL_TABS.filter((t) => t.id !== 'redis' || site.value?.kind === 'php' || site.value?.kind === 'proxy'))
const error = ref('')
/** the server says there is no such site */
const missing = ref(false)
/** a refresh failed after data was already shown: keep it, flag it */
const stale = ref(false)
const now = useNow(60_000)

// Bumped whenever an action answers with newer data, so that a poll that was
// already on its way (and carries the state from before) is dropped.
let epoch = 0
/** the site was just deleted: nothing left to ask for */
let gone = false

const poll = usePolling(async (signal) => {
  const wanted = name.value
  // `name` is empty for a moment while the router leaves this page
  if (!wanted || gone || missing.value) return
  const mine = epoch
  try {
    const s = await api.site(wanted, { signal })
    if (wanted !== name.value || mine !== epoch) return
    const first = !site.value
    site.value = s
    error.value = ''
    // the link "Xóa website" leads to a card that was not there yet
    if (first && route.hash === '#xoa-website') {
      await nextTick()
      document.querySelector(route.hash)?.scrollIntoView({ block: 'center' })
    }
    stale.value = false
  } catch (e) {
    if (isHandled(e) || wanted !== name.value || mine !== epoch) return
    if (e instanceof ApiError && e.status === 404) {
      missing.value = true
      site.value = null
    } else if (site.value) {
      stale.value = true
    } else {
      error.value = errorMessage(e)
    }
  }
}, 5000)

/** nginx's state and the VPS's addresses (for the DNS hints), asked once */
async function loadServer(): Promise<void> {
  try {
    server.value = (await api.sites()).server
  } catch {
    // only hints depend on it
  }
}
onMounted(loadServer)

const main = computed(() => site.value?.domains[0] ?? name.value)

// The router titles every page of the module "Website" (again after each
// tab switch, which is a navigation too); say which one.
watch(
  [main, () => route.query.tab],
  ([m]) => {
    if (m) document.title = `${m} · Website · VPanel`
  },
  { immediate: true, flush: 'post' },
)

// Same component, another site (the address was edited): start over.
watch(name, (next) => {
  if (!next) return
  epoch++
  site.value = null
  error.value = ''
  missing.value = false
  stale.value = false
  poll.refresh()
})

function apply(s: Site): void {
  epoch++
  site.value = s
  stale.value = false
  poll.refresh()
}

function refresh(): void {
  epoch++
  poll.refresh()
}

function onDeleted(): void {
  // a late answer must not flash "not found" on the way out
  epoch++
  gone = true
  toast.success(`Đã xóa website ${main.value}`)
  void router.replace({ name: 'websites' })
}

// ---- tabs ----

const tab = computed<TabId>(() => {
  const q = String(route.query.tab ?? '')
  // the link "Xóa website" names the card, not the tab it is on
  if (!q && route.hash === '#xoa-website') return 'settings'
  return TABS.value.find((t) => t.id === q)?.id ?? 'overview'
})

async function select(id: TabId): Promise<void> {
  if (id === tab.value) return
  const { issue: _issue, ...rest } = route.query
  await router.replace({ query: { ...rest, tab: id === 'overview' ? undefined : id }, hash: '' })
}

const tablist = ref<HTMLElement | null>(null)

// Arrow keys move between tabs (roving tabindex), as in the ARIA tabs pattern.
async function onKeydown(e: KeyboardEvent): Promise<void> {
  const i = TABS.value.findIndex((t) => t.id === tab.value)
  let next = i
  if (e.key === 'ArrowRight') next = (i + 1) % TABS.value.length
  else if (e.key === 'ArrowLeft') next = (i - 1 + TABS.value.length) % TABS.value.length
  else if (e.key === 'Home') next = 0
  else if (e.key === 'End') next = TABS.value.length - 1
  else return
  e.preventDefault()
  // the tab is only selected once the router has moved on: wait for it, then for the DOM
  await select(TABS.value[next].id)
  await nextTick()
  tablist.value?.querySelector<HTMLElement>('[aria-selected="true"]')?.focus()
}

const autoIssue = computed(() => tab.value === 'ssl' && route.query.issue === '1')

function onAutoIssueConsumed(): void {
  const query = { ...route.query }
  delete query.issue
  void router.replace({ query })
}

// ---- overview ----

const kindLabel = computed(() => KINDS.find((k) => k.value === site.value?.kind)?.label ?? site.value?.kind ?? '')

// ---- logs ----


const PHP_LOG_SOURCES: LogSource[] = [
  {
    id: 'php',
    label: 'Lỗi PHP',
    subtitle: 'Lỗi và cảnh báo do mã PHP của website ghi (error_log); không hiện cho khách truy cập.',
    empty: 'Chưa có lỗi PHP nào được ghi lại.',
  },
  {
    id: 'slow',
    label: 'Yêu cầu PHP chậm',
    subtitle: 'Yêu cầu chạy quá 5 giây, kèm chỗ trong mã đang chạy lúc đó (slowlog của php-fpm).',
    empty: 'Chưa có yêu cầu chậm nào.',
  },
]
const logSources = computed(() => (site.value?.kind === 'php' ? [...LOG_SOURCES, ...PHP_LOG_SOURCES] : LOG_SOURCES))

const loadLogs: LogLoader = (p, opts) => api.siteLogs(name.value, p, opts)
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div class="page-heading">
        <RouterLink class="crumb" :to="{ name: 'websites' }">
          <AppIcon name="arrow-left" :size="14" />
          Website
        </RouterLink>
        <div class="title-row">
          <h1 class="page-title">{{ main }}</h1>
          <SiteSslBadge v-if="site" :site="site" :now="now" :detail="false" />
        </div>
      </div>
      <div v-if="site" class="page-actions">
        <span v-if="stale" class="stale" role="status">
          <span class="stale-dot" aria-hidden="true" />
          Mất kết nối, đang thử lại…
        </span>
        <a
          v-if="site.domains[0]"
          class="btn btn-secondary btn-md"
          :href="siteLink(site)"
          target="_blank"
          rel="noopener noreferrer"
        >
          <AppIcon name="external" :size="14" />
          <span class="btn-label">Mở website</span>
        </a>
      </div>
    </header>

    <div v-if="missing" class="card">
      <EmptyState icon="globe" title="Không tìm thấy website">
        Không có website nào tên “{{ name }}”. Có thể nó đã bị xóa.
        <template #actions>
          <RouterLink class="btn btn-secondary btn-md" :to="{ name: 'websites' }">Về danh sách website</RouterLink>
        </template>
      </EmptyState>
    </div>

    <div v-else-if="!site && error" class="card">
      <EmptyState icon="alert" title="Không tải được website">
        {{ error }}
        <template #actions>
          <BaseButton @click="poll.refresh()">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Thử lại
          </BaseButton>
        </template>
      </EmptyState>
    </div>

    <template v-else-if="site">
      <AlertBox v-if="server && server.installed && !server.running" tone="warn" class="page-alert">
        nginx đang không chạy: website không truy cập được.
        <RouterLink :to="{ name: 'app-detail', params: { name: 'nginx' } }">Mở Ứng dụng → Nginx</RouterLink> để khởi
        động lại và xem nhật ký lỗi.
      </AlertBox>
      <AlertBox v-else-if="server && !server.installed" tone="warn" class="page-alert">
        nginx chưa được cài (hoặc đã bị gỡ): website không truy cập được.
        <RouterLink :to="{ name: 'app-detail', params: { name: 'nginx' } }">Cài nginx</RouterLink> để website hoạt động
        trở lại.
      </AlertBox>

      <SiteDetached v-if="site.detached_at" class="page-alert" :site="site" @attached="apply" />
      <SitePause v-if="site.paused_at" :site="site" @changed="refresh" />

      <div ref="tablist" class="tabs" role="tablist" :aria-label="`Quản lý website ${main}`" @keydown="onKeydown">
        <button
          v-for="t in TABS"
          :id="`sitetab-${t.id}`"
          :key="t.id"
          type="button"
          class="tab"
          role="tab"
          :aria-selected="tab === t.id"
          :aria-controls="`sitepanel-${t.id}`"
          :tabindex="tab === t.id ? 0 : -1"
          @click="select(t.id)"
        >
          {{ t.label }}
        </button>
      </div>

      <div v-if="tab === 'overview'" id="sitepanel-overview" role="tabpanel" aria-labelledby="sitetab-overview">
        <div class="stack">
          <MonitorPanel kind="site" :name="site.name" />
          <BaseCard title="Thông tin">
            <dl class="kv info">
              <div>
                <dt>Tên miền</dt>
                <dd>
                  <ul class="domains">
                    <li v-for="(d, i) in site.domains" :key="d">
                      <span v-if="d.startsWith('*.')" class="domain-wild">{{ d }}</span>
                      <a
                        v-else
                        :href="siteLink(site, d)"
                        target="_blank"
                        rel="noopener noreferrer"
                        class="domain-link"
                      >
                        {{ d }}
                        <AppIcon name="external" :size="12" />
                        <span class="sr-only">(mở trong thẻ mới)</span>
                      </a>
                      <span v-if="i === 0" class="main-tag">chính</span>
                    </li>
                  </ul>
                </dd>
              </div>
              <div>
                <dt>Loại</dt>
                <dd>
                  {{ kindLabel }}
                  <RouterLink
                    v-if="site.kind === 'project' && site.project"
                    :to="{ name: 'project-detail', params: { name: site.project } }"
                  >
                    {{ site.project }}
                  </RouterLink>
                </dd>
              </div>
              <div>
                <dt>{{ site.kind === 'static' || site.kind === 'php' ? 'Thư mục' : 'Gửi tới' }}</dt>
                <dd>
                  <code class="target">{{ site.target || '–' }}</code>
                  <RouterLink
                    v-if="(site.kind === 'static' || site.kind === 'php') && site.target"
                    class="side-link"
                    :to="{ name: 'files', query: { path: site.target } }"
                  >
                    Mở trong File
                  </RouterLink>
                </dd>
              </div>
              <div>
                <dt>HTTPS</dt>
                <dd class="https">
                  <SiteSslBadge :site="site" :now="now" />
                  <button type="button" class="link side-link" @click="select('ssl')">Quản lý SSL</button>
                </dd>
              </div>
              <div v-if="site.kind === 'php'">
                <dt>PHP</dt>
                <dd>
                  {{ site.php || '–' }}
                  <button type="button" class="link side-link" @click="select('settings')">Đổi trong Cài đặt</button>
                </dd>
              </div>
              <div>
                <dt>Giới hạn tốc độ</dt>
                <dd>
                  {{ site.rate_limit.rate ? rateText(site.rate_limit) : 'Chưa bật' }}
                  <button type="button" class="link side-link" @click="select('protect')">Mở Bảo vệ</button>
                </dd>
              </div>
              <div>
                <dt>Chỉ nhận từ Cloudflare</dt>
                <dd>{{ site.cloudflare_only ? 'Đang bật' : 'Đang tắt' }}</dd>
              </div>
              <div>
                <dt>Tên cấu hình</dt>
                <dd>
                  <code>{{ site.name }}</code>
                </dd>
              </div>
              <div>
                <dt>Tạo lúc</dt>
                <dd>{{ dateTime(site.created_at) }}</dd>
              </div>
            </dl>
          </BaseCard>

        </div>
      </div>

      <!-- kept mounted (v-show) so an edited form survives a look at another tab -->
      <div v-show="tab === 'settings'" id="sitepanel-settings" role="tabpanel" aria-labelledby="sitetab-settings">
        <div class="grid">
          <SiteSettingsCard
            :key="`settings-${site.name}`"
            class="span-8"
            :site="site"
            :server-ips="server?.server_ips ?? []"
            @saved="apply"
          />
          <div class="stack span-4">
            <SitePhpCard v-if="site.kind === 'php'" :site="site" @changed="refresh" />
            <SitePause v-if="!site.paused_at && !site.detached_at" :site="site" @changed="refresh" />
            <SiteDanger :site="site" @deleted="onDeleted" />
          </div>
        </div>
      </div>

      <div v-if="tab === 'protect'" id="sitepanel-protect" role="tabpanel" aria-labelledby="sitetab-protect">
        <div class="stack">
          <SiteRateLimit :key="`rate-${site.name}`" :site="site" @changed="refresh" />
          <SiteCloudflare :key="`cf-${site.name}`" :site="site" @changed="refresh" />
        </div>
      </div>

      <div v-if="tab === 'ssl'" id="sitepanel-ssl" role="tabpanel" aria-labelledby="sitetab-ssl">
        <SiteSsl
          :key="`ssl-${site.name}`"
          :site="site"
          :now="now"
          :server-ips="server?.server_ips ?? []"
          :auto-issue="autoIssue"
          @changed="apply"
          @refresh="refresh"
          @consumed="onAutoIssueConsumed"
        />
      </div>

      <div v-if="tab === 'apis'" id="sitepanel-apis" role="tabpanel" aria-labelledby="sitetab-apis">
        <SiteApis :key="`apis-${site.name}`" :site="site" />
      </div>

      <div v-if="tab === 'customers'" id="sitepanel-customers" role="tabpanel" aria-labelledby="sitetab-customers">
        <SiteCustomDomains :key="`customers-${site.name}`" :site="site" :now="now" />
      </div>

      <div v-if="tab === 'redis'" id="sitepanel-redis" role="tabpanel" aria-labelledby="sitetab-redis">
        <SiteRedis :key="`redis-${site.name}`" :site="site" @changed="refresh" />
      </div>

      <div v-if="tab === 'nginx'" id="sitepanel-nginx" role="tabpanel" aria-labelledby="sitetab-nginx">
        <SiteNginx :key="`nginx-${site.name}`" :site="site" />
      </div>

      <div v-if="tab === 'logs'" id="sitepanel-logs" role="tabpanel" aria-labelledby="sitetab-logs">
        <LogViewer
          :key="`logs-${site.name}`"
          :load="loadLogs"
          :label="`Nhật ký của ${main}`"
          :sources="logSources"
          writer="nginx"
        />
      </div>
    </template>

    <!-- first load -->
    <div v-else class="stack" aria-hidden="true">
      <div class="card card-pad skeleton-stack">
        <SkeletonBlock width="18%" />
        <SkeletonBlock v-for="i in 4" :key="i" :width="`${88 - i * 12}%`" />
      </div>
      <div class="card card-pad skeleton-stack">
        <SkeletonBlock width="22%" />
        <SkeletonBlock height="160px" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.crumb {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  margin-bottom: 2px;
  font-size: var(--fs-sm);
  color: var(--text-2);
  text-decoration: none;
  border-radius: 2px;
}
.crumb:hover {
  color: var(--accent);
}
.title-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 10px;
}
.title-row .page-title {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}
.stale {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--fs-sm);
  color: var(--warn);
}
.stale-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--meter-warn);
}
.page-alert {
  margin-bottom: 14px;
}

.info > div {
  grid-template-columns: minmax(96px, 22%) minmax(0, 1fr);
  align-items: baseline;
}
.domains {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 14px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.domains li {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}
.domain-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
.main-tag {
  padding: 0 6px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent);
  font-size: 0.6875rem;
  font-weight: 600;
  line-height: 1.5;
}
.target {
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
.side-link {
  margin-left: 8px;
  font-size: var(--fs-sm);
  white-space: nowrap;
}
.https {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  gap: 4px 8px;
}
.https .side-link {
  margin-left: 0;
}
</style>
