<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Site, WebServer } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { useNow } from '../../composables/useNow'
import { usePolling } from '../../composables/usePolling'
import { toast } from '../../state/toast'
import SiteCreateDialog from '../websites/SiteCreateDialog.vue'
import SiteDetached from '../websites/SiteDetached.vue'
import SiteSslBadge from '../websites/SiteSslBadge.vue'
import { siteLink } from '../websites/shared'
import ProjectDomainsDialog from './ProjectDomainsDialog.vue'

// "Tên miền" of a project: every domain that leads to it, whichever website
// (nginx) holds it, and the dialog that adds and removes them. The first one
// opens the website create dialog, with the kind and the project chosen
// already. A website taken off the project stays in sight here.
const props = defineProps<{ project: string; port: number }>()
const emit = defineEmits<{ attached: [] }>()

const router = useRouter()
const all = shallowRef<Site[] | null>(null)
const server = shallowRef<WebServer | null>(null)
const error = ref('')
const creating = ref(false)
const managing = ref(false)
/** names typed in the domains dialog, for a website of their own */
const domains = ref('')
const now = useNow(60_000)

// An answer that was on its way when something changed is dropped.
let epoch = 0
const poll = usePolling(async (signal) => {
  const at = epoch
  try {
    const r = await api.sites({ signal })
    if (at !== epoch) return
    all.value = r.sites
    server.value = r.server
    error.value = ''
  } catch (e) {
    if (!isHandled(e) && !all.value) error.value = errorMessage(e)
  }
}, 15_000)

const mine = computed(() => (all.value ?? []).filter((s) => s.kind === 'project' && s.project === props.project))
const sites = computed(() => mine.value.filter((s) => !s.detached_at))
const detached = computed(() => mine.value.filter((s) => s.detached_at))
const count = computed(() => sites.value.reduce((n, s) => n + s.domains.length, 0))
const installed = computed(() => !!server.value?.installed)

function open(): void {
  if (mine.value.length) {
    managing.value = true
  } else {
    domains.value = ''
    creating.value = true
  }
}

function onSeparate(names: string): void {
  managing.value = false
  domains.value = names
  creating.value = true
}

function onChanged(site: Site): void {
  epoch++
  all.value = (all.value ?? []).map((s) => (s.name === site.name ? site : s))
  poll.refresh()
}

/** Put back from the card: the page may have been waiting for a website. */
function onAttached(site: Site): void {
  onChanged(site)
  emit('attached')
}

function onDone(site: Site, ssl: boolean): void {
  creating.value = false
  toast.success(`Đã gắn ${site.domains[0] ?? site.name} vào project ${props.project}`)
  if (ssl) {
    void router.push({ name: 'website-detail', params: { name: site.name }, query: { tab: 'ssl', issue: '1' } })
  } else {
    emit('attached')
    epoch++
    poll.refresh()
  }
}

function closeManaging(): void {
  managing.value = false
  if (sites.value.length) emit('attached')
}
</script>

