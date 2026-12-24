<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { TuningResp } from '../../api/types'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { fromGB, fromMB } from '../../utils/format'

// What the panel sized for this VPS's hardware: MariaDB, nginx, the projects
// and the kernel. Only to read.
const tuning = shallowRef<TuningResp | null>(null)
const tuningError = ref('')

async function loadTuning(): Promise<void> {
  tuningError.value = ''
  try {
    tuning.value = await api.tuning()
  } catch (e) {
    if (!isHandled(e)) tuningError.value = errorMessage(e)
  }
}
onMounted(loadTuning)

const PROFILES: Record<string, string> = {
  balanced: 'Cân bằng',
  db: 'Ưu tiên cơ sở dữ liệu',
  app: 'Ưu tiên ứng dụng',
}

interface TuningGroup {
  title: string
  /** keys are config directive names (shown in monospace) rather than prose */
  directives: boolean
  rows: [key: string, value: string][]
}

/** the hardware the plan was computed from, in one line */
const tuningSubtitle = computed(() => {
  const h = tuning.value?.hardware
  if (!h) return 'Các giá trị panel tính ra từ phần cứng của máy chủ này'
  const parts = [`${h.cores} nhân`, `${fromMB(h.mem_total_mb)} RAM`]
  if (h.swap_total_mb > 0) parts.push(`swap ${fromMB(h.swap_total_mb)}`)
  parts.push(h.rotational ? 'ổ HDD' : 'ổ SSD / NVMe')
  parts.push(`đĩa ${fromGB(h.disk_total_gb)}, trống ${fromGB(h.disk_free_gb)}`)
  return `Tính từ phần cứng phát hiện được: ${parts.join(' · ')}`
})

const tuningGroups = computed<TuningGroup[]>(() => {
  const t = tuning.value
  if (!t) return []
  const p = t.plan
  const onOff = (v: boolean): string => (v ? 'Bật' : 'Tắt')
  const mb = (v: number): string => `${v} MB`
  return [
    {
      title: 'MariaDB',
      directives: true,
      rows: [
        ['innodb_buffer_pool_size', mb(p.mariadb.buffer_pool_mb)],
        ['innodb_log_file_size', mb(p.mariadb.log_file_mb)],
        ['max_connections', String(p.mariadb.max_connections)],
        ['tmp_table_size', mb(p.mariadb.tmp_table_mb)],
        ['innodb_io_capacity', `${p.mariadb.io_capacity} / ${p.mariadb.io_capacity_max}`],
        ['performance_schema', onOff(p.mariadb.performance_schema)],
      ],
    },
    {
      title: 'nginx',
      directives: true,
      rows: [
        ['worker_processes', String(p.nginx.worker_processes)],
        ['worker_connections', String(p.nginx.worker_connections)],
        ['worker_rlimit_nofile', String(p.nginx.rlimit_nofile)],
        ['ssl_session_cache', mb(p.nginx.ssl_session_cache_mb)],
      ],
    },
    {
      title: 'Ứng dụng Go',
      directives: true,
      rows: [
        ['MemoryHigh', mb(p.go_app.memory_high_mb)],
        ['MemoryMax', mb(p.go_app.memory_max_mb)],
        ['GOMEMLIMIT', `${p.go_app.gomemlimit_mb} MiB`],
        ['CPUQuota', `${p.go_app.cpu_quota_pct}%`],
        ['LimitNOFILE', String(p.go_app.limit_nofile)],
      ],
    },
    {
      title: 'Kernel',
      directives: true,
      rows: [
        ['net.core.somaxconn', String(p.kernel.somaxconn)],
        ['fs.file-max', String(p.kernel.file_max)],
        ['vm.swappiness', String(p.kernel.swappiness)],
        ['swapfile', p.kernel.swapfile_mb > 0 ? mb(p.kernel.swapfile_mb) : 'Không tạo'],
        ['tcp_congestion_control', p.kernel.bbr ? 'bbr' : 'mặc định'],
      ],
    },
  ]
})
</script>

<template>
  <BaseCard
    title="Cấu hình tối ưu theo VPS"
    :subtitle="tuningSubtitle"
  >
    <template v-if="tuning" #actions>
      <BaseBadge tone="accent">Hồ sơ: {{ PROFILES[tuning.plan.profile] ?? tuning.plan.profile }}</BaseBadge>
    </template>
    <div v-if="tuning" class="tuning">
      <section v-for="g in tuningGroups" :key="g.title" class="tuning-group">
        <h3 class="tuning-title">{{ g.title }}</h3>
        <dl class="tuning-list">
          <div v-for="[k, v] in g.rows" :key="k">
            <dt :class="{ 'is-directive': g.directives }">{{ k }}</dt>
            <dd>{{ v }}</dd>
          </div>
        </dl>
      </section>
    </div>
    <EmptyState v-else-if="tuningError" icon="alert" title="Không tải được cấu hình tối ưu">
      {{ tuningError }}
      <template #actions><BaseButton @click="loadTuning">Thử lại</BaseButton></template>
    </EmptyState>
    <div v-else class="skeleton-stack">
      <SkeletonBlock v-for="i in 5" :key="i" :width="`${95 - i * 8}%`" />
    </div>
  </BaseCard>
</template>

<style scoped>
.tuning {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(210px, 1fr));
  gap: 18px 24px;
}
.tuning-title {
  margin: 0 0 6px;
  padding-bottom: 6px;
  border-bottom: 1px solid var(--border);
  font-size: var(--fs-sm);
  font-weight: 600;
}
.tuning-list {
  margin: 0;
}
.tuning-list > div {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  padding: 3px 0;
}
.tuning-list dt {
  min-width: 0;
  font-size: var(--fs-sm);
  color: var(--text-2);
  overflow-wrap: anywhere;
}
.tuning-list dt.is-directive {
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
}
.tuning-list dd {
  margin: 0;
  flex: none;
  font-size: var(--fs-sm);
  font-weight: 500;
  font-variant-numeric: tabular-nums;
}
</style>
