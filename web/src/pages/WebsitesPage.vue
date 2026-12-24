<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { ServiceInfo, Site, WebServer } from '../api/types'
import AlertBox from '../components/ui/AlertBox.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonRows from '../components/ui/SkeletonRows.vue'
import { useNow } from '../composables/useNow'
import { usePolling } from '../composables/usePolling'
import { toast } from '../state/toast'
import { appInfo } from './apps/catalog'
import ServiceInstall from './database/ServiceInstall.vue'
import { isInstallJob, isRunning } from './database/shared'
import CloudflareDialog from './websites/CloudflareDialog.vue'
import { recordType } from './websites/dns'
import SiteCreateDialog from './websites/SiteCreateDialog.vue'
import SiteSslBadge from './websites/SiteSslBadge.vue'
import { kindText, siteLink } from './websites/shared'

// "Website": the nginx sites. Without nginx the page offers to install it
// (the same install as Ứng dụng → Nginx) instead of the list.
const router = useRouter()
const sites = shallowRef<Site[] | null>(null)
const server = shallowRef<WebServer | null>(null)
/** nginx as an app, asked for only while it is not installed (or its install runs) */
const nginx = shallowRef<ServiceInfo | null>(null)
const nginxError = ref('')
const error = ref('')
/** a refresh failed after data was already shown: keep it, flag it */
const stale = ref(false)
const creating = ref(false)
const cloudflareOpen = ref(false)
const now = useNow(60_000)
const NGINX = appInfo('nginx')

/** an install of nginx is running: its card stays until it ends */
const installing = computed(() => {
  const j = nginx.value?.job
  return isInstallJob(j) && isRunning(j)
})
const showInstall = computed(() => !!server.value && (!server.value.installed || installing.value))

const poll = usePolling(async (signal) => {
  try {
    const r = await api.sites({ signal })
    sites.value = r.sites
    server.value = r.server
    error.value = ''
    stale.value = false
  } catch (e) {
    if (isHandled(e)) return
    if (sites.value) stale.value = true
    else error.value = errorMessage(e)
    return
  }
  if (!showInstall.value) return
  try {
    nginx.value = (await api.services({ signal })).find((s) => s.name === 'nginx') ?? null
    nginxError.value = nginx.value ? '' : 'Phiên bản panel này chưa quản lý được nginx.'
  } catch (e) {
    if (!isHandled(e) && !nginx.value) nginxError.value = errorMessage(e)
  }
}, 5000)

// nginx went from missing to installed while the page was open
watch(
  () => showInstall.value,
  (shown, was) => {
    if (was && !shown) toast.success('Đã cài nginx: giờ có thể thêm website')
  },
)

function onDone(site: Site, ssl: boolean): void {
  creating.value = false
  toast.success(`Đã tạo website ${site.domains[0] ?? site.name}`)
  void router.push({
    name: 'website-detail',
    params: { name: site.name },
    query: ssl ? { tab: 'ssl', issue: '1' } : undefined,
  })
}

function aliases(s: Site): string {
  const n = s.domains.length - 1
  return n > 0 ? `+${n} tên miền khác` : ''
}
</script>

