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
import SiteSslBadge from '../websites/SiteSslBadge.vue'
import { siteLink } from '../websites/shared'

// "Tên miền" of a project: the websites (nginx) that send their traffic to
// it, and "Gắn tên miền" to add one (the create dialog with the kind and the
// project chosen already).
const props = defineProps<{ project: string; port: number }>()
const emit = defineEmits<{ attached: [] }>()

const router = useRouter()
const all = shallowRef<Site[] | null>(null)
const server = shallowRef<WebServer | null>(null)
const error = ref('')
const creating = ref(false)
const now = useNow(60_000)

const poll = usePolling(async (signal) => {
  try {
    const r = await api.sites({ signal })
    all.value = r.sites
    server.value = r.server
    error.value = ''
  } catch (e) {
    if (!isHandled(e) && !all.value) error.value = errorMessage(e)
  }
}, 15_000)

const sites = computed(() => (all.value ?? []).filter((s) => s.kind === 'project' && s.project === props.project))
const installed = computed(() => !!server.value?.installed)

function onDone(site: Site, ssl: boolean): void {
  creating.value = false
  toast.success(`Đã gắn ${site.domains[0] ?? site.name} vào project ${props.project}`)
  if (ssl) {
    void router.push({ name: 'website-detail', params: { name: site.name }, query: { tab: 'ssl', issue: '1' } })
  } else {
    emit('attached')
    poll.refresh()
  }
}
</script>

<template>
  <BaseCard title="Tên miền" subtitle="Truy cập project qua tên miền, có HTTPS, nhờ nginx">
    <template v-if="installed" #actions>
      <BaseButton size="sm" @click="creating = true">
        <template #icon><AppIcon name="plus" :size="14" /></template>
        Gắn tên miền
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
        <BaseButton variant="primary" size="sm" @click="creating = true">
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
            <span v-if="s.domains.length > 1" class="dom-more" :title="s.domains.slice(1).join(', ')">
              +{{ s.domains.length - 1 }} tên miền khác
            </span>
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
            <span class="btn-label">Mở site</span>
          </a>
        </li>
      </ul>

      <AlertBox v-if="installed && server && !server.running" tone="warn">
        nginx đang không chạy: các tên miền này không truy cập được.
        <RouterLink :to="{ name: 'app-detail', params: { name: 'nginx' } }">Mở Ứng dụng → Nginx</RouterLink>
      </AlertBox>
    </div>

    <SiteCreateDialog
      :open="creating"
      :server-ips="server?.server_ips ?? []"
      :preset="{ kind: 'project', project }"
      @close="creating = false"
      @done="onDone"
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
  font-size: var(--fs-xs);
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
