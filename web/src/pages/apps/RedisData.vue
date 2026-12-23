<script setup lang="ts">
import { computed, nextTick, onMounted, ref, shallowRef } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { RedisGroup, RedisOverview } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import { bytes, duration, num, pct } from '../../utils/format'
import RedisKeys from '../redis/RedisKeys.vue'

// Tab "Dữ liệu" of Redis: how well it works as a cache, whose keys take its
// memory, and every key.
const data = shallowRef<RedisOverview | null>(null)
const error = ref('')
const loading = ref(false)
const look = ref<string>()
const keys = ref<HTMLElement | null>(null)
const generation = ref(0)

async function load(): Promise<void> {
  loading.value = true
  try {
    data.value = await api.redisOverview()
    error.value = ''
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
}
onMounted(load)

const hit = computed(() => {
  const d = data.value
  const n = d ? d.hits + d.misses : 0
  return d && n >= 100 ? (d.hits / n) * 100 : null
})
const verdict = computed(() => {
  if (hit.value === null) return 'Chưa đủ lượt đọc để đánh giá.'
  if (hit.value >= 80) return 'Cache đang hoạt động tốt.'
  if (hit.value >= 50) return 'Tạm được: thời hạn của khóa có thể đang quá ngắn.'
  return 'Thấp: phần lớn lượt đọc không có sẵn trong cache. Kiểm tra thời hạn của khóa và app có ghi cache không.'
})

async function show(g: RedisGroup): Promise<void> {
  look.value = undefined
  await nextTick()
  look.value = `${g.prefix}*`
  keys.value?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

const flushing = ref(false)
async function flush(): Promise<void> {
  const ok = await confirmDialog({
    title: 'Xóa toàn bộ Redis?',
    message: `${num(data.value?.keys ?? 0)} khóa của mọi project và website bị xóa, không lấy lại được. Phiên đăng nhập, giỏ hàng, hàng đợi để trong Redis cũng mất.`,
    confirmText: 'Xóa toàn bộ',
    danger: true,
  })
  if (!ok) return
  flushing.value = true
  try {
    await api.redisFlush()
    toast.success('Redis đã trống')
    generation.value++
    void load()
  } catch (e) {
    toastError(e)
  } finally {
    flushing.value = false
  }
}
</script>

<template>
  <div class="stack">
    <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
    <BaseCard v-if="data" title="Hiệu quả cache" :subtitle="`Tính từ khi Redis khởi động, ${duration(data.uptime)} trước`">
      <dl class="stats">
        <div><dt>Tỉ lệ trúng</dt><dd>{{ hit === null ? '–' : pct(hit) }}</dd></div>
        <div><dt>Số khóa</dt><dd>{{ num(data.keys) }}</dd></div>
        <div><dt>Bị bỏ vì hết RAM</dt><dd :class="{ warn: data.evicted > 0 }">{{ num(data.evicted) }}</dd></div>
        <div><dt>Kết nối</dt><dd>{{ num(data.clients) }}</dd></div>
      </dl>
      <p class="muted">
        {{ verdict }}
        <template v-if="data.evicted > 0">Redis đã phải bỏ bớt khóa để lấy chỗ: tăng giới hạn RAM ở tab Cấu hình nếu VPS còn trống.</template>
      </p>
    </BaseCard>

    <BaseCard title="Tiền tố tốn RAM nhất" flush :subtitle="data && !data.exact ? 'Ước tính từ một phần số khóa' : undefined">
      <template #actions>
        <BaseButton size="sm" :loading="loading" @click="load">
          <template #icon><AppIcon name="refresh" :size="14" /></template>
          Tải lại
        </BaseButton>
      </template>
      <div class="table-wrap">
        <table class="table">
          <thead>
            <tr><th scope="col">Tiền tố</th><th scope="col" class="is-num">Khóa</th><th scope="col" class="is-num">RAM</th><th scope="col"></th></tr>
          </thead>
          <tbody>
            <template v-if="data">
              <tr v-for="g in data.groups" :key="g.prefix">
                <td>
                  <span class="mono">{{ g.prefix || 'Khóa không có tiền tố' }}</span>
                  <span v-if="g.project" class="cell-sub">project {{ g.project }}</span>
                  <span v-else-if="g.site" class="cell-sub">website {{ g.site }}</span>
                </td>
                <td class="is-num">{{ num(g.keys) }}</td>
                <td class="is-num">{{ bytes(g.bytes) }}</td>
                <td class="is-num"><BaseButton v-if="g.prefix" size="sm" @click="show(g)">Xem khóa</BaseButton></td>
              </tr>
              <tr v-if="!data.groups.length"><td colspan="4" class="muted">Redis đang trống.</td></tr>
            </template>
            <SkeletonRows v-else-if="!error" :cols="4" :rows="3" />
          </tbody>
        </table>
      </div>
    </BaseCard>

    <div ref="keys"><RedisKeys :key="generation" :scope="{}" prefix="" :look="look" @changed="load" /></div>

    <BaseCard title="Xóa toàn bộ Redis">
      <p class="muted">Xóa mọi khóa của tất cả project và website. Chỉ cần cache của một nơi thì dùng nút Xóa cache trong trang của nơi đó.</p>
      <BaseButton class="flush" variant="danger" :loading="flushing" :disabled="!data?.keys" @click="flush">
        <template #icon><AppIcon name="trash" :size="14" /></template>
        Xóa toàn bộ
      </BaseButton>
    </BaseCard>
  </div>
</template>

<style scoped>
.stats {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(130px, 1fr));
  gap: 12px;
  margin: 0 0 10px;
}
.stats dt {
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.stats dd {
  margin: 0;
  font-size: 1.25rem;
  font-weight: 600;
}
.warn {
  color: var(--warn);
}
.muted {
  margin: 0;
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.mono {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}
.flush {
  margin-top: 10px;
}
</style>
