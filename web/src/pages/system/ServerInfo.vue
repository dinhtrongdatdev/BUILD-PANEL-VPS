<script setup lang="ts">
import { ref, shallowRef } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Overview } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { usePolling } from '../../composables/usePolling'
import { bytes, dateTime, duration, fromMB, num, pct, rate } from '../../utils/format'
import HistoryCharts from '../health/HistoryCharts.vue'
import SwapDialog from './SwapDialog.vue'

// "Hệ thống", tab "Thông tin máy chủ": the hardware, what is using it right
// now, and the charts of the server over time.
const overview = shallowRef<Overview | null>(null)
const error = ref('')
const swapOpen = ref(false)

const poll = usePolling(async (signal) => {
  try {
    overview.value = await api.overview({ signal })
    error.value = ''
  } catch (e) {
    if (!isHandled(e) && !overview.value) error.value = errorMessage(e)
  }
}, 3000)
</script>

<template>
  <div v-if="!overview && error" class="card">
    <EmptyState icon="alert" title="Không tải được thông tin máy chủ">
      {{ error }}
      <template #actions><BaseButton @click="poll.refresh()">Thử lại</BaseButton></template>
    </EmptyState>
  </div>
  <div v-else class="stack">
    <div v-if="overview" class="grid info">
      <!-- Host -->
      <BaseCard class="span-5 is-fill" title="Máy chủ" subtitle="Phần cứng và hệ điều hành">
        <dl class="kv">
          <div><dt>Tên máy</dt><dd>{{ overview.host.hostname }}</dd></div>
          <div><dt>Hệ điều hành</dt><dd>{{ overview.host.os }}</dd></div>
          <div><dt>Kernel</dt><dd>{{ overview.host.kernel }} · {{ overview.host.arch }}</dd></div>
          <div><dt>CPU</dt><dd>{{ overview.host.cpu_model }}</dd></div>
          <div><dt>Số nhân</dt><dd>{{ overview.host.cores }}</dd></div>
          <div><dt>Thời gian hoạt động</dt><dd>{{ duration(overview.uptime_sec) }}</dd></div>
          <div><dt>Khởi động lúc</dt><dd>{{ dateTime(overview.host.boot_time) }}</dd></div>
          <div>
            <dt>Tải trung bình</dt>
            <dd>{{ num(overview.cpu.load1, 2, true) }} · {{ num(overview.cpu.load5, 2, true) }} · {{ num(overview.cpu.load15, 2, true) }} (1, 5, 15 phút)</dd>
          </div>
          <div>
            <dt>Swap</dt>
            <dd v-if="overview.mem.swap_total_mb > 0">{{ fromMB(overview.mem.swap_used_mb) }} / {{ fromMB(overview.mem.swap_total_mb) }}</dd>
            <dd v-else class="swap-off">
              Chưa bật
              <BaseButton size="sm" @click="swapOpen = true">Bật swap</BaseButton>
            </dd>
          </div>
        </dl>
      </BaseCard>

      <!-- Top processes -->
      <BaseCard class="span-7 is-fill" title="Tiến trình" subtitle="Dùng nhiều tài nguyên nhất" flush>
        <div v-if="overview.procs.length" class="table-wrap">
          <table class="table">
            <thead>
              <tr>
                <th scope="col" class="is-num">PID</th>
                <th scope="col">Tiến trình</th>
                <th scope="col">Người dùng</th>
                <th scope="col" class="is-num">CPU</th>
                <th scope="col" class="is-num">RAM</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="p in overview.procs" :key="p.pid">
                <td class="is-num is-muted">{{ p.pid }}</td>
                <td class="is-strong is-nowrap">{{ p.name }}</td>
                <td class="is-nowrap">{{ p.user }}</td>
                <td class="is-num">{{ pct(p.cpu_pct, 1) }}</td>
                <td class="is-num">{{ fromMB(p.rss_mb) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <EmptyState v-else icon="cpu" title="Không có dữ liệu tiến trình" />
      </BaseCard>

      <!-- Current network / disk I/O rates -->
      <BaseCard class="span-12 is-fill" title="Mạng và đĩa" subtitle="Tốc độ hiện tại">
        <dl class="rates">
          <div class="rate">
            <dt><AppIcon name="arrow-down" :size="14" />Mạng nhận</dt>
            <dd>{{ rate(overview.net.rx_bps) }}</dd>
            <dd class="rate-sub">Tổng {{ bytes(overview.net.rx_bytes) }}</dd>
          </div>
          <div class="rate">
            <dt><AppIcon name="arrow-up" :size="14" />Mạng gửi</dt>
            <dd>{{ rate(overview.net.tx_bps) }}</dd>
            <dd class="rate-sub">Tổng {{ bytes(overview.net.tx_bytes) }}</dd>
          </div>
          <div class="rate">
            <dt><AppIcon name="disk" :size="14" />Đọc đĩa</dt>
            <dd>{{ rate(overview.disk_io.read_bps) }}</dd>
          </div>
          <div class="rate">
            <dt><AppIcon name="disk" :size="14" />Ghi đĩa</dt>
            <dd>{{ rate(overview.disk_io.write_bps) }}</dd>
          </div>
        </dl>
      </BaseCard>
    </div>
    <div v-else class="grid" aria-hidden="true">
      <div v-for="s in ['span-5', 'span-7']" :key="s" class="card card-pad skeleton-stack" :class="s">
        <SkeletonBlock v-for="i in 6" :key="i" :width="`${95 - i * 8}%`" />
      </div>
    </div>
    <HistoryCharts />
    <SwapDialog :open="swapOpen" @close="swapOpen = false" @done="poll.refresh()" />
  </div>
</template>

<style scoped>
.swap-off {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 10px;
}
.info > .is-fill {
  align-self: stretch;
}
.rates {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
  gap: 16px 12px;
  margin: 0;
}
.rate dt {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.rate dd {
  margin: 2px 0 0;
  font-size: var(--fs-xl);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.rate dd.rate-sub {
  margin: 0;
  font-size: var(--fs-xs);
  font-weight: 400;
  color: var(--text-2);
}
</style>
