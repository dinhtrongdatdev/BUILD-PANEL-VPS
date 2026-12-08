<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Job, RedisStatus, ServiceInfo } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { usePolling } from '../../composables/usePolling'
import { fromMB } from '../../utils/format'
import MariaDbUpgrade from '../database/MariaDbUpgrade.vue'
import RedisConnection from '../database/RedisConnection.vue'
import ServiceControls from '../database/ServiceControls.vue'
import AppUninstall from './AppUninstall.vue'
import { appTitle, isServiceUp, serviceState } from './catalog'
import RedisUsers from './RedisUsers.vue'
import ServiceBootSwitch from './ServiceBootSwitch.vue'

// "Tổng quan" of an installed app: its state and controls, start at boot,
// what comes with it (MariaDB: upgrade and the databases page; Redis: the
// connection settings and password, the projects' own users), and uninstalling.
const props = defineProps<{ service: ServiceInfo; busy: boolean }>()
const emit = defineEmits<{
  changed: []
  enabled: [enabled: boolean]
  /** a job was started here (upgrade, uninstall): the page shows its log */
  started: [job: Job]
}>()

const title = computed(() => appTitle(props.service))
const state = computed(() => serviceState(props.service))
const up = computed(() => isServiceUp(props.service.state))
const isMariaDb = computed(() => props.service.name === 'mariadb')
const isRedis = computed(() => props.service.name === 'redis')
/** MariaDB's uninstall card sits beside its database card; Redis has two cards on that row already */
const uninstallSpan = computed(() => (isMariaDb.value ? 'span-5' : 'span-12'))

// ---- Redis: connection and password ----
const redis = shallowRef<RedisStatus | null>(null)
const redisError = ref('')

const redisPoll = usePolling(async (signal) => {
  if (!isRedis.value) return
  try {
    const s = await api.redis({ signal })
    redis.value = s
    redisError.value = ''
  } catch (e) {
    if (!isHandled(e) && !redis.value) redisError.value = errorMessage(e)
  }
}, 10_000)
</script>

<template>
  <div class="stack">
    <BaseCard title="Trạng thái">
      <template #actions>
        <ServiceControls
          :name="service.name"
          :title="title"
          :running="up"
          :disabled="busy"
          @done="emit('changed')"
        />
      </template>

      <dl class="facts">
        <div>
          <dt>Trạng thái</dt>
          <dd>
            <BaseBadge :tone="state.tone">
              <span class="state-dot" aria-hidden="true" />
              {{ state.label }}
            </BaseBadge>
          </dd>
        </div>
        <div>
          <dt>Phiên bản</dt>
          <dd>
            {{ service.series || service.version || '–' }}
            <span v-if="service.series && service.version && service.version !== service.series" class="fact-sub">
              ({{ service.version }})
            </span>
          </dd>
        </div>
        <div>
          <dt>RAM đang dùng</dt>
          <dd>{{ up ? fromMB(service.memory_mb) : '–' }}</dd>
        </div>
        <div>
          <dt>Tự chạy khi khởi động</dt>
          <dd>{{ service.enabled ? 'Có' : 'Không' }}</dd>
        </div>
        <div class="is-wide">
          <dt>Địa chỉ</dt>
          <dd class="is-mono">{{ service.listen || '–' }}</dd>
        </div>
        <div class="is-wide">
          <dt>Thư mục dữ liệu</dt>
          <dd class="is-mono">{{ service.data_dir || '–' }}</dd>
        </div>
      </dl>
      <p v-if="service.source" class="source">Nguồn cài đặt: {{ service.source }}</p>

      <div class="boot-row">
        <ServiceBootSwitch
          :name="service.name"
          :title="title"
          :enabled="service.enabled"
          :disabled="busy"
          @changed="emit('enabled', $event)"
        />
      </div>

      <MariaDbUpgrade
        v-if="isMariaDb"
        class="upgrade"
        inset
        :service="service"
        :disabled="busy"
        @started="emit('started', $event)"
      />
    </BaseCard>

    <div class="grid">
      <BaseCard
        v-if="isMariaDb"
        class="span-7"
        title="Database"
        subtitle="Database và user cho ứng dụng, sao lưu hằng ngày, khôi phục, nhập file .sql."
      >
        <p class="side-text">
          MariaDB chỉ nghe trên <code>{{ service.listen || '127.0.0.1:3306' }}</code>: ứng dụng trên VPS này kết nối
          được, bên ngoài thì không. Mỗi database nên có một user riêng chỉ có quyền trên nó.
        </p>
        <div class="side-actions">
          <RouterLink class="btn btn-primary btn-sm" :to="{ name: 'database' }">
            <AppIcon name="database" :size="14" />
            <span class="btn-label">Quản lý database</span>
          </RouterLink>
          <RouterLink class="btn btn-secondary btn-sm" :to="{ query: { tab: 'database' } }" replace>
            <span class="btn-label">Mở tab Database</span>
          </RouterLink>
        </div>
      </BaseCard>

      <template v-else-if="isRedis">
        <RedisConnection
          v-if="redis"
          class="span-7"
          title="Kết nối & mật khẩu"
          :status="redis"
          @updated="redis = $event"
        />
        <section v-else-if="redisError" class="card span-7">
          <EmptyState icon="alert" title="Không tải được thông tin kết nối">
            {{ redisError }}
            <template #actions>
              <BaseButton @click="redisPoll.refresh()">Thử lại</BaseButton>
            </template>
          </EmptyState>
        </section>
        <div v-else class="card card-pad skeleton-stack span-7" aria-hidden="true">
          <SkeletonBlock width="30%" />
          <SkeletonBlock height="36px" />
          <SkeletonBlock height="36px" />
        </div>
        <RedisUsers class="span-5" :password-enabled="redis ? redis.password_enabled : null" />
      </template>

      <AppUninstall
        :class="uninstallSpan"
        :service="service"
        :disabled="busy"
        @started="emit('started', $event)"
      />
    </div>
  </div>
</template>

<style scoped>
.facts {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(160px, 1fr));
  gap: 14px 20px;
  margin: 0;
}
.facts > div {
  min-width: 0;
}
.facts > .is-wide {
  grid-column: span 2;
}
.facts dt {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.facts dd {
  margin: 2px 0 0;
  font-size: var(--fs-lg);
  font-weight: 600;
  line-height: 1.3;
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}
.facts dd.is-mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  font-weight: 500;
  line-height: 1.6;
}
.fact-sub {
  font-size: var(--fs-sm);
  font-weight: 400;
  color: var(--text-2);
}
.state-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}
.source {
  margin-top: 12px;
  font-size: var(--fs-xs);
  color: var(--text-3);
  overflow-wrap: anywhere;
}
.boot-row {
  margin-top: 14px;
  padding-top: 14px;
  border-top: 1px solid var(--border);
}
.upgrade {
  margin-top: 14px;
}
.side-text {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.side-text code {
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  color: var(--text);
}
.side-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 14px;
}

@container page (max-width: 400px) {
  .facts > .is-wide {
    grid-column: auto;
  }
}
</style>
