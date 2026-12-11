<script setup lang="ts">
import { computed, nextTick, ref, shallowRef } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { Task } from '../api/types'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import { useNow } from '../composables/useNow'
import { usePolling } from '../composables/usePolling'
import { confirmDialog } from '../state/confirm'
import { toast, toastError } from '../state/toast'
import BackupList from './tasks/BackupList.vue'
import BackupTaskDialog from './tasks/BackupTaskDialog.vue'
import TargetsTab from './tasks/TargetsTab.vue'
import TaskDialog from './tasks/TaskDialog.vue'
import TaskRunsDialog from './tasks/TaskRunsDialog.vue'
import TaskTable from './tasks/TaskTable.vue'
import { isBackup, withRunning } from './tasks/shared'

// "Tác vụ định kỳ": cron jobs, backups and the storages backups go to, one
// tab each (?tab=backups, ?tab=targets).
type TabId = 'cron' | 'backups' | 'targets'
const TABS: { id: TabId; label: string }[] = [
  { id: 'cron', label: 'Cron' },
  { id: 'backups', label: 'Sao lưu' },
  { id: 'targets', label: 'Nơi lưu trữ' },
]
const route = useRoute()
const router = useRouter()
const tab = computed<TabId>(() => (route.query.tab === 'backups' || route.query.tab === 'targets' ? route.query.tab : 'cron'))

async function select(id: TabId): Promise<void> {
  if (id === tab.value) return
  await router.replace({ query: { ...route.query, tab: id === 'cron' ? undefined : id } })
}

const tablist = ref<HTMLElement | null>(null)
async function onKeydown(e: KeyboardEvent): Promise<void> {
  const i = TABS.findIndex((t) => t.id === tab.value)
  let next = i
  if (e.key === 'ArrowRight') next = (i + 1) % TABS.length
  else if (e.key === 'ArrowLeft') next = (i - 1 + TABS.length) % TABS.length
  else if (e.key === 'Home') next = 0
  else if (e.key === 'End') next = TABS.length - 1
  else return
  e.preventDefault()
  await select(TABS[next].id)
  await nextTick()
  tablist.value?.querySelector<HTMLElement>('[aria-selected="true"]')?.focus()
}

const tasks = shallowRef<Task[] | null>(null)
const timezone = ref('')
const error = ref('')
const stale = ref(false)
const now = useNow(30_000)

const cronTasks = computed(() => tasks.value?.filter((t) => !isBackup(t.kind)) ?? null)
const backupTasks = computed(() => tasks.value?.filter((t) => isBackup(t.kind)) ?? null)

/** the dialogs: null closed, 'new', or the task being edited */
const editing = shallowRef<Task | 'new' | null>(null)
const editingBackup = shallowRef<Task | 'new' | null>(null)
const history = shallowRef<Task | null>(null)
const historyRun = ref(0)
/** ids with a request in flight (toggle, run, delete) */
const busy = ref(new Set<number>())
/** bumped after a backup run, so the list of backups reloads */
const backupsGeneration = ref(0)

const poll = usePolling(async (signal) => {
  try {
    const r = await api.tasks({ signal })
    tasks.value = r.tasks
    timezone.value = r.timezone
    error.value = ''
    stale.value = false
  } catch (e) {
    if (isHandled(e)) return
    if (tasks.value) stale.value = true
    else error.value = errorMessage(e)
  }
}, 5000)

function replace(t: Task): void {
  if (!tasks.value) return
  const i = tasks.value.findIndex((x) => x.id === t.id)
  tasks.value = i < 0 ? [...tasks.value, t] : tasks.value.map((x) => (x.id === t.id ? t : x))
}

async function withBusy(id: number, fn: () => Promise<void>): Promise<void> {
  if (busy.value.has(id)) return
  busy.value = new Set(busy.value).add(id)
  try {
    await fn()
  } catch (e) {
    toastError(e)
  } finally {
    const s = new Set(busy.value)
    s.delete(id)
    busy.value = s
  }
}

