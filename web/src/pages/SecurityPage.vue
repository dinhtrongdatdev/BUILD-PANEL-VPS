<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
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
import BanDialog from './security/BanDialog.vue'
import FirewallRules from './security/FirewallRules.vue'

const status = shallowRef<FirewallStatus | null>(null)
const loading = ref(false)
const error = ref('')
const unbanning = ref('')
const now = useNow()
/** the caller's address, from the firewall rules: never offered for a ban */
const yourIp = ref('')
const banOpen = ref(false)

async function load(): Promise<void> {
  if (loading.value) return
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
  }
}

onMounted(load)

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
}

async function onBanned(): Promise<void> {
  banOpen.value = false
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
    <PageHeader title="Bảo mật" description="Tường lửa của máy chủ: port mở, ai được vào, và các địa chỉ IP đang bị chặn.">
      <BaseButton :loading="loading && !!status" @click="load">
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
