<script setup lang="ts">
import { ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Backup, BackupsResp, Job } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { usePolling } from '../../composables/usePolling'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import { bytes, dateTime } from '../../utils/format'
import JobDialog from '../database/JobDialog.vue'
import RestoreDialog from './RestoreDialog.vue'

// Every backup the backup tasks made, wherever its copies are.
const props = defineProps<{ generation: number }>()
const emit = defineEmits<{ targets: [] }>()

const data = shallowRef<BackupsResp | null>(null)
const error = ref('')
const deleting = ref(0)
const restoring = shallowRef<Backup | null>(null)
const job = shallowRef<Job | null>(null)

const poll = usePolling(async (signal) => {
  try {
    data.value = await api.backups({ signal })
    error.value = ''
  } catch (e) {
    if (!isHandled(e) && !data.value) error.value = errorMessage(e)
  }
}, 15000)

watch(
  () => props.generation,
  () => poll.refresh(),
)

function targetName(id: number): string {
  return data.value?.targets.find((t) => t.id === id)?.name ?? `#${id}`
}

function what(b: Backup): string {
  return b.kind === 'mariadb' ? `Database ${b.database}` : 'Thư mục'
}

async function remove(b: Backup): Promise<void> {
  const places = [b.local ? 'VPS' : '', ...b.targets.map(targetName)].filter(Boolean).join(', ')
  const ok = await confirmDialog({
    title: `Xóa bản sao lưu ${b.name}?`,
    message: `Mọi bản sao của nó (${places}) bị xóa hẳn, không khôi phục lại được.`,
    confirmText: 'Xóa',
    danger: true,
  })
  if (!ok) return
  deleting.value = b.id
  try {
    await api.deleteBackup(b.id)
    toast.success(`Đã xóa ${b.name}`)
  } catch (e) {
    toastError(e)
  } finally {
    deleting.value = 0
    poll.refresh()
  }
}

function onStarted(j: Job): void {
  restoring.value = null
  job.value = j
}
</script>

<template>
  <section class="card" aria-labelledby="bl-title">
    <header class="card-head">
      <div>
        <h2 id="bl-title" class="card-title">Bản sao lưu</h2>
        <p class="card-sub">
          Bản trên VPS nằm trong /var/lib/vpanel/backups (chỉ root đọc được).
          <template v-if="data && data.free_bytes >= 0">Ổ đĩa còn trống {{ bytes(data.free_bytes) }}.</template>
          <a v-if="data && data.targets.length === 0" href="#" @click.prevent="emit('targets')">Thêm nơi lưu ngoài</a>
        </p>
      </div>
    </header>

    <EmptyState v-if="!data && error" icon="alert" title="Không tải được danh sách bản sao lưu">{{ error }}</EmptyState>
    <EmptyState v-else-if="data && data.backups.length === 0" icon="archive" title="Chưa có bản sao lưu nào">
      Bản sao lưu xuất hiện ở đây sau lần chạy đầu tiên của một lịch sao lưu (hoặc bấm “Chạy ngay”).
    </EmptyState>
    <div v-else class="table-wrap">
      <table class="table btable" role="table" aria-label="Danh sách bản sao lưu">
        <thead role="rowgroup">
          <tr role="row">
            <th role="columnheader" scope="col">Bản sao lưu</th>
            <th role="columnheader" scope="col">Lúc tạo</th>
            <th role="columnheader" scope="col" class="is-num">Dung lượng</th>
            <th role="columnheader" scope="col">Nơi lưu</th>
            <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
          </tr>
        </thead>
        <tbody role="rowgroup">
          <template v-if="data">
            <tr v-for="b in data.backups" :key="b.id" role="row">
              <td role="cell" class="is-name">
                <span class="bname">{{ b.name }}</span>
                <span class="cell-sub">{{ b.task_name }} · {{ what(b) }}</span>
              </td>
              <td role="cell" class="is-nowrap" data-label="Lúc tạo">{{ dateTime(b.created).slice(0, -3) }}</td>
              <td role="cell" class="is-num is-nowrap" data-label="Dung lượng">{{ bytes(b.size) }}</td>
              <td role="cell" data-label="Nơi lưu">
                <span class="places">
                  <BaseBadge v-if="b.local">VPS</BaseBadge>
                  <BaseBadge v-for="t in b.targets" :key="t" tone="accent">{{ targetName(t) }}</BaseBadge>
                </span>
              </td>
              <td role="cell" class="is-action">
                <div class="actions">
                  <a
                    class="btn btn-ghost btn-sm"
                    :href="api.backupUrl(b.id)"
                    :aria-label="`Tải ${b.name} về máy`"
                    title="Tải về máy"
                    download
                  >
                    <AppIcon name="download" :size="14" />
                  </a>
                  <BaseButton size="sm" :aria-label="`Khôi phục ${b.name}`" @click="restoring = b">
                    <template #icon><AppIcon name="restore" :size="14" /></template>
                    <span class="btn-label">Khôi phục</span>
                  </BaseButton>
                  <BaseButton
                    size="sm"
                    variant="ghost"
                    :loading="deleting === b.id"
                    :aria-label="`Xóa ${b.name}`"
                    title="Xóa"
                    @click="remove(b)"
                  >
                    <template #icon><AppIcon name="trash" :size="14" /></template>
                  </BaseButton>
                </div>
              </td>
            </tr>
          </template>
          <SkeletonRows v-else :cols="5" :rows="3" />
        </tbody>
      </table>
    </div>

    <RestoreDialog
      :backup="restoring"
      :targets="data?.targets ?? []"
      @close="restoring = null"
      @started="onStarted"
    />
    <JobDialog :job="job" @close="job = null" />
  </section>
</template>

<style scoped>
.card-head {
  padding: 14px 16px;
  border-bottom: 1px solid var(--border);
}
.card-title {
  font-size: var(--fs-md);
  font-weight: 600;
}
.card-sub {
  margin-top: 2px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.bname {
  display: block;
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
.places {
  display: inline-flex;
  flex-wrap: wrap;
  gap: 4px;
}
.actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 6px;
}
.btable .is-num {
  text-align: right;
}
@container page (max-width: 760px) {
  .btable,
  .btable tbody,
  .btable :deep(td) {
    display: block;
  }
  .btable thead {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
  }
  .btable tbody :deep(tr) {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 10px 12px;
    padding: 14px 16px;
    border-bottom: 1px solid var(--border);
  }
  .btable :deep(td),
  .btable :deep(td:first-child),
  .btable :deep(td:last-child) {
    width: auto;
    padding: 0;
    border: 0;
    text-align: left;
  }
  .btable td[data-label]::before {
    content: attr(data-label);
    display: block;
    font-size: var(--fs-xs);
    color: var(--text-2);
  }
  .btable .is-name,
  .btable .is-action {
    grid-column: 1 / -1;
  }
  .actions {
    justify-content: flex-start;
  }
}
</style>