function onSaved(t: Task, isNew: boolean): void {
  editing.value = null
  editingBackup.value = null
  replace(t)
  toast.success(isNew ? `Đã thêm tác vụ ${t.name}` : `Đã lưu tác vụ ${t.name}`)
}

function edit(t: Task): void {
  if (isBackup(t.kind)) editingBackup.value = t
  else editing.value = t
}

function toggle(t: Task, e: Event): void {
  const want = (e.target as HTMLInputElement).checked
  void withBusy(t.id, async () => {
    replace(await api.toggleTask(t.id, want))
    toast.success(want ? `Đã bật ${t.name}` : `Đã tắt ${t.name}: không chạy theo lịch nữa`)
  }).finally(() => {
    // a failed request leaves the switch where the server says it is
    ;(e.target as HTMLInputElement).checked = tasks.value?.find((x) => x.id === t.id)?.enabled ?? want
  })
}

function runNow(t: Task): void {
  void withBusy(t.id, async () => {
    const run = await api.runTask(t.id)
    replace(withRunning(t))
    historyRun.value = run.id
    history.value = t
  })
}

function showHistory(t: Task): void {
  historyRun.value = 0
  history.value = t
}

async function remove(t: Task): Promise<void> {
  const ok = await confirmDialog({
    title: `Xóa tác vụ ${t.name}?`,
    message:
      (t.running
        ? 'Tác vụ đang chạy: lần chạy này sẽ bị dừng. Lịch sử chạy cũng bị xóa.'
        : 'Tác vụ và lịch sử chạy của nó sẽ bị xóa.') +
      (isBackup(t.kind) ? ' Các bản sao lưu nó đã tạo vẫn được giữ, xóa riêng ở danh sách bên dưới.' : ''),
    confirmText: 'Xóa',
    danger: true,
  })
  if (!ok) return
  await withBusy(t.id, async () => {
    await api.deleteTask(t.id)
    tasks.value = tasks.value?.filter((x) => x.id !== t.id) ?? null
    toast.success(`Đã xóa tác vụ ${t.name}`)
  })
}

function onHistoryClose(): void {
  const t = history.value
  history.value = null
  poll.refresh()
  if (t && isBackup(t.kind)) backupsGeneration.value++
}
</script>

