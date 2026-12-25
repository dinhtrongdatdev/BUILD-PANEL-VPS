<script setup lang="ts">
import { computed } from 'vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import { toast } from '../../state/toast'
import { copyText } from '../../utils/clipboard'
import type { DomainItem } from './form'
import { recordType } from './shared'

// Under a list of domains: the names that need a look (wrong, or written in
// another way), and the VPS's addresses to put in the DNS records. Where a
// name points is not shown: behind Cloudflare or another proxy DNS answers
// with the proxy's addresses, so a website that works looked misconfigured.
const props = withDefaults(
  defineProps<{
    /** the names being typed; none where they are settled already */
    items?: DomainItem[]
    /** this VPS's public addresses */
    serverIps?: string[]
  }>(),
  { items: () => [], serverIps: () => [] },
)

const notes = computed(() => props.items.filter((i) => i.error || i.converted))

async function copy(ip: string): Promise<void> {
  if (await copyText(ip)) toast.success(`Đã sao chép ${ip}`)
  else toast.error('Trình duyệt không cho sao chép. Hãy chọn và sao chép thủ công.')
}
</script>

<template>
  <div v-if="notes.length || serverIps.length" class="dns">
    <ul v-if="notes.length" class="dns-list" aria-label="Tên miền cần xem lại">
      <li v-for="i in notes" :key="i.domain || i.input" class="dns-row">
        <span class="dns-domain">{{ i.input }}</span>
        <span v-if="i.error" class="dns-error">
          <AppIcon name="x-circle" :size="14" />
          <span>{{ i.error }}</span>
        </span>
        <span v-else class="dns-as">sẽ dùng <span class="dns-domain">{{ i.domain }}</span></span>
      </li>
    </ul>

    <template v-if="serverIps.length">
      <div class="dns-ips">
        <span class="dns-ips-label">IP của VPS:</span>
        <ul class="dns-ip-list">
          <li v-for="ip in serverIps" :key="ip" class="dns-ip">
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
      <p class="dns-hint">
        Tên miền mới: tại nơi quản lý tên miền, tạo bản ghi A (IPv4) hoặc AAAA (IPv6) trỏ về địa chỉ trên. Bản ghi mới
        thường cần vài phút để có hiệu lực.
      </p>
    </template>
  </div>
</template>

<style scoped>
.dns {
  display: grid;
  gap: 8px;
  min-width: 0;
}
.dns-list {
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
  font-size: var(--fs-xs);
}
.dns-row:first-child {
  border-top: 0;
}
.dns-domain {
  font-family: var(--font-mono);
  font-weight: 600;
  overflow-wrap: anywhere;
}
.dns-error {
  display: inline-flex;
  align-items: flex-start;
  gap: 5px;
  min-width: 0;
  color: var(--danger);
  overflow-wrap: anywhere;
}
.dns-error .icon {
  margin-top: 1px;
}
.dns-as {
  min-width: 0;
  color: var(--text-2);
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
</style>
