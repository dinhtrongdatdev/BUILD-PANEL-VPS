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

// The body of "Lưu lượng", tab "Tấn công 24h": who is guessing passwords or probing,
// and whether the firewall is keeping up — a card of counts, then the busiest
// addresses. An address can be banned from here; its detail, the full list and
// unbanning live on "Bảo mật", tab "Tấn công".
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

const securityRoute = (ip?: string) => ({ name: 'security', query: ip ? { tab: 'attacks', ip } : { tab: 'attacks' } })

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
  <div class="stack">
    <BaseCard title="Thống kê 24 giờ" subtitle="Đăng nhập sai và dò quét vào panel, SSH trong 24 giờ qua">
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
          khởi động lại SSH. Hãy đăng nhập thử bằng key thành công trước khi tắt mật khẩu, để không tự khóa mình ở
          ngoài.
        </AlertBox>
      </div>
    </BaseCard>

    <BaseCard title="Địa chỉ tấn công nhiều nhất" subtitle="Bấm vào một địa chỉ để xem chi tiết trong trang Bảo mật" flush>
      <template #actions>
        <RouterLink class="btn btn-secondary btn-sm" :to="securityRoute()">
          <span class="btn-label">Xem tất cả</span>
          <span class="sr-only">địa chỉ tấn công trong trang Bảo mật</span>
          <AppIcon name="chevron-right" :size="14" />
        </RouterLink>
      </template>

      <div v-if="attacks.top.length" class="table-wrap">
        <table role="table" class="table folds">
          <thead role="rowgroup">
            <tr role="row">
              <th role="columnheader" scope="col">Địa chỉ IP</th>
              <th role="columnheader" scope="col" class="is-num">Panel</th>
              <th role="columnheader" scope="col" class="is-num">SSH</th>
              <th role="columnheader" scope="col" class="is-num">Dò đường dẫn</th>
              <th role="columnheader" scope="col">Lần cuối</th>
              <th role="columnheader" scope="col" class="is-action">Trạng thái</th>
            </tr>
          </thead>
          <tbody role="rowgroup">
            <tr role="row" v-for="a in attacks.top" :key="a.ip">
              <td role="cell" class="is-mono is-strong">
                <RouterLink class="ip-link" :to="securityRoute(a.ip)" :title="`Xem chi tiết ${a.ip}`">
                  {{ a.ip }}
                </RouterLink>
              </td>
              <td role="cell" class="is-num" data-label="Panel">{{ num(a.panel) }}</td>
              <td role="cell" class="is-num" data-label="SSH">{{ num(a.ssh) }}</td>
              <td role="cell" class="is-num" data-label="Dò đường dẫn">{{ num(a.probes) }}</td>
              <td role="cell" class="is-nowrap" data-label="Lần cuối">
                {{ timeAgo(Math.min(a.last_seen, now), now) }}
                <span class="cell-sub">{{ dateTime(a.last_seen) }}</span>
              </td>
              <td role="cell" class="is-action">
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
    </BaseCard>

    <BanManyDialog :open="banOpen" :ips="banIps" @close="banOpen = false" @done="onBanned" />
  </div>
</template>

<style scoped>
.attack-body {
  display: grid;
  gap: 14px;
}
/* every row, also one that wrapped on a narrow screen, fills the width */
.stats {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  margin: 0;
}
.stat {
  flex: 1 1 150px;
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
.ip-link {
  border-radius: 2px;
  color: inherit;
  text-decoration: none;
}
.ip-link:hover {
  color: var(--accent);
}
</style>
