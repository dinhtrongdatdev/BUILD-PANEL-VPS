<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Job, MariaDBSlow, MariaDBSlowQuery } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import { dateTime, num } from '../../utils/format'
import JobDialog from '../database/JobDialog.vue'
import { ms } from '../websites/apiLevels'
import AppJobStrip from './AppJobStrip.vue'

// Tab "Truy vấn chậm" of MariaDB: the queries that take the most of its
// time, and the index that would help each.
const emit = defineEmits<{ config: [] }>()

const RANGES = [
  { hours: 24, label: '24 giờ' },
  { hours: 48, label: '2 ngày' },
] as const

const hours = ref<number>(24)
const data = shallowRef<MariaDBSlow | null>(null)
const error = ref('')
const loading = ref(false)
const job = shallowRef<Job | null>(null)
const starting = ref('')
let asked = 0

async function load(): Promise<void> {
  const mine = ++asked
  loading.value = true
  try {
    const r = await api.mariadbSlow(hours.value)
    if (mine !== asked) return
    data.value = r
    error.value = ''
  } catch (e) {
    if (mine === asked && !isHandled(e)) error.value = errorMessage(e)
  } finally {
    if (mine === asked) loading.value = false
  }
}
onMounted(load)

function range(h: number): void {
  hours.value = h
  void load()
}

const running = computed(() => (data.value?.job?.state === 'running' ? data.value.job : null))

function seconds(v: number): string {
  if (v < 60) return `${num(v, v < 10 ? 1 : 0)} giây`
  return v < 3600 ? `${num(v / 60, 1)} phút` : `${num(v / 3600, 1)} giờ`
}

async function addIndex(q: MariaDBSlowQuery): Promise<void> {
  const ok = await confirmDialog({
    title: 'Tạo index?',
    message:
      `Bảng ${q.database}.${q.table} (khoảng ${num(q.table_rows)} dòng), cột ${q.columns.join(', ')}. ` +
      'Website vẫn chạy trong lúc tạo, nhưng máy chủ bận hơn: bảng lớn nên làm lúc vắng khách. Index tốn thêm ổ đĩa và bỏ được bất cứ lúc nào.',
    confirmText: 'Tạo index',
  })
  if (!ok) return
  starting.value = q.id
  try {
    job.value = await api.mariadbIndex(q.database, q.table, q.columns)
    void load()
  } catch (e) {
    toastError(e)
  } finally {
    starting.value = ''
  }
}

function onFinished(j: Job): void {
  if (j.state === 'done') toast.success('Đã tạo xong index. Truy vấn sẽ nhanh hơn từ bây giờ, danh sách bên dưới là của trước đó.')
  void load()
}
</script>

<template>
  <div class="stack">
    <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
    <AlertBox v-if="data && !data.on" tone="warn">
      MariaDB không ghi lại truy vấn chậm nên không có gì mới để phân tích.
      <button type="button" class="link" @click="emit('config')">Bật trong Cấu hình</button>
    </AlertBox>
    <AppJobStrip v-if="running" :job="running" @open="job = running" />

    <section class="card" aria-label="Truy vấn chậm">
      <div class="bar">
        <div class="seg" role="group" aria-label="Khoảng thời gian">
          <button v-for="r in RANGES" :key="r.hours" type="button" class="seg-btn" :aria-pressed="hours === r.hours" @click="range(r.hours)">
            {{ r.label }}
          </button>
        </div>
        <BaseButton size="sm" :loading="loading" @click="load">
          <template #icon><AppIcon name="refresh" :size="14" /></template>
          Tải lại
        </BaseButton>
      </div>
      <EmptyState v-if="data && !data.queries.length" icon="check" title="Không có truy vấn chậm">
        Không truy vấn nào chạy lâu hơn {{ ms(data.limit_ms) }} trong khoảng này.
      </EmptyState>
      <div v-else class="table-wrap">
        <table class="table slow">
          <thead>
            <tr>
              <th scope="col">Truy vấn</th>
              <th scope="col" class="is-num" title="Tổng thời gian máy chủ dành cho truy vấn này">Tổng thời gian</th>
              <th scope="col" class="is-num">Số lần</th>
              <th scope="col" class="is-num">Trung bình</th>
              <th scope="col">Gợi ý</th>
            </tr>
          </thead>
          <tbody>
            <template v-if="data">
              <tr v-for="q in data.queries" :key="q.id">
                <td class="query">
                  <code class="sql">{{ q.text }}</code>
                  <span class="cell-sub">
                    {{ q.database || 'không rõ database' }} · đọc {{ num(q.examined) }} dòng, trả về {{ num(q.sent) }} · lần cuối
                    {{ dateTime(q.last) }}
                  </span>
                </td>
                <td class="is-num strong" data-label="Tổng thời gian">{{ seconds(q.total_sec) }}</td>
                <td class="is-num" data-label="Số lần">{{ num(q.count) }}</td>
                <td class="is-num" data-label="Trung bình">
                  {{ ms(q.avg_ms) }}
                  <span class="cell-sub">lâu nhất {{ ms(q.max_ms) }}</span>
                </td>
                <td class="advice">
                  <template v-if="q.columns.length">
                    <p>Thêm index cho <code>{{ q.table }}</code> ({{ q.columns.join(', ') }}): bảng có khoảng {{ num(q.table_rows) }} dòng.</p>
                    <BaseButton size="sm" variant="primary" :disabled="!!running" :loading="starting === q.id" @click="addIndex(q)">
                      Tạo index
                    </BaseButton>
                  </template>
                  <p v-else class="muted">{{ q.note }}</p>
                </td>
              </tr>
            </template>
            <SkeletonRows v-else-if="!error" :cols="5" :rows="4" />
          </tbody>
        </table>
      </div>
    </section>
    <p v-if="data" class="muted small">
      Xếp theo tổng thời gian: dòng đầu là nơi tối ưu có lợi nhất. Đang ghi truy vấn chạy lâu hơn {{ ms(data.limit_ms) }};
      <button type="button" class="link" @click="emit('config')">hạ ngưỡng</button> để tìm được nhiều hơn. Giá trị trong truy vấn
      được thay bằng dấu ? nên không lộ dữ liệu khách.
      <template v-if="data.total > data.queries.length">Còn {{ num(data.total - data.queries.length) }} loại truy vấn khác, nhẹ hơn.</template>
    </p>

    <JobDialog :job="job" @close="job = null" @finished="onFinished" />
  </div>
</template>

<style scoped>
.bar {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  justify-content: space-between;
  padding: 12px 14px;
}
.query {
  min-width: 280px;
}
.sql {
  display: -webkit-box;
  overflow: hidden;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 6;
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
.advice {
  min-width: 220px;
}
.advice p {
  margin: 0 0 6px;
}
.strong {
  font-weight: 600;
}
.muted {
  color: var(--text-2);
}
.small {
  margin: 0;
  font-size: var(--fs-sm);
}
/* a phone: one block for each query, its advice in view */
@media (max-width: 720px) {
  .slow thead {
    display: none;
  }
  .slow tbody tr {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    padding: 10px 0;
    border-bottom: 1px solid var(--border);
  }
  .slow tbody tr:last-child {
    border-bottom: 0;
  }
  .slow td {
    height: auto;
    padding: 4px 14px;
    border: 0;
    text-align: left;
  }
  .slow .query,
  .slow .advice {
    grid-column: 1 / -1;
    min-width: 0;
  }
  .slow td[data-label]::before {
    content: attr(data-label);
    display: block;
    color: var(--text-2);
    font-size: var(--fs-xs);
    font-weight: 400;
  }
}
</style>