<template>
  <div class="page">
    <PageHeader
      title="Website"
      description="Tên miền, nginx và chứng chỉ SSL: mỗi website nhận truy cập cho một hoặc nhiều tên miền và gửi tới một thư mục, một ứng dụng hoặc một project."
    >
      <span v-if="stale" class="stale" role="status">
        <span class="stale-dot" aria-hidden="true" />
        Mất kết nối, đang thử lại…
      </span>
      <BaseButton v-if="sites?.length && !showInstall" @click="cloudflareOpen = true">
        <template #icon><AppIcon name="shield" :size="14" /></template>
        Chỉ nhận từ Cloudflare…
      </BaseButton>
      <BaseButton v-if="server?.installed && !showInstall" variant="primary" @click="creating = true">
        <template #icon><AppIcon name="plus" :size="14" /></template>
        Thêm website
      </BaseButton>
    </PageHeader>

    <div v-if="!sites && error" class="card">
      <EmptyState icon="alert" title="Không tải được danh sách website">
        {{ error }}
        <template #actions>
          <BaseButton @click="poll.refresh()">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Thử lại
          </BaseButton>
        </template>
      </EmptyState>
    </div>

    <!-- nginx is missing: install it first -->
    <div v-else-if="showInstall" class="stack">
      <section class="card intro" aria-labelledby="need-title">
        <AppIcon name="globe" :size="28" />
        <h2 id="need-title" class="empty-title">Cần cài nginx trước</h2>
        <p class="empty-desc">
          Website cần một máy chủ web để nhận truy cập theo tên miền và phục vụ HTTPS. Panel dùng nginx: cài một lần,
          sau đó thêm bao nhiêu website cũng được.
        </p>
        <RouterLink class="intro-link" :to="{ name: 'app-detail', params: { name: 'nginx' } }">
          Xem nginx trong trang Ứng dụng
        </RouterLink>
      </section>
      <ServiceInstall
        v-if="nginx"
        name="nginx"
        :title="nginx.title || 'Nginx'"
        :service="nginx"
        :points="NGINX.points"
        :icon="NGINX.icon"
        @installed="poll.refresh()"
      />
      <AlertBox v-else-if="nginxError" tone="warn">
        {{ nginxError }}
        <RouterLink :to="{ name: 'app-detail', params: { name: 'nginx' } }">Mở Ứng dụng → Nginx</RouterLink>
      </AlertBox>
    </div>

    <template v-else>
      <AlertBox v-if="server && !server.running" tone="warn" class="page-alert">
        nginx đang không chạy: mọi website đều không truy cập được.
        <RouterLink :to="{ name: 'app-detail', params: { name: 'nginx' } }">Mở Ứng dụng → Nginx</RouterLink> để khởi
        động lại và xem nhật ký lỗi.
      </AlertBox>

      <!-- no website yet: explain the flow -->
      <section v-if="sites && sites.length === 0" class="card intro" aria-labelledby="intro-title">
        <AppIcon name="globe" :size="28" />
        <h2 id="intro-title" class="empty-title">Chưa có website nào</h2>
        <p class="empty-desc">Đưa một tên miền lên VPS này chỉ với ba bước:</p>
        <ol class="steps">
          <li>
            <span class="step-num" aria-hidden="true">1</span>
            <span>
              <strong>Trỏ tên miền về VPS</strong> — tại nơi quản lý tên miền, tạo bản ghi
              <template v-if="server?.server_ips.length">
                <template v-for="(ip, i) in server.server_ips" :key="ip">
                  {{ i > 0 ? 'hoặc' : '' }} {{ recordType(ip) }} tới <code>{{ ip }}</code>
                </template>
              </template>
              <template v-else>A tới địa chỉ IP của VPS</template>.
            </span>
          </li>
          <li>
            <span class="step-num" aria-hidden="true">2</span>
            <span>
              <strong>Thêm website</strong> — chọn nơi nhận truy cập: một thư mục (website tĩnh), một ứng dụng đang chạy
              (reverse proxy) hoặc một project.
            </span>
          </li>
          <li>
            <span class="step-num" aria-hidden="true">3</span>
            <span>
              <strong>Bật HTTPS</strong> — xin chứng chỉ Let's Encrypt miễn phí bằng một nút bấm; panel tự gia hạn.
            </span>
          </li>
        </ol>
        <div class="empty-actions">
          <BaseButton variant="primary" @click="creating = true">
            <template #icon><AppIcon name="plus" :size="14" /></template>
            Thêm website
          </BaseButton>
        </div>
      </section>

      <section v-else class="card" aria-label="Danh sách website">
        <div class="table-wrap">
          <!-- explicit roles: below 760px the rows are laid out as cards (display: grid) -->
          <table class="table stable" role="table">
            <thead role="rowgroup">
              <tr role="row">
                <th role="columnheader" scope="col">Website</th>
                <th role="columnheader" scope="col">Loại</th>
                <th role="columnheader" scope="col">Đích</th>
                <th role="columnheader" scope="col">SSL</th>
                <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
              </tr>
            </thead>
            <tbody role="rowgroup">
              <template v-if="sites">
                <tr v-for="s in sites" :key="s.name" role="row">
                  <td role="cell" class="is-name">
                    <RouterLink class="slink" :to="{ name: 'website-detail', params: { name: s.name } }">
                      {{ s.domains[0] || s.name }}
                    </RouterLink>
                    <span v-if="aliases(s)" class="cell-sub" :title="s.domains.slice(1).join(', ')">{{
                      aliases(s)
                    }}</span>
                    <BaseBadge v-if="s.paused_at" class="cf" tone="warn" title="Khách chỉ thấy trang thông báo">Tạm dừng</BaseBadge>
                    <BaseBadge
                      v-if="s.detached_at"
                      class="cf"
                      tone="warn"
                      :title="`Đã gỡ khỏi project ${s.project} nhưng website vẫn còn: mở Quản lý để gắn lại hoặc xóa`"
                      >Đã gỡ khỏi project</BaseBadge
                    >
                    <BaseBadge v-if="s.cloudflare_only" class="cf" tone="neutral" title="Chỉ nhận khách đi qua Cloudflare">Cloudflare</BaseBadge>
                  </td>
                  <td role="cell" class="is-nowrap" data-label="Loại">{{ kindText(s) }}</td>
                  <td role="cell" class="is-mono is-target" data-label="Đích">{{ s.target || '–' }}</td>
                  <td role="cell" data-label="SSL"><SiteSslBadge :site="s" :now="now" /></td>
                  <td role="cell" class="is-action">
                    <div class="actions">
                      <a
                        v-if="s.domains[0]"
                        class="btn btn-secondary btn-sm"
                        :href="siteLink(s)"
                        target="_blank"
                        rel="noopener noreferrer"
                        :aria-label="`Mở ${s.domains[0]} trong thẻ mới`"
                      >
                        <AppIcon name="external" :size="14" />
                        <span class="btn-label">Mở website</span>
                      </a>
                      <RouterLink
                        class="btn btn-secondary btn-sm"
                        :to="{ name: 'website-detail', params: { name: s.name } }"
                        :aria-label="`Quản lý ${s.domains[0] || s.name}`"
                      >
                        <AppIcon name="sliders" :size="14" />
                        <span class="btn-label">Quản lý</span>
                      </RouterLink>
                    </div>
                  </td>
                </tr>
              </template>
              <SkeletonRows v-else :cols="5" :rows="3" />
            </tbody>
          </table>
        </div>
      </section>
    </template>

    <CloudflareDialog :open="cloudflareOpen" :sites="sites ?? []" @close="cloudflareOpen = false" @done="poll.refresh()" />
    <SiteCreateDialog
      :open="creating"
      :server-ips="server?.server_ips ?? []"
      @close="creating = false"
      @done="onDone"
    />
  </div>
