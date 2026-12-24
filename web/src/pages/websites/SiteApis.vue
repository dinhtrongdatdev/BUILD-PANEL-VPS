<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { ApiLevel, Site, TrafficApi, TrafficApis } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { usePolling } from '../../composables/usePolling'
import { toast } from '../../state/toast'
import { num } from '../../utils/format'
import { rpm, share } from '../health/traffic'
import ApiCacheDialog from './ApiCacheDialog.vue'
import ApiRuleDialog from './ApiRuleDialog.vue'
import { cacheLabel, ms, ruleOf } from './apiLevels'

// Tab "API" of a website: what each API gets, how fast it answers, how often
// it fails and how much of the server's time it takes, with its level.
const props = defineProps<{ site: Site }>()

const WINDOWS = [5, 15, 60] as const
const SORTS = [
  { id: 'n', label: 'Gọi nhiều nhất' },
  { id: 'load', label: 'Nặng nhất' },
  { id: 'avg_ms', label: 'Chậm nhất' },
  { id: 's5', label: 'Lỗi nhiều nhất' },
] as const
const LEVELS: { id: ApiLevel; label: string }[] = [
  { id: 'first', label: 'Ưu tiên' },
  { id: '', label: 'Bình thường' },
  { id: 'limit', label: 'Giới hạn' },
]

const win = ref<number>(15)
const sort = ref<(typeof SORTS)[number]['id']>('n')
const data = shallowRef<TrafficApis | null>(null)
const error = ref('')
const busy = ref('')
const editing = shallowRef<TrafficApi | null>(null)
const level = ref<'first' | 'limit'>('limit')
const caching = shallowRef<TrafficApi | null>(null)
// nginx answers a static website by itself: nothing to keep
const canCache = computed(() => props.site.kind !== 'static')
const cols = computed(() => (canCache.value ? 7 : 6))

const poll = usePolling(async (signal) => {
  try {
    data.value = await api.trafficApis(props.site.name, win.value, { signal })
    error.value = ''
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  }
}, 15_000)
watch(win, () => poll.refresh())

const rows = computed(() => [...(data.value?.apis ?? [])].sort((a, b) => b[sort.value] - a[sort.value] || b.n - a.n))

function levelText(r: TrafficApi): string {
  if (r.level === 'first') return `phần còn lại tối đa ${num(data.value?.others ?? 0)} cùng lúc`
  if (r.level !== 'limit') return ''
  const parts: string[] = []
  if (r.per_min) parts.push(`${num(r.per_min)}/phút mỗi IP`)
  if (r.conns) parts.push(`${num(r.conns)} cùng lúc`)
  return parts.join(', ')
}

async function pick(r: TrafficApi, to: ApiLevel): Promise<void> {
  if (to) {
    level.value = to
    editing.value = r
    return
  }
  if (!r.level) return
  busy.value = r.path
  try {
    await api.siteApiRule({ ...ruleOf(props.site.name, r, 0), level: '', per_min: 0, conns: 0 })
    toast.success(`${r.path}: về mức bình thường`)
    poll.refresh()
  } catch (e) {
    if (!isHandled(e)) toast.error(errorMessage(e))
  } finally {
    busy.value = ''
  }
}

function onDone(): void {
  toast.success(`${editing.value?.path}: ${level.value === 'first' ? 'đã ưu tiên' : 'đã giới hạn'}`)
  editing.value = null
  poll.refresh()
}
</script>

