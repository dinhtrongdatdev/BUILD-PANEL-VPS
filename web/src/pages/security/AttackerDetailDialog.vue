<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { AttackerDetail } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { useNow } from '../../composables/useNow'
import { num, timeAgo } from '../../utils/format'
import { ADMIN_HINT, YOUR_IP_HINT, banBadge, eventKind, sinceText, stamp } from './attackers'
import { canonicalAddr } from './net'

// "Chi tiết" of one attacking address: what it did over the card's window
// (counts, user names tried, paths probed), whether it is banned, and its
// last 200 events. Ban / unban are run by the card (`ban`, `unban`); it
// bumps `refreshKey` afterwards so the state shown here follows.
const props = defineProps<{
  /** "" = closed */
  ip: string
  hours: number
  yourIp: string
  refreshKey: number
  /** the card is lifting this address's ban */
  unbanning: boolean
}>()
const emit = defineEmits<{ close: []; ban: [ip: string]; unban: [ip: string] }>()

const detail = shallowRef<AttackerDetail | null>(null)
const loading = ref(false)
const error = ref('')
/** the address shown, kept while the dialog fades out */
const shownIp = ref('')
const now = useNow()
let ctl: AbortController | null = null

async function load(): Promise<void> {
  const ip = props.ip
  if (!ip) return
  ctl?.abort()
  const c = new AbortController()
  ctl = c
  loading.value = true
  try {
    const d = await api.securityAttacker(ip, props.hours, { signal: c.signal })
    if (c !== ctl) return
    detail.value = d
    error.value = ''
  } catch (e) {
    if (c !== ctl || isHandled(e)) return
    error.value = errorMessage(e)
  } finally {
    if (c === ctl) {
      loading.value = false
      ctl = null
    }
  }
}

watch(
  () => props.ip,
  (ip, old) => {
    if (!ip) {
      ctl?.abort()
      ctl = null
      loading.value = false
      return
    }
    shownIp.value = ip
    if (ip !== old) {
      detail.value = null
      error.value = ''
    }
    void load()
  },
  { immediate: true },
)
watch([() => props.hours, () => props.refreshKey], () => void load())
onBeforeUnmount(() => ctl?.abort())

const row = computed(() => detail.value?.row ?? null)
const ban = computed(() => (row.value ? banBadge(row.value) : null))
const isYou = computed(() => !!props.yourIp && canonicalAddr(shownIp.value) === canonicalAddr(props.yourIp))
/** why the address cannot be banned; "" = it can */
const banBlock = computed(() => (row.value?.admin ? ADMIN_HINT : isYou.value ? YOUR_IP_HINT : ''))

const stats = computed(() => {
  const r = row.value
  if (!r) return []
  return [
    { label: 'Đăng nhập panel sai', value: r.panel },
    { label: 'SSH thất bại', value: r.ssh },
    { label: 'Dò đường dẫn panel', value: r.probes },
    { label: 'Gửi quá nhanh', value: r.rate_limited },
    { label: 'Tổng cộng', value: r.total },
  ]
})

const ago = (ts: number): string => timeAgo(Math.min(ts, now.value), now.value)
</script>

