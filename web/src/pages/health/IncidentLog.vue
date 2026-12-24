<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Incident } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { toastError } from '../../state/toast'
import { clock, dateTime, num, shortDate } from '../../utils/format'
import { lasted, levelMeta, since } from './levels'

// The body of "Sự cố", tab "Nhật ký sự cố": every period a check spent at warn or crit, newest first.
// When the health summary is re-evaluated (`checkedAt` changes) the newest
// page is fetched again and merged over what is shown, so incidents that
// started or ended appear without losing the pages loaded with "Tải thêm".
const props = defineProps<{ checkedAt: number; now: number }>()

const PAGE = 20

const items = shallowRef<Incident[]>([])
const loaded = ref(false)
const error = ref('')
const hasMore = ref(false)
const loadingMore = ref(false)

let headCtl: AbortController | null = null
let headAt = 0

async function loadHead(): Promise<void> {
  headCtl?.abort()
  const ctl = new AbortController()
  headCtl = ctl
  try {
    const fresh = await api.healthIncidents({ limit: PAGE }, { signal: ctl.signal })
    if (ctl !== headCtl) return
    headAt = Date.now()
    if (!loaded.value || fresh.length === 0) {
      items.value = fresh
      hasMore.value = fresh.length === PAGE
    } else {
      // newest first: the last row of the page has the smallest id
      const oldest = fresh[fresh.length - 1].id
      const older = items.value.filter((i) => i.id < oldest)
      items.value = fresh.concat(older)
      if (!older.length) hasMore.value = fresh.length === PAGE
    }
    loaded.value = true
    error.value = ''
  } catch (e) {
    if (ctl !== headCtl || isHandled(e)) return
    // a background refresh that fails keeps the rows already shown
    if (!loaded.value) error.value = errorMessage(e)
  }
}

async function loadMore(): Promise<void> {
  const last = items.value[items.value.length - 1]
  if (loadingMore.value || !hasMore.value || !last) return
  loadingMore.value = true
  try {
    const page = await api.healthIncidents({ before: last.id, limit: PAGE })
    const oldest = items.value[items.value.length - 1]?.id ?? Infinity
    items.value = items.value.concat(page.filter((i) => i.id < oldest))
    hasMore.value = page.length === PAGE
  } catch (e) {
    toastError(e)
  } finally {
    loadingMore.value = false
  }
}

/** "Kết thúc 14:05", with the day when it is not the day it started */
function endedText(i: Incident): string {
  const day = shortDate(i.ended)
  return `Kết thúc ${day === shortDate(i.started) ? '' : `${day} `}${clock(i.ended)}`
}

function retry(): void {
  error.value = ''
  void loadHead()
}

onMounted(loadHead)

// Skips the summary's first arrival right after mounting (the page was just loaded).
watch(
  () => props.checkedAt,
  () => {
    if (Date.now() - headAt > 15_000) void loadHead()
  },
)

onBeforeUnmount(() => headCtl?.abort())
</script>

<template>
  <BaseCard
    title="Nhật ký sự cố"
    subtitle="Bấm vào một sự cố để xem lúc đó có gì thay đổi và ai dùng nhiều nhất"
    flush
  >
    <EmptyState v-if="error && !loaded" icon="alert" title="Không tải được nhật ký sự cố">
      {{ error }}
      <template #actions><BaseButton @click="retry">Thử lại</BaseButton></template>
    </EmptyState>

    <EmptyState v-else-if="loaded && items.length === 0" icon="check-circle" title="Chưa có sự cố nào">
      Khi một kiểm tra chuyển sang cảnh báo hoặc nghiêm trọng, sự cố sẽ được ghi lại ở đây.
    </EmptyState>

    <template v-else>
      <div class="table-wrap" :aria-busy="!loaded">
        <table class="table folds" role="table">
          <thead>
            <tr>
              <th scope="col">Mức độ</th>
              <th scope="col">Sự cố</th>
              <th scope="col">Giá trị</th>
              <th scope="col">Bắt đầu</th>
              <th scope="col">Kéo dài</th>
            </tr>
          </thead>
          <tbody>
            <template v-if="loaded">
              <tr v-for="i in items" :key="i.id">
                <td>
                  <BaseBadge :tone="levelMeta(i.level).tone">
                    <AppIcon :name="levelMeta(i.level).icon" :size="13" />
                    {{ levelMeta(i.level).label }}
                  </BaseBadge>
                </td>
                <td class="is-wrap">
                  <RouterLink class="is-strong" :to="{ name: 'incident', params: { id: i.id } }">{{ i.where }}</RouterLink>
                  <span class="cell-sub">{{ i.title }}</span>
                </td>
                <td class="is-wrap is-num-left" data-label="Giá trị">{{ i.value || '–' }}</td>
                <td class="is-num-left" data-label="Bắt đầu">
                  {{ dateTime(i.started) }}
                  <span class="cell-sub">{{ since(i.started, now) }}</span>
                </td>
                <td class="is-num-left" data-label="Kéo dài">
                  <template v-if="i.ended">
                    {{ lasted(i.started, i.ended) }}
                    <span class="cell-sub" :title="dateTime(i.ended)">{{ endedText(i) }}</span>
                  </template>
                  <template v-else>
                    <BaseBadge :tone="levelMeta(i.level).tone">
                      <span class="live-dot" aria-hidden="true" />
                      Đang diễn ra
                    </BaseBadge>
                    <span class="cell-sub">{{ lasted(i.started, Math.max(now, i.started)) }}</span>
                  </template>
                </td>
              </tr>
            </template>
            <SkeletonRows v-else :cols="5" :rows="4" />
          </tbody>
        </table>
      </div>
      <div v-if="loaded" class="table-foot">
        <span>Đang hiển thị {{ num(items.length) }} sự cố</span>
        <BaseButton v-if="hasMore" :loading="loadingMore" @click="loadMore">Tải thêm</BaseButton>
        <span v-else>Đã hết nhật ký</span>
      </div>
    </template>
  </BaseCard>
</template>

<style scoped>
.live-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}
</style>