<template>
  <div class="stack">
    <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
    <AlertBox v-if="data?.locked" tone="warn">
      Website đang dùng file nginx tự viết: bảng vẫn xem được, nhưng không đặt mức cho API được.
    </AlertBox>
    <section class="card" aria-label="Các API của website">
      <div class="bar">
        <div class="seg" role="group" aria-label="Sắp xếp">
          <button v-for="s in SORTS" :key="s.id" type="button" class="seg-btn" :aria-pressed="sort === s.id" @click="sort = s.id">
            {{ s.label }}
          </button>
        </div>
        <div class="seg" role="group" aria-label="Khoảng thời gian">
          <button v-for="w in WINDOWS" :key="w" type="button" class="seg-btn" :aria-pressed="win === w" @click="win = w">
            {{ w }} phút
          </button>
        </div>
      </div>
      <div class="table-wrap">
        <table role="table" class="table folds">
          <thead role="rowgroup">
            <tr role="row">
              <th role="columnheader" scope="col">API</th>
              <th role="columnheader" scope="col" class="is-num">Request/phút</th>
              <th role="columnheader" scope="col" class="is-num">Phản hồi</th>
              <th role="columnheader" scope="col" class="is-num" title="Phần thời gian xử lý của cả website mà API này chiếm">Độ nặng</th>
              <th role="columnheader" scope="col" class="is-num">Lỗi</th>
              <th role="columnheader" v-if="canCache" scope="col" title="Giữ kết quả vài giây để trả ngay cho khách sau">Đệm</th>
              <th role="columnheader" scope="col">Mức</th>
            </tr>
          </thead>
          <tbody role="rowgroup">
            <template v-if="data">
              <tr role="row" v-for="r in rows" :key="r.path">
                <td role="cell" class="path">{{ r.path }}</td>
                <td role="cell" class="is-num" data-label="Request/phút">{{ rpm(r.n, data.window) }}</td>
                <td role="cell" class="is-num" :class="{ warn: r.avg_ms >= 1000 }" data-label="Phản hồi">{{ ms(r.avg_ms) }}</td>
                <td role="cell" class="is-num" data-label="Độ nặng">{{ r.n ? share(r.load, 1) : '–' }}</td>
                <td role="cell" class="is-num" data-label="Lỗi">
                  <span :class="{ bad: r.s5 > 0 }" title="Lỗi máy chủ (5xx)">{{ share(r.s5, r.n) }}</span>
                  <span v-if="r.s4" class="cell-sub" title="Lỗi do yêu cầu (4xx): sai đường dẫn, chưa đăng nhập…">4xx: {{ share(r.s4, r.n) }}</span>
                  <span v-if="r.s429" class="cell-sub">bị giới hạn: {{ num(r.s429) }}</span>
                </td>
                <td role="cell" v-if="canCache" data-label="Đệm">
                  <BaseButton size="sm" :variant="r.cache_sec ? 'primary' : 'secondary'" :disabled="data.locked || !!busy"
                    :aria-label="`Đệm kết quả của ${r.path}`" @click="caching = r">
                    {{ r.cache_sec ? cacheLabel(r.cache_sec) : 'Tắt' }}
                  </BaseButton>
                </td>
                <td role="cell" data-label="Mức">
                  <div class="seg" role="group" :aria-label="`Mức của ${r.path}`">
                    <button v-for="l in LEVELS" :key="l.id" type="button" class="seg-btn" :aria-pressed="r.level === l.id"
                      :disabled="data.locked || !!busy" @click="pick(r, l.id)">
                      {{ l.label }}
                    </button>
                  </div>
                  <span v-if="r.level" class="cell-sub">{{ levelText(r) }}</span>
                </td>
              </tr>
              <tr role="row" v-if="data.other > 0">
                <td role="cell" class="muted">Các API khác, ít được gọi</td>
                <td role="cell" class="is-num muted" data-label="Request/phút">{{ rpm(data.other, data.window) }}</td>
                <td role="cell" :colspan="cols - 2" />
              </tr>
              <tr role="row" v-if="!rows.length && !data.other">
                <td role="cell" :colspan="cols" class="muted">Chưa có request nào trong {{ data.window }} phút qua.</td>
              </tr>
            </template>
            <SkeletonRows v-else :cols="cols" :rows="4" />
          </tbody>
        </table>
      </div>
    </section>
    <p class="muted small">
      Dấu * là phần thay đổi: /api/user/1 và /api/user/2 được gộp thành /api/user/*. Ảnh, CSS và JS không tính. Độ nặng là
      phần thời gian xử lý mà API chiếm: con số cao nhất là nơi nên tối ưu hoặc giới hạn trước.
      <template v-if="canCache">Đệm giữ kết quả của API vài giây, hợp với API ai gọi cũng nhận như nhau.</template> Cập nhật mỗi 15 giây.
    </p>

    <ApiRuleDialog
      :site="site.name"
      :row="editing"
      :level="level"
      :window="data?.window ?? win"
      :others="data?.others ?? 0"
      :others-default="data?.others_default ?? 200"
      @close="editing = null"
      @done="onDone"
    />
    <ApiCacheDialog :site="site.name" :row="caching" :others="data?.others ?? 0" @close="caching = null" @done="poll.refresh()" />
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
.path {
  min-width: 160px;
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}
.seg {
  white-space: nowrap;
}
.warn {
  color: var(--warn);
}
.bad {
  color: var(--danger);
}
.muted {
  color: var(--text-2);
}
.small {
  margin: 0;
  font-size: var(--fs-sm);
}
</style>
