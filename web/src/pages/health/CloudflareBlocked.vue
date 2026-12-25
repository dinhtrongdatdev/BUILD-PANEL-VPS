<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { CloudflareBlocked, CloudflareBlockedResp } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import { useNow } from '../../composables/useNow'
import { usePolling } from '../../composables/usePolling'
import { confirmDialog } from '../../state/confirm'
import { toastError } from '../../state/toast'
import { dateTime, num, timeLeft } from '../../utils/format'
import { bulkToast } from '../security/attackers'

// The addresses refused at Cloudflare for this panel, newest first: which,
// why, for which domains and until when, with the way to let one back in.
// Mounted while its dialog is open.
const emit = defineEmits<{ changed: [] }>()

const PAGE = 6
const query = ref('')
const q = ref('')
const offset = ref(0)
const data = shallowRef<CloudflareBlockedResp | null>(null)
const error = ref('')
const unbanning = ref('')
const now = useNow()

const poll = usePolling(async (signal) => {
  try {
    const from = offset.value
    const r = await api.cloudflareBlocked({ q: q.value, limit: PAGE, offset: from }, { signal })
    if (!r.items.length && r.total > 0 && from > 0) {
      offset.value = Math.floor((r.total - 1) / PAGE) * PAGE // the list shrank
      return
    }
    data.value = r
    error.value = ''
  } catch (e) {
    if (!isHandled(e) && !data.value) error.value = errorMessage(e)
  }
}, 5000)
watch([q, offset], () => poll.refresh())

let wait: number | undefined
watch(query, (v) => {
  window.clearTimeout(wait)
  wait = window.setTimeout(() => {
    offset.value = 0
    q.value = v.replace(/[%_\\]/g, '').trim() // the server refuses wildcards
  }, 300)
})
onBeforeUnmount(() => window.clearTimeout(wait))

const items = computed(() => data.value?.items ?? [])
const total = computed(() => data.value?.total ?? 0)

const SHOWN = 3
function where(b: CloudflareBlocked): string {
  return b.domains.slice(0, SHOWN).join(', ') + (b.domains.length > SHOWN ? ` và ${num(b.domains.length - SHOWN)} tên miền khác` : '')
}

async function unban(b: CloudflareBlocked): Promise<void> {
  if (
    !(await confirmDialog({
      title: 'Gỡ chặn địa chỉ IP',
      message: `Gỡ chặn ${b.ip}? Địa chỉ này sẽ vào lại được website và máy chủ, cả qua Cloudflare.`,
      confirmText: 'Gỡ chặn',
    }))
  )
    return
  unbanning.value = b.ip
  try {
    bulkToast('unban', await api.firewallUnbanMany([b.ip]))
    poll.refresh()
    emit('changed')
  } catch (e) {
    toastError(e)
  } finally {
    unbanning.value = ''
  }
}
</script>

<template>
  <section class="blocked" aria-label="IP đang chặn ở Cloudflare">
    <div class="top">
      <h3 class="title">IP đang chặn ở Cloudflare{{ data ? ` (${num(data.all)})` : '' }}</h3>
      <input
        v-if="data && data.all > PAGE"
        v-model="query"
        class="input find"
        type="search"
        aria-label="Tìm theo IP hoặc lý do"
        placeholder="Tìm IP hoặc lý do…"
        autocomplete="off"
        spellcheck="false"
        maxlength="45"
      />
    </div>
    <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
    <p v-else-if="!data" class="muted">Đang tải…</p>
    <p v-else-if="!data.all" class="muted">Chưa có IP nào. IP bị chặn mà đi qua Cloudflare sẽ hiện ở đây.</p>
    <p v-else-if="!items.length" class="muted">Không có IP nào khớp “{{ q }}”.</p>
    <ul v-else class="rows">
      <li v-for="b in items" :key="b.ip" class="row">
        <div class="text">
          <strong class="ip">{{ b.ip }}</strong>
          <span>{{ b.reason || 'Không ghi lý do' }}</span>
          <span class="muted">{{ where(b) }}</span>
        </div>
        <div v-if="b.until" class="side">
          <span class="muted" :title="`Đến ${dateTime(b.until)}`">{{ timeLeft(b.until, now) }}</span>
          <BaseButton size="sm" :loading="unbanning === b.ip" :disabled="!!unbanning && unbanning !== b.ip" @click="unban(b)">
            Gỡ chặn<span class="sr-only"> {{ b.ip }}</span>
          </BaseButton>
        </div>
        <span v-else class="muted side">Đang gỡ ở Cloudflare…</span>
      </li>
    </ul>
    <div v-if="total > PAGE" class="foot muted">
      <span>{{ num(offset + 1) }}–{{ num(offset + items.length) }} / {{ num(total) }}</span>
      <BaseButton size="sm" :disabled="offset === 0" @click="offset = Math.max(0, offset - PAGE)">Trước</BaseButton>
      <BaseButton size="sm" :disabled="offset + PAGE >= total" @click="offset += PAGE">Sau</BaseButton>
    </div>
  </section>
</template>

<style scoped>
.blocked {
  display: grid;
  gap: 8px;
  min-width: 0;
}
.blocked p {
  margin: 0;
}
.top {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.title {
  font-size: var(--fs-md);
  font-weight: 600;
}
.find {
  flex: 0 1 220px;
  width: auto;
}
.muted {
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.rows {
  margin: 0;
  padding: 0;
  list-style: none;
  border: 1px solid var(--border);
  border-radius: var(--radius);
}
.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 12px;
  padding: 9px 12px;
  border-top: 1px solid var(--border);
}
.row:first-child {
  border-top: 0;
}
.text {
  flex: 1 1 200px;
  display: grid;
  gap: 1px;
  min-width: 0;
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
.ip {
  font-family: var(--font-mono);
}
.side {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  margin-left: auto;
}
.foot {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 6px;
}
.foot span {
  margin-right: auto;
}
</style>
