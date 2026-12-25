<script setup lang="ts">
import { computed, nextTick, ref, shallowRef, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Job, SwapStatus } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { fromMB } from '../../utils/format'
import JobLog from '../database/JobLog.vue'
import { isRunning } from '../database/shared'

// "Bật swap" on a VPS that has none: the size, with the one the server
// suggests for this RAM and disk already chosen, then the log of the job.
const props = defineProps<{ open: boolean }>()
const emit = defineEmits<{ close: []; done: [] }>()

const formId = useId()
const closeId = useId()
const sizeId = useId()

const status = shallowRef<SwapStatus | null>(null)
const size = ref(0)
const job = ref<Job | null>(null)
/** how the followed job ended: '' while it runs */
const result = ref<'' | 'done' | 'failed'>('')
const loadError = ref('')
const error = ref('')
const starting = ref(false)

let seq = 0
async function load(): Promise<void> {
  const mine = ++seq
  status.value = null
  loadError.value = ''
  try {
    const st = await api.swapStatus()
    if (mine !== seq) return
    status.value = st
    size.value = st.suggest_mb
    // started before, or in another tab: follow it
    if (isRunning(st.job)) job.value = st.job
  } catch (e) {
    if (mine === seq && !isHandled(e)) loadError.value = errorMessage(e)
  }
}

function reset(): void {
  job.value = null
  result.value = ''
  error.value = ''
  void load()
}
watch(
  () => props.open,
  (open) => {
    if (open) reset()
  },
  { immediate: true },
)

const canCreate = computed(() => !!status.value && !status.value.total_mb && !status.value.reason)
const heading = computed(() => {
  if (result.value === 'done') return 'Đã bật swap'
  if (result.value === 'failed') return 'Chưa bật được swap'
  return job.value ? 'Đang bật swap' : 'Bật swap'
})

async function focusFooter(): Promise<void> {
  await nextTick()
  document.getElementById(closeId)?.focus()
}

async function submit(): Promise<void> {
  if (starting.value || !canCreate.value || !size.value) return
  starting.value = true
  error.value = ''
  try {
    job.value = await api.swapCreate(size.value)
    void focusFooter()
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    starting.value = false
  }
}

function onFinished(j: Job): void {
  result.value = j.state === 'done' ? 'done' : 'failed'
  // also after a failure: swap may be on although fstab could not be written
  emit('done')
  void focusFooter()
}

function close(): void {
  if (!starting.value) emit('close')
}
</script>

<template>
  <BaseModal :open="open" :title="heading" size="md" :dismissible="!starting" :close-on-backdrop="false" @close="close">
    <div v-if="job" class="swap">
      <JobLog :key="job.id" :job="job" :show-title="false" @finished="onFinished" />
      <p v-if="result === 'done'" class="modal-text">Swap đã hoạt động và tự bật lại mỗi khi VPS khởi động.</p>
    </div>

    <AlertBox v-else-if="loadError" tone="danger">{{ loadError }}</AlertBox>
    <div v-else-if="!status" class="skeleton-stack" aria-hidden="true">
      <SkeletonBlock width="90%" />
      <SkeletonBlock width="70%" />
      <SkeletonBlock height="52px" />
    </div>
    <AlertBox v-else-if="status.total_mb" tone="info">VPS đã có {{ fromMB(status.total_mb) }} swap.</AlertBox>
    <AlertBox v-else-if="status.reason" tone="warn">{{ status.reason }}</AlertBox>

    <form v-else :id="formId" class="swap" novalidate @submit.prevent="submit">
      <p class="modal-text">
        Swap dùng một phần ổ đĩa làm vùng đệm khi RAM đầy, để kernel không giết ngay MariaDB hay app. Ổ đĩa chậm hơn RAM
        nhiều nên swap không thay được RAM: nếu VPS thường xuyên đầy RAM, hãy giảm tải hoặc nâng RAM.
      </p>
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <div class="field">
        <span :id="sizeId" class="field-label">Dung lượng</span>
        <div class="sizes" role="radiogroup" :aria-labelledby="sizeId" :aria-describedby="`${sizeId}-hint`">
          <label v-for="s in status.sizes" :key="s" class="size" :class="{ 'is-on': size === s }">
            <input v-model="size" type="radio" :name="sizeId" :value="s" :disabled="starting" />
            <span class="size-text">
              <span class="size-name">{{ fromMB(s) }}</span>
              <span v-if="s === status.suggest_mb" class="size-note">Gợi ý cho VPS này</span>
            </span>
            <AppIcon v-if="size === s" class="size-mark" name="check-circle" :size="18" />
          </label>
        </div>
        <p :id="`${sizeId}-hint`" class="field-hint">
          Tính theo {{ fromMB(status.mem_mb) }} RAM và {{ fromMB(status.free_mb) }} ổ đĩa còn trống. Dung lượng đã chọn
          được giữ chỗ trên ổ đĩa.
        </p>
      </div>
    </form>

    <template #footer>
      <template v-if="job">
        <BaseButton v-if="result === 'failed'" @click="reset">Thử lại</BaseButton>
        <BaseButton :id="closeId" :variant="result === 'done' ? 'primary' : 'secondary'" @click="close">
          {{ result === 'done' ? 'Xong' : 'Đóng' }}
        </BaseButton>
      </template>
      <template v-else>
        <BaseButton :disabled="starting" @click="close">{{ canCreate ? 'Hủy' : 'Đóng' }}</BaseButton>
        <BaseButton v-if="loadError" variant="primary" @click="load">Thử lại</BaseButton>
        <BaseButton v-else-if="canCreate" type="submit" :form="formId" variant="primary" :loading="starting">
          Bật swap {{ fromMB(size) }}
        </BaseButton>
      </template>
    </template>
  </BaseModal>
</template>

<style scoped>
.swap {
  display: grid;
  gap: 14px;
  min-width: 0;
}
/* radio options drawn as cards, as the release in the install dialog */
.sizes {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 150px), 1fr));
  gap: 8px;
}
.size {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  min-height: 52px;
  padding: 9px 12px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius);
  background: var(--surface);
  cursor: pointer;
}
.size:hover {
  border-color: var(--text-3);
}
.size.is-on {
  border-color: var(--accent);
  background: var(--accent-soft);
  box-shadow: inset 0 0 0 1px var(--accent);
}
.size input {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  margin: 0;
  opacity: 0;
  cursor: inherit;
}
.size:has(input:focus-visible) {
  outline: 2px solid var(--focus);
  outline-offset: 2px;
}
.size-text {
  flex: 1;
  display: grid;
  gap: 1px;
  min-width: 0;
}
.size-name {
  font-size: var(--fs-sm);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.size.is-on .size-name {
  color: var(--accent);
}
.size-note {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.size-mark {
  flex: none;
  color: var(--accent);
}
</style>