<template>
  <BaseCard title="Tên miền" :subtitle="count ? `Đang gắn ${count} tên miền` : 'Truy cập project qua tên miền, có HTTPS, nhờ nginx'">
    <template v-if="installed" #actions>
      <BaseButton size="sm" @click="open">
        <template #icon><AppIcon :name="mine.length ? 'settings' : 'plus'" :size="14" /></template>
        {{ mine.length ? 'Thêm, gỡ tên miền' : 'Gắn tên miền' }}
      </BaseButton>
    </template>

    <div class="dom">
      <div v-if="!all && error" class="dom-error">
        <p>Không tải được danh sách website: {{ error }}</p>
        <BaseButton size="sm" @click="poll.refresh()">Thử lại</BaseButton>
      </div>

      <div v-else-if="!all" class="skeleton-stack" aria-hidden="true">
        <SkeletonBlock width="40%" />
        <SkeletonBlock width="60%" />
      </div>

      <AlertBox v-else-if="!installed" tone="info">
        Để mở project bằng tên miền (và HTTPS), VPS cần nginx làm máy chủ web.
        <RouterLink :to="{ name: 'app-detail', params: { name: 'nginx' } }">Cài nginx</RouterLink>
        trong trang Ứng dụng, rồi quay lại đây để gắn tên miền.
      </AlertBox>

      <div v-else-if="sites.length === 0" class="dom-empty">
        <p>
          Chưa gắn tên miền nào: hiện project chỉ nhận truy cập trên chính VPS, qua
          <code>127.0.0.1:{{ port }}</code
          >.
        </p>
        <BaseButton v-if="!mine.length" variant="primary" size="sm" @click="open">
          <template #icon><AppIcon name="globe" :size="14" /></template>
          Gắn tên miền
        </BaseButton>
      </div>

      <ul v-else class="dom-list">
        <li v-for="s in sites" :key="s.name" class="dom-row">
          <div class="dom-main">
            <RouterLink class="dom-link" :to="{ name: 'website-detail', params: { name: s.name } }">
              {{ s.domains[0] || s.name }}
            </RouterLink>
            <span v-for="d in s.domains.slice(1)" :key="d" class="dom-more">{{ d }}</span>
          </div>
          <BaseBadge v-if="s.paused_at" tone="warn" title="Khách chỉ thấy trang thông báo">Tạm dừng</BaseBadge>
          <SiteSslBadge :site="s" :now="now" />
          <a
            v-if="s.domains[0]"
            class="btn btn-secondary btn-sm dom-open"
            :href="siteLink(s)"
            target="_blank"
            rel="noopener noreferrer"
            :aria-label="`Mở ${s.domains[0]} trong thẻ mới`"
          >
            <AppIcon name="external" :size="14" />
            <span class="btn-label">Mở website</span>
          </a>
        </li>
      </ul>

      <template v-if="installed">
        <SiteDetached v-for="s in detached" :key="s.name" :site="s" @attached="onAttached" />
      </template>

      <AlertBox v-if="installed && server && !server.running" tone="warn">
        nginx đang không chạy: các tên miền này không truy cập được.
        <RouterLink :to="{ name: 'app-detail', params: { name: 'nginx' } }">Mở Ứng dụng → Nginx</RouterLink>
      </AlertBox>
    </div>

    <SiteCreateDialog
      :open="creating"
      :server-ips="server?.server_ips ?? []"
      :preset="{ kind: 'project', project, domains }"
      @close="creating = false"
      @done="onDone"
    />
    <ProjectDomainsDialog
      :open="managing"
      :project="project"
      :sites="sites"
      :detached="detached"
      :all="all ?? []"
      :server-ips="server?.server_ips ?? []"
      @close="closeManaging"
      @changed="onChanged"
      @separate="onSeparate"
    />
  </BaseCard>
</template>

<style scoped>
.dom-error,
.dom-empty {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 14px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.dom-empty p,
.dom-error p {
  flex: 1 1 260px;
}
.dom-empty code {
  font-size: var(--fs-xs);
  color: var(--text);
}
.dom-list {
  display: grid;
  margin: 0;
  padding: 0;
  list-style: none;
}
.dom-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 16px;
  padding: 10px 0;
  border-top: 1px solid var(--border);
}
.dom-row:first-child {
  padding-top: 0;
  border-top: 0;
}
.dom-row:last-child {
  padding-bottom: 0;
}
.dom-main {
  flex: 1 1 200px;
  display: grid;
  min-width: 0;
}
.dom-link {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  font-weight: 600;
  color: var(--text);
  text-decoration: none;
  overflow-wrap: anywhere;
  border-radius: 2px;
}
.dom-link:hover {
  color: var(--accent);
}
.dom-more {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
  color: var(--text-2);
}
.dom-open {
  margin-left: auto;
}
.dom {
  display: grid;
  gap: 12px;
}
</style>
