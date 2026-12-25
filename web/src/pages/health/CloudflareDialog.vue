<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { CloudflareConn, CloudflareResp } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { toast } from '../../state/toast'
import { num } from '../../utils/format'
import CloudflareBlocked from './CloudflareBlocked.vue'

// The addresses refused at Cloudflare, and the connected accounts that do it.
const props = defineProps<{ open: boolean; data: CloudflareResp | null }>()
const emit = defineEmits<{ close: []; changed: [r: CloudflareResp]; unbanned: [] }>()

// Cloudflare's own form, with the name and the permissions filled in.
const KEYS = [
  { key: 'zone', type: 'read' },
  { key: 'firewall_services', type: 'edit' },
  { key: 'zone_settings', type: 'edit' },
]
const CREATE = `https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=${encodeURIComponent(JSON.stringify(KEYS))}&accountId=%2A&zoneId=all&name=VPanel`

const conns = computed(() => props.data?.conns ?? [])
const adding = ref(false)
const token = ref('')
const error = ref('')
const busy = ref(false)
const removing = ref('')

watch(
  () => props.open,
  (o) => {
    if (!o) return
    adding.value = false
    token.value = ''
    error.value = ''
    removing.value = ''
  },
)
const form = computed(() => adding.value || !conns.value.length)

const SHOWN = 6
function zones(k: CloudflareConn): string {
  const names = k.zones.slice(0, SHOWN).map((z) => z.name)
  return names.join(', ') + (k.zones.length > SHOWN ? ` và ${num(k.zones.length - SHOWN)} tên miền khác` : '')
}

async function run(job: () => Promise<CloudflareResp>, done: string): Promise<void> {
  busy.value = true
  error.value = ''
  try {
    emit('changed', await job())
    toast.success(done)
    adding.value = false
    token.value = ''
    removing.value = ''
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}
function connect(): void {
  if (!token.value.trim()) {
    error.value = 'Dán API Token vào ô bên dưới'
    return
  }
  void run(() => api.cloudflareConnect(token.value.trim()), 'Đã kết nối Cloudflare')
}
</script>

<template>
  <BaseModal :open="open" title="Chặn IP ngay tại Cloudflare" size="md" :dismissible="!busy" @close="emit('close')">
    <div class="box">
      <p class="muted">
        IP bị chặn mà đi qua Cloudflare sẽ được đưa lên Cloudflare trong khoảng 15 giây, nên không còn tới VPS. Gỡ chặn hoặc
        hết hạn thì panel tự gỡ luôn ở Cloudflare.
      </p>
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>

      <CloudflareBlocked v-if="conns.length" @changed="emit('unbanned')" />

      <h3 v-if="conns.length" class="title">Tài khoản đã kết nối</h3>
      <ul v-if="conns.length" class="list">
        <li v-for="k in conns" :key="k.id">
          <div class="head">
            <strong>{{ k.account || 'Cloudflare' }}</strong>
            <BaseBadge v-if="k.removing" tone="neutral">Đang gỡ luật</BaseBadge>
            <BaseBadge v-else-if="k.error" tone="danger">Lỗi</BaseBadge>
            <BaseBadge v-else tone="ok">Đang hoạt động</BaseBadge>
            <span class="muted">đang chặn {{ num(k.rules) }} mục</span>
          </div>
          <p class="muted">{{ zones(k) }}</p>
          <p v-if="k.error" class="bad">{{ k.error }}</p>
          <p v-else-if="!k.levels" class="muted">Token thiếu quyền Zone Settings Edit nên không bật được Under Attack.</p>
          <div v-if="removing === k.id" class="acts">
            <span class="muted ask">Gỡ mọi luật panel đã tạo rồi quên token này?</span>
            <BaseButton size="sm" :disabled="busy" @click="removing = ''">Không</BaseButton>
            <BaseButton size="sm" variant="danger" :loading="busy" @click="run(() => api.cloudflareRemove(k.id), 'Đang ngắt kết nối')">Ngắt kết nối</BaseButton>
          </div>
          <div v-else-if="!k.removing" class="acts">
            <BaseButton size="sm" variant="ghost" :disabled="busy" @click="removing = k.id">Ngắt kết nối</BaseButton>
          </div>
        </li>
      </ul>
      <AlertBox v-if="conns.length && data?.missing.length" tone="warn">
        Chưa có token quản lý: {{ data.missing.slice(0, 5).join(', ') }}{{ data.missing.length > 5 ? '…' : '' }}. IP bị chặn ở
        đó chỉ bị từ chối trên VPS.
      </AlertBox>

      <form v-if="form" class="form" novalidate @submit.prevent="connect">
        <ol class="steps">
          <li>
            Mở <a :href="CREATE" target="_blank" rel="noopener noreferrer">trang tạo token của Cloudflare</a>: tên và quyền đã
            được điền sẵn (Zone Read, Firewall Services Edit, Zone Settings Edit).
          </li>
          <li>Bấm Continue to summary, rồi Create Token, rồi sao chép token.</li>
          <li>Dán vào đây. Token được mã hóa khi lưu và không hiện lại.</li>
        </ol>
        <FormField v-slot="f" label="API Token" hint="Panel thử tạo rồi xóa ngay một luật cho địa chỉ không ai dùng để kiểm tra quyền.">
          <input :id="f.id" v-model="token" class="input is-mono" type="password" autocomplete="off" spellcheck="false" maxlength="200" :aria-describedby="f.describedby" :disabled="busy" />
        </FormField>
        <BaseButton type="submit" variant="primary" class="submit" :loading="busy">Kết nối</BaseButton>
      </form>
      <button v-else type="button" class="link add" @click="adding = true">
        <AppIcon name="plus" :size="14" /> Thêm tài khoản hoặc thay token
      </button>
    </div>
    <template #footer><BaseButton :disabled="busy" @click="emit('close')">Đóng</BaseButton></template>
  </BaseModal>
</template>

<style scoped>
.box,
.form {
  display: grid;
  gap: 14px;
}
.box p {
  margin: 0;
}
.title {
  margin-bottom: -6px;
  font-size: var(--fs-md);
  font-weight: 600;
}
.muted {
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.bad {
  color: var(--danger);
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
.list {
  display: grid;
  gap: 10px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.list li {
  display: grid;
  gap: 4px;
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
}
.head,
.acts {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 8px;
}
.acts {
  justify-content: flex-end;
}
.ask {
  flex: 1 1 180px;
}
.steps {
  display: grid;
  gap: 6px;
  margin: 0;
  padding-left: 20px;
  font-size: var(--fs-sm);
}
.submit,
.add {
  justify-self: start;
}
</style>