</template>

<style scoped>
.cf {
  margin-top: 4px;
}
.slink + .cf {
  margin-left: 8px;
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
  margin-bottom: 16px;
}

/* empty states: nginx missing, no website yet */
.intro {
  display: grid;
  justify-items: center;
  gap: 6px;
  padding: 32px 20px;
  color: var(--text-3);
  text-align: center;
}
.intro .empty-desc {
  max-width: 60ch;
}
.intro-link {
  margin-top: 4px;
  font-size: var(--fs-sm);
}
.steps {
  display: grid;
  gap: 10px;
  max-width: 580px;
  margin: 10px 0 6px;
  padding: 0;
  list-style: none;
  text-align: left;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.steps li {
  display: flex;
  align-items: flex-start;
  gap: 10px;
}
.steps strong {
  color: var(--text);
}
.steps code {
  padding: 1px 5px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--surface-2);
  font-size: var(--fs-xs);
  color: var(--text);
  white-space: nowrap;
}
.step-num {
  flex: none;
  display: grid;
  place-items: center;
  width: 22px;
  height: 22px;
  border-radius: 50%;
  background: var(--accent-soft);
  color: var(--accent);
  font-size: var(--fs-xs);
  font-weight: 700;
}

.slink {
  font-weight: 600;
  color: var(--text);
  text-decoration: none;
  border-radius: 2px;
  overflow-wrap: anywhere;
}
.slink:hover {
  color: var(--accent);
}
.stable .is-target {
  max-width: 320px;
  overflow-wrap: anywhere;
}
.actions {
  display: flex;
  justify-content: flex-end;
  gap: 6px;
}

/* Narrow content column: every site becomes a card instead of a wide row.
   :deep() so the skeleton rows (a child component) fold the same way. */
@container page (max-width: 760px) {
  .stable,
  .stable tbody,
  .stable :deep(td) {
    display: block;
  }
  .stable thead {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
  }
  .stable tbody :deep(tr) {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 10px 12px;
    padding: 14px 16px;
    border-bottom: 1px solid var(--border);
  }
  .stable tbody :deep(tr:last-child) {
    border-bottom: 0;
  }
  .stable tbody tr:not(.skeleton-row):hover td {
    background: transparent;
  }
  .stable :deep(td),
  .stable :deep(td:first-child),
  .stable :deep(td:last-child) {
    width: auto;
    padding: 0;
    border: 0;
    text-align: left;
  }
  .stable td[data-label]::before {
    content: attr(data-label);
    display: block;
    font-family: var(--font-sans);
    font-size: var(--fs-xs);
    color: var(--text-2);
  }
  .stable .is-name {
    grid-column: 1 / -1;
    font-size: var(--fs-md);
  }
  .stable .is-target {
    max-width: none;
  }
  .stable .is-action {
    grid-column: 1 / -1;
  }
  .actions {
    flex-wrap: wrap;
    justify-content: flex-start;
  }
}
</style>
