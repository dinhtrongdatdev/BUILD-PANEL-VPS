<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, watch } from 'vue'
import { errorMessage, isHandled } from '../../api/http'
import type { DomainCheck } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import type { IconName } from '../../components/ui/icons'
import { toast } from '../../state/toast'
import { copyText } from '../../utils/clipboard'
import { cachedCheck, checkDomain, foreign, recordType, verdict } from './dns'
import type { DomainItem } from './form'

// Under a list of domains: where each one points (this VPS, another machine,
// nowhere yet), and the VPS's addresses to put in the DNS records. Checks run
// a moment after the list stops changing (`delay`), so typing does not fire
// a lookup per keystroke.
const props = withDefaults(
  defineProps<{
    items: DomainItem[]
    /** this VPS's public addresses; taken from the answers when not given */
    serverIps?: string[]
    delay?: number
    showIps?: boolean
    /** the first name is the website's main one */
    showMain?: boolean
  }>(),
  { serverIps: () => [], delay: 600, showIps: true, showMain: true },
)

type State =
  | { kind: 'pending' }
  | { kind: 'loading' }
  | { kind: 'done'; result: DomainCheck }
  | { kind: 'failed'; message: string }

const states = shallowRef<Record<string, State>>({})
let timer: number | undefined
let alive = true

/** what is looked up for a name: a wildcard is checked through one name under it */
const probe = (d: string): string => (d.startsWith('*.') ? `www.${d.slice(2)}` : d)

/** the names worth asking about */
const checkable = computed(() => props.items.filter((i) => !i.error && i.domain).map((i) => probe(i.domain)))

function set(domain: string, st: State): void {
  if (!alive || !checkable.value.includes(domain)) return
  states.value = { ...states.value, [domain]: st }
}

function run(force: boolean): void {
  for (const d of checkable.value) {
    const st = states.value[d]
    if (!force && st && st.kind !== 'pending') continue
    set(d, { kind: 'loading' })
    checkDomain(d, force).then(
      (result) => set(d, { kind: 'done', result }),
      (e: unknown) => {
        if (!isHandled(e)) set(d, { kind: 'failed', message: errorMessage(e) })
      },
    )
  }
}

