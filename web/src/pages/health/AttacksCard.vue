<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Attacks } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import type { IconName } from '../../components/ui/icons'
import { dateTime, num, timeAgo } from '../../utils/format'
import BanManyDialog from '../security/BanManyDialog.vue'

// "Tấn công (24 giờ)": who is guessing passwords or probing, and whether the
// firewall is keeping up. An address can be banned from here; its detail,
// the full list and unbanning live on "Bảo mật" (card "Địa chỉ tấn công").
const props = defineProps<{ attacks: Attacks; now: number }>()
/** a ban was added: the summary is out of date */
const emit = defineEmits<{ changed: [] }>()

const banIps = ref<string[]>([])
const banOpen = ref(false)

function ban(ip: string): void {
  banIps.value = [ip]
  banOpen.value = true
}

function onBanned(): void {
  banOpen.value = false
  emit('changed')
}

const securityRoute = (ip?: string) => ({ name: 'security', query: ip ? { ip } : {}, hash: '#tan-cong' })

const stats = computed<{ label: string; icon: IconName; value: number; sub?: string }[]>(() => {
  const a = props.attacks
  return [
    { label: 'Đăng nhập panel sai', icon: 'lock', value: a.panel_fails },
    { label: 'Kết nối SSH thất bại', icon: 'terminal', value: a.ssh_fails },
    { label: 'Dò đường dẫn', icon: 'search', value: a.probes, sub: 'Truy cập địa chỉ không tồn tại' },
    { label: 'IP đang bị chặn', icon: 'ban', value: a.bans, sub: 'Hiện tại' },
    { label: 'Bị chặn mới', icon: 'shield', value: a.new_bans },
  ]
})
</script>

<template>
  <BaseCard title="Tấn công (24 giờ)" subtitle="Đăng nhập sai và dò quét vào panel, SSH trong 24 giờ qua" flush>
    <template #actions>
      <RouterLink class="btn btn-secondary btn-sm" :to="{ name: 'security' }">
        <span class="btn-label">Xem chi tiết</span>
        <span class="sr-only">trong trang Bảo mật</span>
        <AppIcon name="chevron-right" :size="14" />
      </RouterLink>
    </template>

    <div class="attack-body">
      <dl class="stats">
        <div v-for="s in stats" :key="s.label" class="stat">
          <dt><AppIcon :name="s.icon" :size="14" />{{ s.label }}</dt>
          <dd class="stat-value">{{ num(s.value) }}</dd>
          <dd v-if="s.sub" class="stat-sub">{{ s.sub }}</dd>
        </div>
      </dl>

      <AlertBox v-if="attacks.ssh_password_auth" tone="warn">
        <strong>SSH đang cho đăng nhập bằng mật khẩu</strong>, nên vẫn có thể bị dò mật khẩu. Nên chuyển sang đăng
        nhập bằng SSH key, rồi đặt <code>PasswordAuthentication no</code> trong <code>/etc/ssh/sshd_config</code> và
        khởi động lại SSH. Hãy đăng nhập thử bằng key thành công trước khi tắt mật khẩu, để không tự khóa mình ở ngoài.
      </AlertBox>
    </div>

    <div class="top-head">
      <h3 class="top-title">Địa chỉ tấn công nhiều nhất</h3>
      <RouterLink class="top-all" :to="securityRoute()">
        Xem tất cả<span class="sr-only"> địa chỉ tấn công</span>
        <AppIcon name="chevron-right" :size="14" />
      </RouterLink>
    </div>
    <div v-if="attacks.top.length" class="table-wrap">
      <table class="table">
        <thead>
          <tr>
            <th scope="col">Địa chỉ IP</th>
            <th scope="col" class="is-num">Panel</th>
            <th scope="col" class="is-num">SSH</th>
            <th scope="col" class="is-num">Dò đường dẫn</th>
            <th scope="col">Lần cuối</th>
            <th scope="col" class="is-action">Trạng thái</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="a in attacks.top" :key="a.ip">
            <td class="is-mono is-strong">
              <RouterLink class="ip-link" :to="securityRoute(a.ip)" :title="`Xem chi tiết ${a.ip}`">
                {{ a.ip }}
              </RouterLink>
            </td>
            <td class="is-num">{{ num(a.panel) }}</td>
            <td class="is-num">{{ num(a.ssh) }}</td>
            <td class="is-num">{{ num(a.probes) }}</td>
            <td class="is-nowrap">
              {{ timeAgo(Math.min(a.last_seen, now), now) }}
              <span class="cell-sub">{{ dateTime(a.last_seen) }}</span>
            </td>
            <td class="is-action">
              <BaseBadge v-if="a.banned" tone="danger">
                <AppIcon name="ban" :size="13" />
                Đang chặn
              </BaseBadge>
              <BaseButton v-else size="sm" @click="ban(a.ip)">
                <template #icon><AppIcon name="ban" :size="14" /></template>
                Chặn<span class="sr-only"> {{ a.ip }}</span>
              </BaseButton>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <EmptyState v-else icon="shield" title="Không có địa chỉ nào tấn công">
      Trong 24 giờ qua không có lần đăng nhập sai hay dò quét nào.
    </EmptyState>

    <BanManyDialog :open="banOpen" :ips="banIps" @close="banOpen = false" @done="onBanned" />
  </BaseCard>
</template>

<style scoped>
.attack-body {
  display: grid;
  gap: 14px;
  padding: 16px;
}
.stats {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 150px), 1fr));
  gap: 10px;
  margin: 0;
}
.stat {
  min-width: 0;
  padding: 10px 12px;
  border-radius: var(--radius);
  background: var(--surface-2);
}
.stat dt {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: var(--fs-xs);
  font-weight: 500;
  color: var(--text-2);
}
.stat dt .icon {
  flex: none;
}
.stat-value {
  margin: 3px 0 0;
  font-size: var(--fs-xl);
  font-weight: 600;
  line-height: 1.2;
  font-variant-numeric: tabular-nums;
}
.stat-sub {
  margin: 1px 0 0;
  font-size: var(--fs-xs);
  color: var(--text-3);
}
.attack-body :deep(code) {
  padding: 0 3px;
  border-radius: var(--radius-sm);
  background: var(--surface);
  font-size: 0.95em;
  overflow-wrap: anywhere;
}
.top-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 4px 12px;
  padding: 10px 16px;
  border-top: 1px solid var(--border);
}
.top-title {
  font-size: var(--fs-sm);
  font-weight: 600;
}
.top-all {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  border-radius: 2px;
  color: var(--accent);
  font-size: var(--fs-sm);
  font-weight: 500;
  text-decoration: none;
}
.top-all:hover {
  text-decoration: underline;
  text-underline-offset: 2px;
}
.ip-link {
  border-radius: 2px;
  color: inherit;
  text-decoration: none;
}
.ip-link:hover {
  color: var(--accent);
  text-decoration: underline;
  text-underline-offset: 2px;
}
</style>
