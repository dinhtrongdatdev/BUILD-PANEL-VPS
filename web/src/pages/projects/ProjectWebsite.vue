<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { ApiError, errorMessage, isHandled } from '../../api/http'
import type { Site, WebServer } from '../../api/types'
import LogViewer, { type LogLoader } from '../../components/LogViewer.vue'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { useNow } from '../../composables/useNow'
import { usePolling } from '../../composables/usePolling'
import SiteApis from '../websites/SiteApis.vue'
import SiteCloudflare from '../websites/SiteCloudflare.vue'
import SiteCustomDomains from '../websites/SiteCustomDomains.vue'
import SiteNginx from '../websites/SiteNginx.vue'
import SitePause from '../websites/SitePause.vue'
import SiteRateLimit from '../websites/SiteRateLimit.vue'
import SiteSsl from '../websites/SiteSsl.vue'
import { LOG_SOURCES } from '../websites/shared'
import ProjectDomains from './ProjectDomains.vue'

// The "Website" tab of a project: what its public domain can do, with the
// same cards as the website's own page, so nobody has to go looking for it
// there. A project with several websites gets a picker.
const props = defineProps<{ project: string; port: number }>()

type Part = 'protect' | 'apis' | 'ssl' | 'customers' | 'nginx' | 'logs'
const PARTS: { id: Part; label: string }[] = [
  { id: 'protect', label: 'Bảo vệ' },
  { id: 'apis', label: 'API' },
  { id: 'ssl', label: 'SSL' },
  { id: 'customers', label: 'Tên miền khách' },
  { id: 'nginx', label: 'Cấu hình nginx' },
  { id: 'logs', label: 'Nhật ký truy cập' },
]

const part = ref<Part>('protect')
const mine = shallowRef<Site[] | null>(null)
const server = shallowRef<WebServer | null>(null)
const site = shallowRef<Site | null>(null)
const chosen = ref('')
const error = ref('')
const now = useNow(60_000)

async function load(): Promise<void> {
  try {
    const r = await api.sites()
    mine.value = r.sites.filter((s) => s.kind === 'project' && s.project === props.project && !s.detached_at)
    server.value = r.server
    error.value = ''
    const s = mine.value.find((x) => x.name === chosen.value) ?? mine.value[0] ?? null
    chosen.value = s?.name ?? ''
    site.value = s
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  }
}
onMounted(load)

// An answer that was on its way when something changed is dropped.
let epoch = 0
const poll = usePolling(async (signal) => {
  const name = chosen.value
  if (!name) return
  const at = epoch
  try {
    const s = await api.site(name, { signal })
    if (name !== chosen.value || at !== epoch) return
    if (s.detached_at) void load() // taken off the project meanwhile
    else site.value = s
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) void load() // deleted meanwhile
  }
}, 5000)

watch(chosen, (name) => {
  epoch++
  site.value = mine.value?.find((s) => s.name === name) ?? null
  poll.refresh()
})

function apply(s: Site): void {
  epoch++
  site.value = s
}
function refresh(): void {
  epoch++
  poll.refresh()
}

const main = computed(() => site.value?.domains[0] ?? chosen.value)
const loadLogs: LogLoader = (p, opts) => api.siteLogs(chosen.value, p, opts)
</script>

<template>
  <AlertBox v-if="!mine && error" tone="danger">Không tải được website của project: {{ error }}</AlertBox>
  <div v-else-if="!mine" class="card card-pad skeleton-stack" aria-hidden="true">
    <SkeletonBlock width="30%" />
    <SkeletonBlock width="70%" />
  </div>

  <!-- not public yet: attach a domain first -->
  <ProjectDomains v-else-if="!site" :project="project" :port="port" @attached="load" />

  <div v-else class="stack">
    <div class="bar">
      <label v-if="mine.length > 1" class="pick">
        <span class="sr-only">Website của project</span>
        <select v-model="chosen" class="input">
          <option v-for="s in mine" :key="s.name" :value="s.name">{{ s.domains[0] || s.name }}</option>
        </select>
      </label>
      <strong v-else class="domain">{{ main }}</strong>
      <RouterLink class="full" :to="{ name: 'website-detail', params: { name: site.name } }">
        Đổi tên miền, cài đặt khác
        <AppIcon name="chevron-right" :size="14" />
      </RouterLink>
    </div>

    <SitePause v-if="site.paused_at" class="paused" :site="site" @changed="refresh" />

    <div class="seg parts" role="group" aria-label="Phần của website">
      <button
        v-for="p in PARTS"
        :key="p.id"
        type="button"
        class="seg-btn"
        :aria-pressed="part === p.id"
        @click="part = p.id"
      >
        {{ p.label }}
      </button>
    </div>

    <template v-if="part === 'protect'">
      <SiteRateLimit :key="`rate-${site.name}`" :site="site" @changed="refresh" />
      <SiteCloudflare :key="`cf-${site.name}`" :site="site" @changed="refresh" />
      <SitePause v-if="!site.paused_at" :site="site" @changed="refresh" />
    </template>
    <SiteApis v-else-if="part === 'apis'" :key="`apis-${site.name}`" :site="site" />
    <SiteSsl
      v-else-if="part === 'ssl'"
      :key="`ssl-${site.name}`"
      :site="site"
      :now="now"
      :server-ips="server?.server_ips ?? []"
      @changed="apply"
      @refresh="refresh"
    />
    <SiteCustomDomains v-else-if="part === 'customers'" :key="`customers-${site.name}`" :site="site" :now="now" />
    <SiteNginx v-else-if="part === 'nginx'" :key="`nginx-${site.name}`" :site="site" />
    <LogViewer
      v-else
      :key="`logs-${site.name}`"
      :load="loadLogs"
      :label="`Nhật ký truy cập của ${main}`"
      :sources="LOG_SOURCES"
      writer="nginx"
    />
  </div>
</template>

<style scoped>
.bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 16px;
}
.pick {
  flex: 0 1 320px;
}
.domain {
  font-size: var(--fs-md);
  overflow-wrap: anywhere;
}
.full {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: var(--fs-sm);
}
.paused {
  margin-bottom: 0;
}
.parts {
  max-width: 100%;
  width: fit-content;
  overflow-x: auto;
}
</style>
