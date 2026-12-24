<script setup lang="ts">
import { onMounted, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Job, PhpExtension } from '../../api/types'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { toastError } from '../../state/toast'

// Ứng dụng → PHP → Extension: what php-fpm loads for one version. Switching
// one on installs its package when it is not there yet (a job); the
// version's websites restart afterwards.
const props = defineProps<{ version: string; busy: boolean }>()
const emit = defineEmits<{ started: [job: Job] }>()

const items = shallowRef<PhpExtension[] | null>(null)
const error = ref('')
const pending = ref('')

async function load(): Promise<void> {
  try {
    items.value = await api.phpExtensions(props.version)
    error.value = ''
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  }
}

onMounted(load)
watch(
  () => props.version,
  () => {
    items.value = null
    void load()
  },
)
// A job just finished: show the result.
watch(
  () => props.busy,
  (b, was) => {
    if (was && !b) void load()
  },
)

async function toggle(x: PhpExtension): Promise<void> {
  if (pending.value || props.busy) return
  pending.value = x.module
  try {
    const { job } = await api.setPhpExtension(props.version, x.module, !x.enabled)
    emit('started', job)
  } catch (e) {
    toastError(e)
  } finally {
    pending.value = ''
  }
}

defineExpose({ reload: load })
</script>

<template>
  <BaseCard
    :title="`Extension của PHP ${version}`"
    subtitle="Áp dụng cho mọi website dùng phiên bản này; các website đó khởi động lại PHP sau khi đổi."
    flush
  >
    <EmptyState v-if="error && !items" icon="alert" title="Không tải được danh sách extension">{{ error }}</EmptyState>
    <div v-else class="table-wrap">
      <table role="table" class="table folds">
        <thead role="rowgroup">
          <tr role="row">
            <th role="columnheader" scope="col">Extension</th>
            <th role="columnheader" scope="col">Trạng thái</th>
            <th role="columnheader" scope="col">Gói</th>
            <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
          </tr>
        </thead>
        <tbody role="rowgroup">
          <template v-if="items">
            <tr role="row" v-for="x in items" :key="x.module">
              <td role="cell">
                <span class="is-strong mono">{{ x.module }}</span>
                <span class="cell-sub">{{ x.label }}</span>
              </td>
              <td role="cell" data-label="Trạng thái">
                <BaseBadge v-if="x.builtin" tone="ok">Dựng sẵn</BaseBadge>
                <BaseBadge v-else-if="x.enabled" tone="ok">Đang bật</BaseBadge>
                <BaseBadge v-else-if="x.installed" tone="neutral">Đã tắt</BaseBadge>
                <BaseBadge v-else tone="neutral">Chưa cài</BaseBadge>
              </td>
              <td role="cell" class="mono muted" data-label="Gói">{{ x.package || '–' }}</td>
              <td role="cell" class="is-action">
                <BaseButton
                  v-if="!x.builtin"
                  size="sm"
                  :variant="x.enabled ? 'ghost' : 'secondary'"
                  :loading="pending === x.module"
                  :disabled="busy || !!pending"
                  @click="toggle(x)"
                >
                  {{ x.enabled ? 'Tắt' : x.installed ? 'Bật' : 'Cài và bật' }}<span class="sr-only"> {{ x.module }}</span>
                </BaseButton>
              </td>
            </tr>
          </template>
          <SkeletonRows v-else :cols="4" :rows="6" />
        </tbody>
      </table>
    </div>
  </BaseCard>
</template>

<style scoped>
.mono {
  font-family: var(--font-mono);
}
.muted {
  color: var(--text-2);
}
.cell-sub {
  display: block;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
</style>
