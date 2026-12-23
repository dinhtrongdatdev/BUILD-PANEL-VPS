<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { CloudflareResp, TrafficSuspect, TrafficSuspectsResp } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import { useNow } from '../../composables/useNow'
import { usePolling } from '../../composables/usePolling'
import { num, timeAgo } from '../../utils/format'
import BanManyDialog from '../security/BanManyDialog.vue'
import CloudflareDialog from './CloudflareDialog.vue'
import NeverBanDialog from './NeverBanDialog.vue'

// "IP nghi tấn công": addresses that sent far more than the website's busiest
// visitor usually does, with the reasons, and what can be done about them.
const emit = defineEmits<{ banned: [] }>()

const SHOWN = 5
const data = shallowRef<TrafficSuspectsResp | null>(null)
const cf = shallowRef<CloudflareResp | null>(null)
const cfOpen = ref(false)
const error = ref('')
const all = ref(false)
const now = useNow()

const poll = usePolling(async (signal) => {
  try {
    const [s, k] = await Promise.all([api.trafficSuspects({ signal }), api.cloudflare({ signal })])
    data.value = s
    cf.value = k
    error.value = ''
  } catch (e) {
    if (!isHandled(e) && !data.value) error.value = errorMessage(e)
  }
}, 15_000)
defineExpose({ refresh: () => poll.refresh() })

const items = computed(() => data.value?.items ?? [])
const shown = computed(() => (all.value ? items.value : items.value.slice(0, SHOWN)))
const id = (s: TrafficSuspect): string => `${s.site} ${s.ip}`

const banIps = ref<string[]>([])
/** strong signs, still coming, not banned */
const urgent = computed(() => [
  ...new Set(items.value.filter((s) => s.level === 2 && !s.banned && now.value - s.last < 600).map((s) => s.ip)),
])
function onBanned(): void {
  banIps.value = []
  poll.refresh()
  emit('banned')
}

const neverOpen = ref(false)
const neverAdd = ref('')
function spare(ip: string): void {
  neverAdd.value = ip
  neverOpen.value = true
}
function onNever(r: TrafficSuspectsResp): void {
  data.value = r
  emit('banned')
}
</script>

<template>
  <BaseCard title="IP nghi tấn công" flush subtitle="Gửi vượt xa mức khách bận nhất lúc bình thường. Website đặt Tự chặn thì panel chặn luôn">
    <template #actions>
      <BaseButton size="sm" :disabled="!data" @click="spare('')">
        <template #icon><AppIcon name="shield" :size="14" /></template>
        Không bao giờ chặn{{ data?.never.length ? ` (${num(data.never.length)})` : '' }}
      </BaseButton>
      <BaseButton size="sm" :disabled="!cf" @click="cfOpen = true">
        <template #icon><AppIcon :name="cf?.conns.some((k) => k.error) ? 'alert' : 'globe'" :size="14" /></template>
        {{ cf?.conns.length ? `Cloudflare: chặn ${num(cf.blocked)} IP` : 'Kết nối Cloudflare' }}
      </BaseButton>
      <BaseButton v-if="urgent.length > 1" size="sm" variant="danger" @click="banIps = urgent.slice(0, 200)">
        Chặn cả {{ num(Math.min(urgent.length, 200)) }} IP
      </BaseButton>
    </template>

    <AlertBox v-if="error" tone="danger" class="note">{{ error }}</AlertBox>
    <AlertBox v-if="data?.block_error" tone="danger" class="note">
      nginx chưa nhận danh sách chặn nên IP đi qua Cloudflare vẫn vào được website: {{ data.block_error }}
    </AlertBox>
    <ul v-if="items.length" class="list">
      <li v-for="s in shown" :key="id(s)" class="item">
        <div class="who">
          <span class="ip">{{ s.ip }}</span>
          <BaseBadge v-if="s.level === 2" tone="danger">Nghi tấn công</BaseBadge>
          <BaseBadge v-else tone="warn">Gửi nhiều</BaseBadge>
          <BaseBadge tone="neutral">{{ s.proxied ? 'Qua Cloudflare' : 'Vào thẳng' }}</BaseBadge>
          <span class="muted">{{ s.domain || s.site }} · {{ timeAgo(Math.min(s.last, now), now) }}</span>
        </div>
        <p class="why">{{ s.reason }}</p>
        <div class="acts">
          <BaseBadge v-if="s.banned" tone="danger"><AppIcon name="ban" :size="13" />{{ s.at_cloudflare ? 'Đang chặn ở Cloudflare' : 'Đang chặn' }}</BaseBadge>
          <template v-else>
            <BaseButton size="sm" variant="ghost" @click="spare(s.ip)">Bỏ qua IP này</BaseButton>
            <BaseButton size="sm" @click="banIps = [s.ip]">
              <template #icon><AppIcon name="ban" :size="14" /></template>
              Chặn
            </BaseButton>
          </template>
        </div>
      </li>
    </ul>
    <p v-else-if="data" class="muted none">Không có IP nào gửi bất thường trong 7 ngày qua.</p>
    <p v-else-if="!error" class="muted none">Đang tải…</p>
    <button v-if="items.length > SHOWN" type="button" class="link more" @click="all = !all">
      {{ all ? 'Thu gọn' : `Xem cả ${num(items.length)} IP trong 7 ngày` }}
    </button>

    <BanManyDialog :open="banIps.length > 0" :ips="banIps" @close="banIps = []" @done="onBanned" />
    <CloudflareDialog :open="cfOpen" :data="cf" @close="cfOpen = false" @changed="(r) => (cf = r)" />
    <NeverBanDialog :open="neverOpen" :items="data?.never ?? []" :add="neverAdd" @close="neverOpen = false" @saved="onNever" />
  </BaseCard>
</template>

<style scoped>
.card :deep(.card-actions) {
  flex-wrap: wrap;
}
.list {
  margin: 0;
  padding: 0;
  list-style: none;
}
.item {
  display: grid;
  grid-template: 'who acts' auto 'why acts' auto / 1fr auto;
  gap: 2px 14px;
  align-items: center;
  padding: 10px 14px;
}
.item + .item {
  border-top: 1px solid var(--border);
}
.who {
  grid-area: who;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 8px;
}
.ip {
  font-family: var(--font-mono);
  font-weight: 600;
  overflow-wrap: anywhere;
}
.why {
  grid-area: why;
  margin: 0;
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
.acts {
  grid-area: acts;
  display: flex;
  gap: 6px;
}
.muted {
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.none {
  margin: 0;
  padding: 14px;
}
.note {
  margin: 12px 14px;
}
.more {
  padding: 10px 14px;
}
@media (max-width: 720px) {
  .item {
    grid-template: 'who' auto 'why' auto 'acts' auto / 1fr;
  }
  .acts {
    justify-content: flex-end;
  }
}
</style>
