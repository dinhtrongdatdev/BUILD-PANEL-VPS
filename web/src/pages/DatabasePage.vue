<script setup lang="ts">
import { computed, nextTick, onMounted, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { ServiceInfo, ServiceName } from '../api/types'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import MariaDbTab from './database/MariaDbTab.vue'
import RedisTab from './database/RedisTab.vue'
import ServiceInstall from './database/ServiceInstall.vue'

// "Cơ sở dữ liệu": MariaDB and Redis, one tab each (?tab=redis). A service
// that is not installed shows what installing does and the install button.
interface TabDef {
  id: ServiceName
  label: string
  points: string[]
}

const TABS: TabDef[] = [
  {
    id: 'mariadb',
    label: 'MariaDB',
    points: [
      'Cài bản MariaDB LTS bạn chọn bên dưới, từ kho chính thức của MariaDB.',
      'Chỉ nghe trên 127.0.0.1: ứng dụng trên VPS kết nối được, bên ngoài thì không.',
      'Tài khoản root chỉ đăng nhập được bằng user root của máy chủ, không dùng mật khẩu.',
      'Xoá user ẩn danh và database test có sẵn.',
      'Tự tối ưu bộ nhớ và số kết nối theo RAM, CPU của VPS này.',
    ],
  },
  {
    id: 'redis',
    label: 'Redis',
    points: [
      'Cài bản Redis ổn định mới nhất từ kho chính thức packages.redis.io (có kiểm tra khoá ký).',
      'Chỉ nghe trên 127.0.0.1: ứng dụng trên VPS kết nối được, bên ngoài thì không.',
      'Bật mật khẩu ngay từ đầu (panel tự sinh).',
      'Đặt giới hạn bộ nhớ vừa với RAM của VPS.',
      'Tự động cài các bản cập nhật bảo mật.',
    ],
  },
]

const route = useRoute()
const router = useRouter()

const tab = computed<ServiceName>(() => (route.query.tab === 'redis' ? 'redis' : 'mariadb'))
const current = computed(() => TABS.find((t) => t.id === tab.value) ?? TABS[0])

function select(id: ServiceName): void {
  if (id === tab.value) return
  void router.replace({ query: { ...route.query, tab: id === 'mariadb' ? undefined : id } })
}

const services = shallowRef<ServiceInfo[] | null>(null)
const error = ref('')
const loading = ref(false)

async function loadServices(): Promise<void> {
  loading.value = true
  try {
    services.value = await api.services()
    error.value = ''
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
}

onMounted(loadServices)
// another tab: its service may have been installed (or started installing) meanwhile
watch(tab, () => void loadServices())

const service = computed(() => services.value?.find((s) => s.name === tab.value) ?? null)
/** bumped so a service's tab starts over after an install */
const generation = ref(0)

/** The tab found the service gone (removed outside the panel): show the install card. */
function onMissing(name: ServiceName): void {
  if (services.value) services.value = services.value.map((s) => (s.name === name ? { ...s, installed: false } : s))
}

function onInstalled(): void {
  generation.value++
  void loadServices()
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
  select(TABS[next].id)
  await nextTick()
  tablist.value?.querySelector<HTMLElement>('[aria-selected="true"]')?.focus()
}
</script>

<template>
  <div class="page">
    <PageHeader
      title="Cơ sở dữ liệu"
      description="MariaDB và Redis cho các ứng dụng trên VPS này. Cả hai chỉ nghe trên 127.0.0.1."
    />

    <div ref="tablist" class="tabs" role="tablist" aria-label="Dịch vụ" @keydown="onKeydown">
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
      <div v-if="!services && error" class="card">
        <EmptyState icon="alert" title="Không tải được danh sách dịch vụ">
          {{ error }}
          <template #actions>
            <BaseButton :loading="loading" @click="loadServices">
              <template #icon><AppIcon name="refresh" :size="14" /></template>
              Thử lại
            </BaseButton>
          </template>
        </EmptyState>
      </div>

      <div v-else-if="!services" class="card card-pad skeleton-stack" aria-hidden="true">
        <SkeletonBlock width="35%" />
        <SkeletonBlock v-for="i in 3" :key="i" :width="`${80 - i * 12}%`" />
      </div>

      <ServiceInstall
        v-else-if="!service?.installed"
        :key="`install-${tab}-${generation}`"
        :name="tab"
        :title="current.label"
        :service="service"
        :points="current.points"
        @installed="onInstalled"
      />

      <MariaDbTab
        v-else-if="tab === 'mariadb'"
        :key="`mariadb-${generation}`"
        :service="service"
        @missing="onMissing('mariadb')"
        @changed="loadServices"
      />
      <RedisTab v-else :key="`redis-${generation}`" @missing="onMissing('redis')" />
    </div>
  </div>
</template>