<template>
  <BaseModal :open="!!ip" :title="`Chi tiết ${shownIp}`" size="lg" @close="emit('close')">
    <EmptyState v-if="!detail && error" icon="alert" title="Không tải được chi tiết">
      {{ error }}
      <template #actions>
        <BaseButton @click="load">
          <template #icon><AppIcon name="refresh" :size="14" /></template>
          Thử lại
        </BaseButton>
      </template>
    </EmptyState>

    <div v-else-if="!row" class="skeleton-stack" aria-hidden="true">
      <SkeletonBlock width="45%" />
      <SkeletonBlock height="64px" />
      <SkeletonBlock width="70%" />
      <SkeletonBlock height="160px" />
    </div>

    <div v-else class="detail" :class="{ 'is-refreshing': loading }" :aria-busy="loading">
      <div class="state">
        <BaseBadge v-if="ban" :tone="ban.tone" :title="ban.title">
          <AppIcon name="ban" :size="13" />
          {{ ban.text }}
        </BaseBadge>
        <BaseBadge v-else>Chưa chặn</BaseBadge>
        <BaseBadge v-if="row.admin" tone="accent" :title="ADMIN_HINT">
          <AppIcon name="shield" :size="13" />
          Quản trị viên
        </BaseBadge>
        <BaseBadge v-if="isYou" tone="ok" :title="YOUR_IP_HINT">IP của bạn</BaseBadge>
      </div>
      <p v-if="row.banned && row.ban_reason" class="reason">Lý do chặn: {{ row.ban_reason }}</p>
      <p class="window">
        Số liệu {{ sinceText(hours) }}.
        <template v-if="row.first_seen">
          Lần đầu {{ ago(row.first_seen) }} ({{ stamp(row.first_seen) }}), lần cuối {{ ago(row.last_seen) }} ({{
            stamp(row.last_seen)
          }}).
        </template>
      </p>

      <dl class="stats">
        <div v-for="s in stats" :key="s.label" class="stat" :class="{ 'is-zero': !s.value }">
          <dt>{{ s.label }}</dt>
          <dd>{{ num(s.value) }}</dd>
        </div>
      </dl>

      <section v-if="row.users.length" class="part">
        <h3 class="part-title">Tên đăng nhập đã thử</h3>
        <ul class="chips">
          <li v-for="u in row.users" :key="u" class="chip mono">{{ u }}</li>
        </ul>
      </section>
      <section v-if="row.paths.length" class="part">
        <h3 class="part-title">Đường dẫn đã dò</h3>
        <ul class="chips">
          <li v-for="p in row.paths" :key="p" class="chip mono">{{ p }}</li>
        </ul>
      </section>

      <section class="part">
        <h3 class="part-title">
          Diễn biến
          <span v-if="detail!.events.length" class="part-sub">({{ num(detail!.events.length) }} sự kiện gần nhất)</span>
        </h3>
        <div v-if="detail!.events.length" class="table-wrap events">
          <table class="table">
            <thead>
              <tr>
                <th scope="col">Thời gian</th>
                <th scope="col">Sự kiện</th>
                <th scope="col">Chi tiết</th>
                <th scope="col" class="is-num">Số lần</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(e, i) in detail!.events" :key="i">
                <td class="is-nowrap is-num-left">{{ stamp(e.time, true) }}</td>
                <td class="is-nowrap">
                  <BaseBadge :tone="eventKind(e.kind).tone">
                    <AppIcon :name="eventKind(e.kind).icon" :size="12" />
                    {{ eventKind(e.kind).label }}
                  </BaseBadge>
                </td>
                <td class="is-wrap ev-detail">{{ e.detail || '–' }}</td>
                <td class="is-num">×{{ num(Math.max(1, e.count)) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-else class="none">Không có sự kiện nào {{ sinceText(hours) }}.</p>
      </section>
    </div>

    <template #footer>
      <BaseButton @click="emit('close')">Đóng</BaseButton>
      <BaseButton v-if="row?.banned" :loading="unbanning" @click="emit('unban', shownIp)">
        <template #icon><AppIcon name="restore" :size="14" /></template>
        Gỡ chặn
      </BaseButton>
      <span v-else-if="row" class="ban-wrap" :title="banBlock || undefined">
        <BaseButton variant="danger" :disabled="!!banBlock" @click="emit('ban', shownIp)">
          <template #icon><AppIcon name="ban" :size="14" /></template>
          Chặn IP
        </BaseButton>
      </span>
    </template>
  </BaseModal>
</template>

<style scoped>
.detail {
  min-width: 0;
  transition: opacity 0.15s ease;
}
.detail.is-refreshing {
  opacity: 0.55;
}
.state {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.reason,
.window {
  font-size: var(--fs-sm);
  color: var(--text-2);
  overflow-wrap: anywhere;
}
.reason {
  color: var(--text);
}
.stats {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 140px), 1fr));
  gap: 8px;
  margin: 0;
}
.stat {
  min-width: 0;
  padding: 8px 12px;
  border-radius: var(--radius);
  background: var(--surface-2);
}
.stat dt {
  font-size: var(--fs-xs);
  font-weight: 500;
  color: var(--text-2);
}
.stat dd {
  margin: 2px 0 0;
  font-size: var(--fs-lg);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.stat.is-zero dd {
  color: var(--text-3);
}
.part {
  display: grid;
  gap: 6px;
  min-width: 0;
}
.part-title {
  font-size: var(--fs-sm);
  font-weight: 600;
}
.part-sub {
  font-weight: 400;
  color: var(--text-2);
}
.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.chips .chip {
  max-width: 100%;
  font-size: var(--fs-xs);
  color: var(--text);
  overflow-wrap: anywhere;
}
.mono {
  font-family: var(--font-mono);
}
/* the timeline scrolls inside its box: the dialog keeps its buttons in view */
.events {
  max-height: min(420px, 50vh);
  overflow-y: auto;
  border: 1px solid var(--border);
  border-radius: var(--radius);
}
.events thead th {
  position: sticky;
  top: 0;
  z-index: 1;
}
.ev-detail {
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
}
.none {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.ban-wrap {
  display: inline-flex;
}
</style>
