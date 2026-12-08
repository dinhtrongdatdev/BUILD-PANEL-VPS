<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { Ban, FirewallRules as FirewallRulesData, FirewallStatus } from '../api/types'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseCard from '../components/ui/BaseCard.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SkeletonBlock from '../components/ui/SkeletonBlock.vue'
import SkeletonRows from '../components/ui/SkeletonRows.vue'
import { useNow } from '../composables/useNow'
import { confirmDialog } from '../state/confirm'
import { toast, toastError } from '../state/toast'
import { dateTime, timeLeft } from '../utils/format'
import AttackersCard from './security/AttackersCard.vue'
import BanDialog from './security/BanDialog.vue'
import FirewallRules from './security/FirewallRules.vue'
import { canonicalAddr } from './security/net'

const route = useRoute()
const router = useRouter()
const status = shallowRef<FirewallStatus | null>(null)
const loading = ref(false)
const error = ref('')
const unbanning = ref('')
const now = useNow()
/** the caller's address, from the firewall rules: never offered for a ban */
const yourIp = ref('')
const banOpen = ref(false)
/** bumped when bans changed outside the attackers card (or on "Làm mới"): it reads its list again */
const attackersKey = ref(0)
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
    void keepCardInView()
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
}

onMounted(load)

// ---- /security?ip=…#tan-cong (from "Giám sát"): that address's detail ----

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
  const query = { ...route.query }
  delete query.ip
  void router.replace({ query, hash: '#tan-cong' })
})

// ---- /security#tan-cong ----
// The router scrolled to the card before the cards above it had loaded; it
// is put back in view as they grow, until the user scrolls or acts himself.

const STOP_FOLLOWING = ['wheel', 'touchstart', 'keydown', 'pointerdown'] as const
let following = route.hash === '#tan-cong'
let followTimer: number | undefined

function stopFollowing(): void {
  following = false
  window.clearTimeout(followTimer)
  for (const ev of STOP_FOLLOWING) window.removeEventListener(ev, stopFollowing, true)
}

async function keepCardInView(): Promise<void> {
  if (!following) return
  await nextTick()
  if (following) document.getElementById('tan-cong')?.scrollIntoView({ block: 'start' })
}

onMounted(() => {
  if (!following) return
  for (const ev of STOP_FOLLOWING) window.addEventListener(ev, stopFollowing, { capture: true, passive: true })
  followTimer = window.setTimeout(stopFollowing, 10_000)
})
onBeforeUnmount(stopFollowing)

const ports = computed(() => {
  const s = status.value
  if (!s) return []
  return [
    ...s.web_ports.map((port) => ({ port, label: 'Web', hint: 'HTTP/HTTPS cho website' })),
    ...s.ssh_ports.map((port) => ({ port, label: 'SSH', hint: 'Đăng nhập từ xa' })),
    ...(s.panel_port ? [{ port: s.panel_port, label: 'Panel', hint: 'Bảng điều khiển này' }] : []),
  ]
})

function onRules(r: FirewallRulesData): void {
  yourIp.value = r.your_ip
  void keepCardInView()
}

async function onBanned(): Promise<void> {
  banOpen.value = false
  attackersKey.value++
  await load()
}

async function unban(ban: Ban): Promise<void> {
  const ok = await confirmDialog({
    title: 'Gỡ chặn địa chỉ IP',
    message: `Gỡ chặn ${ban.ip}? Địa chỉ này sẽ kết nối lại được tới máy chủ.`,
    confirmText: 'Gỡ chặn',
  })
  if (!ok) return
  unbanning.value = ban.ip
  try {
    await api.firewallUnban(ban.ip)
    toast.success(`Đã gỡ chặn ${ban.ip}`)
    attackersKey.value++
    await load()
  } catch (e) {
    toastError(e)
  } finally {
    unbanning.value = ''
  }
}
</script>

<template>
  <div class="page">
    <PageHeader title="Bảo mật" description="Tường lửa của máy chủ: port mở, ai được vào, ai đang tấn công và các địa chỉ IP đang bị chặn.">
      <BaseButton :loading="loading && !!status" @click="refreshAll">
        <template #icon><AppIcon name="refresh" :size="14" /></template>
        Làm mới
      </BaseButton>
    </PageHeader>

    <div v-if="!status && error" class="card">
      <EmptyState icon="alert" title="Không tải được trạng thái tường lửa">
        {{ error }}
        <template #actions><BaseButton @click="load">Thử lại</BaseButton></template>
      </EmptyState>
    </div>

    <div v-else class="stack">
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
            <li v-for="p in ports" :key="`${p.label}-${p.port}`" class="port">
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

      <AttackersCard v-model:detail="detailIp" :your-ip="yourIp" :refresh-key="attackersKey" @changed="load" />

      <BaseCard title="IP đang bị chặn" :subtitle="status ? `${status.bans.length} địa chỉ` : undefined" flush>
        <template #actions>
          <BaseButton size="sm" @click="banOpen = true">
            <template #icon><AppIcon name="ban" :size="14" /></template>
            Chặn IP
          </BaseButton>
        </template>
        <div v-if="!status || status.bans.length" class="table-wrap">
          <table class="table">
            <thead>
              <tr>
                <th scope="col">Địa chỉ IP</th>
                <th scope="col">Lý do</th>
                <th scope="col">Hết hạn</th>
                <th scope="col" class="is-num">Số lần</th>
                <th scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
              </tr>
            </thead>
            <tbody>
              <template v-if="status">
                <tr v-for="b in status.bans" :key="b.ip">
                  <td class="is-mono is-strong">{{ b.ip }}</td>
                  <td>{{ b.reason || '–' }}</td>
                  <td>
                    <template v-if="b.until > 0">
                      {{ dateTime(b.until) }}
                      <span class="cell-sub">{{ timeLeft(b.until, now) }}</span>
                    </template>
                    <template v-else>Vĩnh viễn</template>
                  </td>
                  <td class="is-num">{{ b.count }}</td>
                  <td class="is-action">
                    <BaseButton size="sm" :loading="unbanning === b.ip" :disabled="!!unbanning && unbanning !== b.ip" @click="unban(b)">
                      Gỡ chặn
                    </BaseButton>
                  </td>
                </tr>
              </template>
              <SkeletonRows v-else :cols="5" :rows="4" />
            </tbody>
          </table>
        </div>
        <EmptyState v-else icon="shield" title="Không có IP nào đang bị chặn">
          Các địa chỉ dò mật khẩu hoặc quét cổng sẽ tự động xuất hiện ở đây.
        </EmptyState>
      </BaseCard>
    </div>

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