<template>
  <div class="page">
    <PageHeader
      title="Tác vụ định kỳ"
      description="Chạy lệnh, gọi URL hay sao lưu theo lịch. Mỗi lần chạy được lưu lại kèm kết quả; tác vụ thất bại hiện trên trang Giám sát."
    >
      <span v-if="stale" class="stale" role="status">
        <span class="stale-dot" aria-hidden="true" />
        Mất kết nối, đang thử lại…
      </span>
    </PageHeader>

    <div ref="tablist" class="tabs" role="tablist" aria-label="Loại tác vụ" @keydown="onKeydown">
      <button
        v-for="t in TABS"
        :id="`tab-${t.id}`"
        :key="t.id"
        type="button"
        class="tab"
        role="tab"
        :aria-selected="tab === t.id"
        :aria-controls="`tabpanel-${t.id}`"
        :tabindex="tab === t.id ? 0 : -1"
        @click="select(t.id)"
      >
        {{ t.label }}
      </button>
    </div>

    <div :id="`tabpanel-${tab}`" class="tabpanel" role="tabpanel" :aria-labelledby="`tab-${tab}`">
      <div v-if="tab !== 'targets' && !tasks && error" class="card">
        <EmptyState icon="alert" title="Không tải được danh sách tác vụ">
          {{ error }}
          <template #actions>
            <BaseButton @click="poll.refresh()">
              <template #icon><AppIcon name="refresh" :size="14" /></template>
              Thử lại
            </BaseButton>
          </template>
        </EmptyState>
      </div>

      <!-- cron -->
      <template v-else-if="tab === 'cron'">
        <section v-if="cronTasks && cronTasks.length === 0" class="card">
          <EmptyState icon="clock" title="Chưa có tác vụ định kỳ nào">
            Ví dụ: chạy <code>php artisan schedule:run</code> mỗi phút, gọi URL cron của WordPress mỗi 15 phút, khởi
            động lại một project lúc 4 giờ sáng hay xóa log cũ hơn 7 ngày.
            <template #actions>
              <BaseButton variant="primary" @click="editing = 'new'">
                <template #icon><AppIcon name="plus" :size="14" /></template>
                Thêm tác vụ
              </BaseButton>
            </template>
          </EmptyState>
        </section>
        <section v-else class="card" aria-labelledby="cron-title">
          <header class="card-head">
            <h2 id="cron-title" class="card-title">Tác vụ</h2>
            <BaseButton v-if="tasks" variant="primary" size="sm" @click="editing = 'new'">
              <template #icon><AppIcon name="plus" :size="14" /></template>
              Thêm tác vụ
            </BaseButton>
          </header>
          <TaskTable
            :tasks="cronTasks"
            :now="now"
            :busy="busy"
            label="Danh sách tác vụ"
            @toggle="toggle"
            @run="runNow"
            @history="showHistory"
            @edit="edit"
            @remove="remove"
          />
          <p v-if="timezone" class="tz">Lịch đọc theo giờ máy chủ: {{ timezone }}.</p>
        </section>
      </template>

      <!-- backups -->
      <div v-else-if="tab === 'backups'" class="stack">
        <section class="card" aria-labelledby="bt-title">
          <header class="card-head">
            <div>
              <h2 id="bt-title" class="card-title">Lịch sao lưu</h2>
              <p class="card-sub">Sao lưu thư mục trong /www/wwwroot hoặc database MariaDB, giữ trên VPS và/hoặc chép lên S3, SFTP.</p>
            </div>
            <BaseButton v-if="tasks" variant="primary" size="sm" @click="editingBackup = 'new'">
              <template #icon><AppIcon name="plus" :size="14" /></template>
              Thêm lịch sao lưu
            </BaseButton>
          </header>
          <EmptyState v-if="backupTasks && backupTasks.length === 0" icon="archive" title="Chưa có lịch sao lưu nào">
            Ví dụ: sao lưu thư mục website mỗi đêm lúc 02:00, giữ 7 bản, chép thêm lên Cloudflare R2.
          </EmptyState>
          <TaskTable
            v-else
            :tasks="backupTasks"
            :now="now"
            :busy="busy"
            label="Danh sách lịch sao lưu"
            @toggle="toggle"
            @run="runNow"
            @history="showHistory"
            @edit="edit"
            @remove="remove"
          />
          <p v-if="timezone" class="tz">Lịch đọc theo giờ máy chủ: {{ timezone }}.</p>
        </section>
        <BackupList :generation="backupsGeneration" @targets="select('targets')" />
      </div>

      <!-- storages -->
      <TargetsTab v-else />
    </div>

    <TaskDialog
      :open="editing !== null"
      :task="editing === 'new' ? null : editing"
      @close="editing = null"
      @saved="onSaved($event, editing === 'new')"
    />
    <BackupTaskDialog
      :open="editingBackup !== null"
      :task="editingBackup === 'new' ? null : editingBackup"
      @close="editingBackup = null"
      @saved="onSaved($event, editingBackup === 'new')"
      @targets="
        editingBackup = null;
        select('targets')
      "
    />
    <TaskRunsDialog :open="history !== null" :task="history" :focus-run="historyRun" @close="onHistoryClose" />
  </div>
</template>

<style scoped>
.stale {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: var(--fs-sm);
  color: var(--warn);
}
.stale-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--meter-warn);
}
.stack {
  display: grid;
  gap: 16px;
}
.card-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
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
.tz {
  padding: 10px 16px;
  border-top: 1px solid var(--border);
  font-size: var(--fs-xs);
  color: var(--text-2);
}
code {
  font-size: var(--fs-xs);
}
</style>
