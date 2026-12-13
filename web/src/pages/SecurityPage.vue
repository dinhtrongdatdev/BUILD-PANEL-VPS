<script setup lang="ts">
import { computed, nextTick, onMounted, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { FirewallRule, FirewallRules as FirewallRulesData, FirewallStatus } from '../api/types'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseCard from '../components/ui/BaseCard.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import { toastError } from '../state/toast'
import AttackersCard from './security/AttackersCard.vue'
import BanDialog from './security/BanDialog.vue'
import BansCard from './security/BansCard.vue'
import FirewallRules from './security/FirewallRules.vue'
import GuardCard from './security/GuardCard.vue'
import { canonicalAddr, displayPrefix } from './security/net'
import { portLabel } from './security/rules'

const route = useRoute()
const router = useRouter()
const status = shallowRef<FirewallStatus | null>(null)
const loading = ref(false)
const error = ref('')
/** the caller's address, from the firewall rules: never offered for a ban */
const yourIp = ref('')
/** the extra "mở thêm port" rules in effect (also while a change waits for confirmation: it is live) */
const extraRules = shallowRef<FirewallRule[]>([])
const banOpen = ref(false)
/** bumped when bans changed outside the attackers card (or on "Làm mới"): it reads its list again */
const attackersKey = ref(0)
/** the same for the banned list */
const bansKey = ref(0)
/** a load was asked for while one was running: run it again afterwards */
let again = false

async function load(): Promise<void> {
  if (loading.value) {
    again = true
    return
  }
  loading.value = true
  try {
    status.value = await api.firewallStatus()
    error.value = ''
  } catch (e) {
    if (isHandled(e)) return
    if (status.value) toastError(e)
    else error.value = errorMessage(e)
  } finally {
    loading.value = false
    if (again) {
      again = false
      void load()
    }
  }
}

function refreshAll(): void {
  void load()
  attackersKey.value++
  bansKey.value++
}

onMounted(load)

// ---- tabs (?tab=attacks|bans; none = firewall) ----

const TABS = [
  { id: 'firewall', label: 'Tường lửa' },
  { id: 'attacks', label: 'Tấn công' },
  { id: 'bans', label: 'IP bị chặn' },
] as const
type TabId = (typeof TABS)[number]['id']

// The older links (/security#tan-cong, /security?ip=…) open "Tấn công" too.
const tab = computed<TabId>(() => {
  const q = String(route.query.tab ?? '')
  const found = TABS.find((t) => t.id === q)?.id
  if (found) return found
  return route.hash === '#tan-cong' || route.query.ip ? 'attacks' : 'firewall'
})

async function select(id: TabId): Promise<void> {
  if (id === tab.value) return
  const { ip: _ip, ...rest } = route.query
  await router.replace({ query: { ...rest, tab: id === 'firewall' ? undefined : id }, hash: '' })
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

// ---- /security?tab=attacks&ip=… (from "Giám sát"): that address's detail ----

const detailIp = ref('')

watch(
  () => route.query.ip,
  (q) => {
    const ip = typeof q === 'string' ? q.trim() : ''
    if (ip) detailIp.value = canonicalAddr(ip) ?? ip
  },
  { immediate: true },
)

// Closed: the address leaves the address bar, so a reload does not reopen it.
watch(detailIp, (ip) => {
  if (ip || route.query.ip === undefined) return
  const { ip: _ip, ...rest } = route.query
  void router.replace({ query: { ...rest, tab: 'attacks' }, hash: '' })
})

const ports = computed(() => {
  const s = status.value
  if (!s) return []
  return [
    ...s.web_ports.map((port) => ({ port, label: 'Web', hint: 'HTTP/HTTPS cho website' })),
    ...s.ssh_ports.map((port) => ({ port, label: 'SSH', hint: 'Đăng nhập từ xa' })),
    ...(s.panel_port ? [{ port: s.panel_port, label: 'Panel', hint: 'Bảng điều khiển này' }] : []),
    ...extraRules.value.map((r) => ({
      port: portLabel(r),
      label: r.proto.toUpperCase(),
      hint: [r.source ? `chỉ từ ${displayPrefix(r.source)}` : 'mọi IP', r.comment].filter(Boolean).join(' · '),
    })),
  ]
})

function onRules(r: FirewallRulesData): void {
  yourIp.value = r.your_ip
  extraRules.value = r.extra
}

function onBanned(): void {
  banOpen.value = false
  attackersKey.value++
  bansKey.value++
}
</script>

<template>
  <div class="page">
    <PageHeader title="Bảo mật" description="Tường lửa của máy chủ: port mở, ai được vào, ai đang tấn công và các địa chỉ IP đang bị chặn.">
      <BaseButton :loading="loading && !!status" @click="refreshAll">
        <template #icon><AppIcon name="refresh" :size="14" /></template>
        Làm mới
      </BaseButton>
      <BaseButton variant="primary" @click="banOpen = true">
        <template #icon><AppIcon name="ban" :size="14" /></template>
        Chặn IP
      </BaseButton>
    </PageHeader>

    <div v-if="!status && error" class="card">
      <EmptyState icon="alert" title="Không tải được trạng thái tường lửa">
        {{ error }}
        <template #actions>
          <BaseButton @click="load">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Thử lại
          </BaseButton>
        </template>
      </EmptyState>
    </div>

    <template v-else>
      <div ref="tablist" class="tabs" role="tablist" aria-label="Bảo mật" @keydown="onKeydown">
        <button
          v-for="t in TABS"
          :id="`sectab-${t.id}`"
          :key="t.id"
          type="button"
          class="tab"
          role="tab"
          :aria-selected="tab === t.id"
          :aria-controls="`secpanel-${t.id}`"
          :tabindex="tab === t.id ? 0 : -1"
          @click="select(t.id)"
        >
          {{ t.label }}
        </button>
      </div>

      <!-- all kept mounted (v-show): the rules give the caller's address that
           the attackers and ban dialogs refuse to ban, and an edited rule
           survives a look at another tab -->
      <div v-show="tab === 'firewall'" id="secpanel-firewall" role="tabpanel" aria-labelledby="sectab-firewall">
        <div class="stack">
          <BaseCard title="Tường lửa">
            <template v-if="status" #actions>
              <BaseBadge :tone="status.active ? 'ok' : 'danger'">
                <AppIcon :name="status.active ? 'check-circle' : 'alert'" :size="14" />
                {{ status.active ? 'Đang bật' : 'Chưa bật' }}
              </BaseBadge>
            </template>

            <template v-if="status">
              <p class="fw-lead">
                {{
                  status.active
                    ? 'Chỉ các cổng dưới đây được mở ra Internet, mọi kết nối khác đều bị từ chối.'
                    : 'Tường lửa chưa hoạt động: máy chủ không được lọc kết nối. Danh sách dưới đây là các cổng sẽ được mở khi bật.'
                }}
              </p>
              <ul v-if="ports.length" class="ports" aria-label="Cổng đang mở">
                <li v-for="p in ports" :key="`${p.label}-${p.port}-${p.hint}`" class="port">
                  <span class="port-num">{{ p.port }}</span>
                  <span class="port-text">
                    <span class="port-label">{{ p.label }}</span>
                    <span class="port-hint">{{ p.hint }}</span>
                  </span>
                </li>
              </ul>
              <p v-else class="fw-none">Không có cổng nào được mở.</p>
            </template>
            <div v-else class="skeleton-stack">
              <SkeletonBlock width="60%" />
              <SkeletonBlock width="320px" height="44px" />
            </div>
          </BaseCard>

          <FirewallRules @changed="load" @loaded="onRules" />
        </div>
      </div>

      <div v-show="tab === 'attacks'" id="secpanel-attacks" role="tabpanel" aria-labelledby="sectab-attacks">
        <div class="stack">
          <AttackersCard v-model:detail="detailIp" :your-ip="yourIp" :refresh-key="attackersKey" @changed="bansKey++" />
          <GuardCard />
        </div>
      </div>

      <div v-show="tab === 'bans'" id="secpanel-bans" role="tabpanel" aria-labelledby="sectab-bans">
        <BansCard :refresh-key="bansKey" @changed="attackersKey++" />
      </div>
    </template>

    <BanDialog :open="banOpen" :your-ip="yourIp" @close="banOpen = false" @banned="onBanned" />
  </div>
</template>

<style scoped>
.fw-lead {
  margin: 0 0 12px;
  color: var(--text-2);
}
.fw-none {
  margin: 0;
  color: var(--text-2);
}
.ports {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.port {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 7px 12px 7px 8px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--surface-2);
}
.port-num {
  min-width: 52px;
  padding: 3px 8px;
  border-radius: var(--radius-sm);
  background: var(--surface);
  border: 1px solid var(--border);
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  font-weight: 600;
  text-align: center;
  font-variant-numeric: tabular-nums;
}
.port-text {
  display: grid;
  line-height: 1.3;
}
.port-label {
  font-size: var(--fs-sm);
  font-weight: 600;
}
.port-hint {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
</style>
