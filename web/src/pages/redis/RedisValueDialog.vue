<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { RedisKey, RedisScope, RedisValue } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import { toast } from '../../state/toast'
import { bytes, duration, num } from '../../utils/format'

// What one key holds, how long it lives, and a new time to live.
const props = defineProps<{ scope: RedisScope; item: RedisKey | null }>()
const emit = defineEmits<{ close: []; remove: [key: RedisKey]; changed: [] }>()

const TYPES: Record<string, string> = {
  string: 'chuỗi',
  hash: 'bảng (hash)',
  list: 'danh sách (list)',
  set: 'tập hợp (set)',
  zset: 'xếp hạng (sorted set)',
  stream: 'luồng (stream)',
}
const TTLS = [
  { sec: 60, label: '1 phút' },
  { sec: 600, label: '10 phút' },
  { sec: 3600, label: '1 giờ' },
  { sec: 86_400, label: '1 ngày' },
  { sec: 604_800, label: '7 ngày' },
  { sec: 0, label: 'Không hết hạn' },
]

const value = shallowRef<RedisValue | null>(null)
const error = ref('')
const ttl = ref(3600)
const saving = ref(false)

async function load(k: RedisKey): Promise<void> {
  try {
    const v = await api.redisValue(props.scope, k)
    if (props.item === k) value.value = v
  } catch (e) {
    if (props.item === k && !isHandled(e)) error.value = errorMessage(e)
  }
}
watch(
  () => props.item,
  (k) => {
    value.value = null
    error.value = ''
    if (k) void load(k)
  },
)

const text = computed(() => {
  const v = value.value
  const s = v?.items[0]?.value ?? ''
  if (!/^\s*[[{]/.test(s) || v?.items[0]?.cut) return s
  try {
    return JSON.stringify(JSON.parse(s), null, 2)
  } catch {
    return s
  }
})

async function setTtl(): Promise<void> {
  const k = props.item
  if (!k) return
  saving.value = true
  error.value = ''
  try {
    await api.redisTtl(props.scope, k, ttl.value)
    toast.success(ttl.value ? 'Đã đặt thời hạn' : 'Khóa sẽ không hết hạn')
    emit('changed')
    void load(k)
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <BaseModal :open="!!item" title="Xem khóa" size="lg" @close="emit('close')">
    <div v-if="item" class="box">
      <p class="name">{{ item.name }}</p>
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <template v-if="value">
        <p class="muted">
          {{ TYPES[value.type] ?? value.type }} ·
          {{ value.type === 'string' ? `${bytes(value.length)}` : `${num(value.length)} phần tử` }} · chiếm {{ bytes(value.bytes) }} RAM ·
          {{ value.ttl < 0 ? 'không hết hạn' : `hết hạn sau ${duration(value.ttl)}` }} · database {{ value.db }}
        </p>
        <template v-if="value.type === 'string'">
          <pre class="value">{{ text }}</pre>
          <p v-if="value.items[0]?.cut" class="muted">Chỉ hiện phần đầu.</p>
        </template>
        <template v-else-if="value.items.length">
          <div class="value">
            <div v-for="(it, i) in value.items" :key="i" class="item">
              <span v-if="it.field" class="field">{{ it.field }}</span>
              <span>{{ it.value }}{{ it.cut ? '…' : '' }}</span>
            </div>
          </div>
          <p v-if="value.length > value.items.length" class="muted">Hiện {{ num(value.items.length) }} trong {{ num(value.length) }} phần tử.</p>
        </template>
        <p v-else class="muted">Không xem được nội dung của loại dữ liệu này.</p>
        <div class="ttl">
          <label for="redis-ttl">Đặt thời hạn</label>
          <select id="redis-ttl" v-model="ttl" class="input" :disabled="saving">
            <option v-for="t in TTLS" :key="t.sec" :value="t.sec">{{ t.label }}</option>
          </select>
          <BaseButton size="sm" :loading="saving" @click="setTtl">Đặt</BaseButton>
        </div>
      </template>
      <p v-else-if="!error" class="muted">Đang đọc…</p>
    </div>
    <template #footer>
      <BaseButton variant="danger" class="left" @click="item && emit('remove', item)">Xóa khóa</BaseButton>
      <BaseButton @click="emit('close')">Đóng</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.box {
  display: grid;
  gap: 10px;
}
.name {
  margin: 0;
  font-family: var(--font-mono);
  font-weight: 600;
  overflow-wrap: anywhere;
}
.muted {
  margin: 0;
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.value {
  max-height: 340px;
  margin: 0;
  padding: 10px;
  overflow: auto;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--bg);
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.item {
  padding: 4px 0;
}
.item + .item {
  border-top: 1px solid var(--border);
}
.field {
  margin-right: 10px;
  color: var(--text-2);
}
.ttl {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.ttl .input {
  width: auto;
}
.left {
  margin-right: auto;
}
</style>
