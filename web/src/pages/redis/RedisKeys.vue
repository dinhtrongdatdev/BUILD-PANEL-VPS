<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { RedisKey, RedisKeysResp, RedisScope } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import { toast } from '../../state/toast'
import { bytes, duration, num } from '../../utils/format'
import RedisValueDialog from './RedisValueDialog.vue'

// Keys in Redis: found by a pattern, looked into, deleted. With a scope only
// the project's or website's own, and "Xóa cache" deletes them all.
const props = defineProps<{
  scope: RedisScope
  /** what every key of the scope starts with ("" = all of Redis) */
  prefix: string
  /** a pattern to look for, set from outside */
  look?: string
}>()
const emit = defineEmits<{ changed: [] }>()

const text = ref('')
const data = shallowRef<RedisKeysResp | null>(null)
/** the pattern `data` was found with */
const found = ref('*')
const error = ref('')
const loading = ref(false)
const picked = ref<Set<string>>(new Set())
const viewing = shallowRef<RedisKey | null>(null)

const refOf = (k: RedisKey): string => `${k.db}/${k.id}`
const own = computed(() => !!(props.scope.project || props.scope.site))

/** What was typed as a pattern; a word alone is looked for anywhere. */
function pattern(): string {
  let t = text.value.trim()
  if (props.prefix && t.startsWith(props.prefix)) t = t.slice(props.prefix.length) || '*'
  if (!t) return '*'
  return /[*?[]/.test(t) ? t : `*${t.replaceAll('\\', '\\\\')}*`
}

async function find(match = pattern()): Promise<RedisKeysResp | null> {
  loading.value = true
  error.value = ''
  try {
    const r = await api.redisKeys(props.scope, match)
    data.value = r
    found.value = match
    picked.value = new Set()
    return r
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
    return null
  } finally {
    loading.value = false
  }
}
onMounted(() => void find())
watch(
  () => props.look,
  (l) => {
    if (l === undefined) return
    text.value = l
    void find()
  },
)

function toggle(k: RedisKey): void {
  const next = new Set(picked.value)
  if (!next.delete(refOf(k))) next.add(refOf(k))
  picked.value = next
}
const allPicked = computed(() => !!data.value?.keys.length && picked.value.size === data.value.keys.length)
function toggleAll(): void {
  picked.value = allPicked.value ? new Set() : new Set(data.value?.keys.map(refOf))
}

function about(k: RedisKey): string {
  const parts = [k.type, bytes(k.bytes), k.ttl < 0 ? 'không hết hạn' : `hết hạn sau ${duration(k.ttl)}`]
  if (k.db) parts.push(`database ${k.db}`)
  return parts.join(' · ')
}

// ---- deleting ----

interface Doomed {
  title: string
  match: string
  keys: RedisKey[]
  total: number
  complete: boolean
}
const doomed = shallowRef<Doomed | null>(null)
const deleting = ref(false)
const deleteError = ref('')

function ask(d: Doomed): void {
  deleteError.value = ''
  doomed.value = d
}

function askPicked(keys = data.value?.keys.filter((k) => picked.value.has(refOf(k))) ?? []): void {
  if (keys.length) ask({ title: `Xóa ${num(keys.length)} khóa?`, match: '', keys, total: keys.length, complete: true })
}

function askFound(): void {
  const d = data.value
  if (d) ask({ title: 'Xóa mọi khóa khớp mẫu?', match: found.value, keys: d.keys, total: d.total, complete: d.complete })
}

/** Everything of this project or website, counted anew. */
async function askAll(): Promise<void> {
  text.value = ''
  const r = await find('*')
  if (!r) return
  if (!r.total) toast.success('Không có khóa nào để xóa')
  else ask({ title: 'Xóa cache?', match: '*', keys: r.keys, total: r.total, complete: r.complete })
}

async function remove(): Promise<void> {
  const d = doomed.value
  if (!d) return
  deleting.value = true
  deleteError.value = ''
  try {
    const r = await api.redisKeysDelete(
      props.scope,
      d.match ? { match: d.match } : { keys: d.keys.map((k) => ({ db: k.db, id: k.id })) },
    )
    doomed.value = null
    viewing.value = null
    toast.success(`Đã xóa ${num(r.deleted)} khóa${r.complete ? '' : '. Vẫn còn khóa khớp: bấm xóa lần nữa để xóa tiếp'}`)
    emit('changed')
    void find(found.value)
  } catch (e) {
    if (!isHandled(e)) deleteError.value = errorMessage(e)
  } finally {
    deleting.value = false
  }
}
</script>

<template>
  <BaseCard title="Khóa trong Redis" flush
    :subtitle="prefix ? `Chỉ các khóa bắt đầu bằng ${prefix}` : 'Mọi khóa của tất cả project và website'">
    <template v-if="own" #actions>
      <BaseButton size="sm" variant="danger" :disabled="loading" @click="askAll">
        <template #icon><AppIcon name="trash" :size="14" /></template>
        Xóa cache
      </BaseButton>
    </template>

    <form class="bar" @submit.prevent="find()">
      <span v-if="prefix" class="prefix">{{ prefix }}</span>
      <input v-model="text" class="input is-mono find" type="text" autocomplete="off" autocapitalize="none" spellcheck="false" maxlength="150"
        aria-label="Tìm khóa" :placeholder="prefix ? 'product:* hoặc một từ' : 'shop:product:* hoặc một từ'" />
      <BaseButton type="submit" :loading="loading">
        <template #icon><AppIcon name="search" :size="14" /></template>
        Tìm
      </BaseButton>
    </form>

    <AlertBox v-if="error" tone="danger" class="note">{{ error }}</AlertBox>

    <template v-if="data">
      <div class="sum">
        <label v-if="data.keys.length" class="check">
          <input type="checkbox" :checked="allPicked" @change="toggleAll" />
          <span>{{ picked.size ? `Đã chọn ${num(picked.size)}` : 'Chọn hết' }}</span>
        </label>
        <span class="muted count">
          {{ data.complete ? '' : 'Hơn ' }}{{ num(data.total) }} khóa khớp{{ data.total > data.keys.length ? `, đang hiện ${num(data.keys.length)}` : '' }}
        </span>
        <BaseButton v-if="picked.size" size="sm" variant="danger" @click="askPicked()">Xóa khóa đã chọn</BaseButton>
        <BaseButton v-else-if="found !== '*' && data.total" size="sm" variant="danger" @click="askFound">Xóa mọi khóa khớp</BaseButton>
      </div>
      <ul v-if="data.keys.length" class="keys">
        <li v-for="k in data.keys" :key="refOf(k)" class="key">
          <label class="check">
            <input type="checkbox" :checked="picked.has(refOf(k))" :aria-label="`Chọn ${k.name}`" @change="toggle(k)" />
          </label>
          <button type="button" class="open" @click="viewing = k">
            <span class="name">{{ k.name }}</span>
            <span class="muted about">{{ about(k) }}</span>
          </button>
        </li>
      </ul>
      <p v-else class="muted none">
        {{ found === '*' ? (own ? 'Chưa có khóa nào. App đã chạy mà vẫn trống thì tiền tố trong app có thể khác.' : 'Redis đang trống.') : 'Không có khóa nào khớp.' }}
      </p>
    </template>
    <p v-else-if="loading" class="muted none">Đang tìm…</p>

    <RedisValueDialog :scope="scope" :item="viewing" @close="viewing = null" @remove="askPicked([$event])" @changed="find(found)" />

    <BaseModal :open="!!doomed" :title="doomed?.title ?? ''" size="md" :dismissible="!deleting" @close="doomed = null">
      <div v-if="doomed" class="doomed">
        <AlertBox v-if="deleteError" tone="danger">{{ deleteError }}</AlertBox>
        <p class="text">
          <strong>{{ doomed.complete ? '' : 'Hơn ' }}{{ num(doomed.total) }} khóa</strong> sẽ bị xóa và không lấy lại được<template v-if="doomed.total > 8">, ví dụ</template>:
        </p>
        <ul class="samples">
          <li v-for="k in doomed.keys.slice(0, 8)" :key="refOf(k)">{{ k.name }}</li>
        </ul>
        <AlertBox tone="warn">
          Cache thì app tự tạo lại. Nhưng nếu app để phiên đăng nhập, giỏ hàng hoặc hàng đợi trong các khóa này thì khách bị đăng
          xuất và việc đang chờ bị mất.
        </AlertBox>
      </div>
      <template #footer>
        <BaseButton :disabled="deleting" @click="doomed = null">Hủy</BaseButton>
        <BaseButton variant="danger" :loading="deleting" @click="remove">Xóa</BaseButton>
      </template>
    </BaseModal>
  </BaseCard>
</template>

<style scoped>
.bar {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 12px 14px;
}
.prefix {
  flex: none;
  max-width: 40%;
  overflow: hidden;
  text-overflow: ellipsis;
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.find {
  flex: 1 1 0;
  min-width: 0;
}
.note {
  margin: 0 14px 12px;
}
.sum {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 14px;
  min-height: 44px;
  padding: 6px 14px;
  border-top: 1px solid var(--border);
}
.count {
  flex: 1 1 auto;
}
.keys,
.samples {
  margin: 0;
  padding: 0;
  list-style: none;
}
.key {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 14px;
  border-top: 1px solid var(--border);
}
.open {
  flex: 1 1 0;
  display: grid;
  gap: 1px;
  min-width: 0;
  padding: 8px 0;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.name {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
.open:hover .name {
  color: var(--accent);
}
.muted {
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.none {
  margin: 0;
  padding: 14px;
  border-top: 1px solid var(--border);
}
.doomed {
  display: grid;
  gap: 12px;
}
.text {
  margin: 0;
}
.samples {
  max-height: 200px;
  overflow: auto;
  padding: 8px 10px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
</style>