watch(
  () => checkable.value.join(' '),
  () => {
    window.clearTimeout(timer)
    // what is already known shows at once; the rest waits for the typing to settle
    const next: Record<string, State> = {}
    for (const d of checkable.value) {
      const hit = cachedCheck(d)
      next[d] = states.value[d] ?? (hit ? { kind: 'done', result: hit } : { kind: 'pending' })
    }
    states.value = next
    if (Object.values(next).some((s) => s.kind === 'pending')) {
      timer = window.setTimeout(() => run(false), props.delay)
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  alive = false
  window.clearTimeout(timer)
})

function recheck(): void {
  window.clearTimeout(timer)
  run(true)
}

interface View {
  tone: 'ok' | 'warn' | 'danger' | 'muted'
  /** null: a spinner (being checked) */
  icon: IconName | null
  text: string
}

function view(item: DomainItem): View {
  if (item.error) return { tone: 'danger', icon: 'x-circle', text: item.error }
  const st = states.value[probe(item.domain)]
  if (!st || st.kind === 'pending' || st.kind === 'loading')
    return { tone: 'muted', icon: null, text: 'đang kiểm tra DNS…' }
  if (st.kind === 'failed') return { tone: 'muted', icon: 'info', text: `không kiểm tra được: ${st.message}` }
  const r = st.result
  switch (verdict(r)) {
    case 'here':
      return { tone: 'ok', icon: 'check-circle', text: 'trỏ về VPS này' }
    case 'mixed':
      return { tone: 'warn', icon: 'alert', text: `trỏ về VPS này, nhưng cũng trỏ về ${foreign(r).join(', ')}` }
    case 'elsewhere':
      return { tone: 'warn', icon: 'alert', text: `đang trỏ về ${r.addresses.join(', ')}` }
    default:
      return { tone: 'muted', icon: 'info', text: 'chưa có DNS (chưa có bản ghi A/AAAA)' }
  }
}

const rows = computed(() =>
  props.items.map((item, i) => ({ key: item.domain || item.input, item, main: props.showMain && i === 0, view: view(item) })),
)

const ips = computed(() => {
  if (props.serverIps.length) return props.serverIps
  for (const st of Object.values(states.value)) {
    if (st.kind === 'done' && st.result.server_ips.length) return st.result.server_ips
  }
  return []
})

async function copy(ip: string): Promise<void> {
  if (await copyText(ip)) toast.success(`Đã sao chép ${ip}`)
  else toast.error('Trình duyệt không cho sao chép. Hãy chọn và sao chép thủ công.')
}
</script>

<template>
  <div class="dns">
    <ul v-if="items.length" class="dns-list" aria-label="Trạng thái DNS của các tên miền">
      <li v-for="r in rows" :key="r.key" class="dns-row">
        <span class="dns-name">
          <span class="dns-domain">{{ r.item.domain || r.item.input }}</span>
          <span v-if="r.main" class="dns-main">chính</span>
          <span v-if="r.item.converted" class="dns-from">({{ r.item.input }})</span>
        </span>
        <span class="dns-state" :class="`is-${r.view.tone}`">
          <AppIcon v-if="r.view.icon" :name="r.view.icon" :size="14" />
          <span v-else class="spinner dns-spin" aria-hidden="true" />
          <span>{{ r.view.text }}</span>
        </span>
      </li>
    </ul>

    <div v-if="showIps && ips.length" class="dns-ips">
      <span class="dns-ips-label">IP của VPS:</span>
      <ul class="dns-ip-list">
        <li v-for="ip in ips" :key="ip" class="dns-ip">
          <span class="dns-type">{{ recordType(ip) }}</span>
          <code>{{ ip }}</code>
          <button
            type="button"
            class="icon-btn icon-btn-sm"
            :aria-label="`Sao chép ${ip}`"
            title="Sao chép"
            @click="copy(ip)"
          >
            <AppIcon name="copy" :size="13" />
          </button>
        </li>
      </ul>
    </div>
    <p v-if="showIps && ips.length" class="dns-hint">
      Tại nơi quản lý tên miền, tạo bản ghi A (IPv4) hoặc AAAA (IPv6) cho từng tên miền, trỏ về địa chỉ trên. Bản ghi
      mới thường cần vài phút để có hiệu lực.
      <button v-if="checkable.length" type="button" class="link dns-recheck" @click="recheck">Kiểm tra lại DNS</button>
    </p>
    <p v-else-if="checkable.length" class="dns-hint">
      <button type="button" class="link dns-recheck" @click="recheck">Kiểm tra lại DNS</button>
    </p>
  </div>
</template>

<style scoped>
.dns {
  display: grid;
  gap: 8px;
  min-width: 0;
}
.dns-list {
  display: grid;
  gap: 0;
  margin: 0;
  padding: 0;
  list-style: none;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--surface-2);
}
.dns-row {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: 2px 12px;
  padding: 6px 10px;
  border-top: 1px solid var(--border);
  font-size: var(--fs-sm);
}
.dns-row:first-child {
  border-top: 0;
}
.dns-name {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 2px 6px;
  min-width: 0;
}
.dns-domain {
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  font-weight: 600;
  overflow-wrap: anywhere;
}
.dns-main {
  padding: 0 6px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent);
  font-size: 0.6875rem;
  font-weight: 600;
  line-height: 1.5;
}
.dns-from {
  font-size: var(--fs-xs);
  color: var(--text-3);
  overflow-wrap: anywhere;
}
.dns-state {
  display: inline-flex;
  align-items: flex-start;
  gap: 5px;
  min-width: 0;
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
.dns-state .icon {
  margin-top: 1px;
}
.dns-state.is-ok {
  color: var(--ok);
}
.dns-state.is-warn {
  color: var(--warn);
}
.dns-state.is-danger {
  color: var(--danger);
}
.dns-state.is-muted {
  color: var(--text-2);
}
.dns-spin {
  width: 11px;
  height: 11px;
  margin-top: 2px;
  border-width: 1.5px;
}
.dns-ips {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 8px;
  font-size: var(--fs-sm);
}
.dns-ips-label {
  font-weight: 500;
}
.dns-ip-list {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 6px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.dns-ip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
  padding: 0 0 0 8px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--surface);
}
.dns-ip code {
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
.dns-type {
  font-size: 0.6875rem;
  font-weight: 600;
  color: var(--text-3);
}
.dns-hint {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.dns-recheck {
  margin-left: 4px;
  font-size: var(--fs-xs);
  white-space: nowrap;
}
</style>
