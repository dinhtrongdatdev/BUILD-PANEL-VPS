<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { ApiError, errorMessage, isHandled } from '../../api/http'
import type {
  Job,
  MariaDBBackup,
  MariaDBBackupsResp,
  MariaDBCreateResp,
  MariaDBDatabase,
  MariaDBPasswordResp,
  MariaDBStatus,
  ServiceInfo,
} from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { usePolling } from '../../composables/usePolling'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import { bytes, dateTime, fromMB, num } from '../../utils/format'
import DbCreateDialog from './DbCreateDialog.vue'
import DbCredentialsDialog from './DbCredentialsDialog.vue'
import DbDropDialog from './DbDropDialog.vue'
import DbImportDialog from './DbImportDialog.vue'
import DbPasswordDialog from './DbPasswordDialog.vue'
import DbRestoreDialog from './DbRestoreDialog.vue'
import DbUserPassword from './DbUserPassword.vue'
import JobDialog from './JobDialog.vue'
import MariaDbUpgrade from './MariaDbUpgrade.vue'
import ServiceControls from './ServiceControls.vue'
import { isRunning, MARIADB_HOST, MARIADB_PORT, type Credentials } from './shared'

// The MariaDB tab once MariaDB is installed: status and controls, the
// databases with their users, and the backups. With `strip` false (the
// "Database" tab of the MariaDB app, whose overview already has status,
// controls and upgrade) only the databases and the backups are shown.
const props = withDefaults(defineProps<{ service: ServiceInfo | null; strip?: boolean }>(), { strip: true })
const emit = defineEmits<{ missing: []; changed: [] }>()

const status = shallowRef<MariaDBStatus | null>(null)
const backups = shallowRef<MariaDBBackupsResp | null>(null)
const error = ref('')
const stale = ref(false)

function notInstalled(e: unknown): boolean {
  return e instanceof ApiError && e.code === 'not_installed'
}

async function load(signal?: AbortSignal): Promise<void> {
  const [s, b] = await Promise.allSettled([api.mariadb({ signal }), api.mariadbBackups({ signal })])
  if (s.status === 'fulfilled') {
    if (!s.value.installed) {
      emit('missing')
      return
    }
    status.value = s.value
    error.value = ''
    stale.value = false
  } else {
    const e = s.reason
    if (notInstalled(e)) {
      emit('missing')
      return
    }
    if (!isHandled(e)) {
      if (status.value) stale.value = true
      else error.value = errorMessage(e)
    }
  }
  if (b.status === 'fulfilled') backups.value = b.value
}

const poll = usePolling((signal) => load(signal), 10_000)
const reload = (): Promise<void> => load()

const port = computed(() => status.value?.port || MARIADB_PORT)
const databases = computed(() => status.value?.databases ?? [])
const dbNames = computed(() => databases.value.map((d) => d.name))
const users = computed(() => status.value?.users ?? [])
/** bumped on a password change, so the user rows forget a password they showed */
const pwGen = ref(0)
/**
 * Every user on at most one database and every database with at most one
 * user: the password sits in the database table, no separate user table.
 * Once an account is shared, users get their own table again.
 */
const oneToOne = computed(
  () => users.value.every((u) => u.databases.length <= 1) && databases.value.every((d) => d.users.length <= 1),
)
const userByName = computed(() => new Map(users.value.map((u) => [u.name, u])))
/** the users the user table lists: all of them, or (one-to-one) those on no database */
const listedUsers = computed(() => (oneToOne.value ? users.value.filter((u) => u.databases.length === 0) : users.value))

// ---- tuning ----
const tuning = ref(false)

async function retune(): Promise<void> {
  if (tuning.value) return
  const ok = await confirmDialog({
    title: 'Áp dụng lại cấu hình tự tối ưu?',
    message:
      'Panel tính lại cấu hình theo RAM và CPU hiện tại của VPS rồi khởi động lại MariaDB. Các kết nối đang mở sẽ bị ngắt trong vài giây.',
    confirmText: 'Áp dụng lại',
  })
  if (!ok) return
  tuning.value = true
  try {
    await api.mariadbTune()
    toast.success('Đã áp dụng lại cấu hình và khởi động lại MariaDB')
  } catch (e) {
    toastError(e)
  } finally {
    tuning.value = false
    void reload()
  }
}

// ---- dialogs ----
const creating = ref(false)
const creds = ref<Credentials | null>(null)
const passwordFor = ref<string | null>(null)
const dropping = ref<MariaDBDatabase | null>(null)
const importInto = ref<string | null>(null)
const restoring = ref<MariaDBBackup | null>(null)
const job = ref<Job | null>(null)

function onCreated(r: MariaDBCreateResp): void {
  creating.value = false
  creds.value = {
    title: `Đã tạo database ${r.database}`,
    database: r.database,
    user: r.user,
    password: r.password,
    port: port.value,
  }
  toast.success(`Đã tạo database ${r.database}`)
  void reload()
}

function onPassword(r: MariaDBPasswordResp): void {
  passwordFor.value = null
  const dbs = status.value?.users.find((u) => u.name === r.user)?.databases ?? []
  creds.value = {
    title: `Mật khẩu mới của ${r.user}`,
    database: dbs.length === 1 ? dbs[0] : '',
    user: r.user,
    password: r.password,
    port: port.value,
  }
  toast.success(`Đã đổi mật khẩu user ${r.user}`)
  pwGen.value++
  void reload()
}

function onDropped(name: string): void {
  dropping.value = null
  toast.success(`Đã xóa database ${name}`)
  void reload()
}

function showJob(j: Job): void {
  importInto.value = null
  restoring.value = null
  job.value = j
}

function onJobFinished(j: Job): void {
  if (j.state === 'done') toast.success(`${j.title || 'Tác vụ'}: hoàn tất`)
  if (j.kind === 'upgrade') emit('changed')
  void reload()
}

// ---- upgrade to a newer release series (MariaDbUpgrade starts it) ----
// An upgrade already running (started before a reload): follow it. Without
// the strip the page around this tab follows it instead.
watch(
  () => props.service?.job,
  (j) => {
    if (props.strip && j && j.kind === 'upgrade' && isRunning(j) && !job.value) job.value = j
  },
  { immediate: true },
)

function closeJob(): void {
  job.value = null
  void reload()
}

// ---- backups ----
/** the database whose backup is being started ("" = all) */
const backingUp = ref<string | null>(null)

async function backup(database: string): Promise<void> {
  if (backingUp.value !== null) return
  backingUp.value = database
  try {
    showJob(await api.mariadbBackup(database))
  } catch (e) {
    toastError(e)
  } finally {
    backingUp.value = null
  }
}

const deletingBackup = ref('')

async function deleteBackup(b: MariaDBBackup): Promise<void> {
  if (deletingBackup.value) return
  const ok = await confirmDialog({
    title: 'Xóa bản sao lưu?',
    message: `Bản sao lưu ${b.id} (${b.database}, ${dateTime(b.time)}) sẽ bị xóa vĩnh viễn.`,
    confirmText: 'Xóa',
    danger: true,
  })
  if (!ok) return
  deletingBackup.value = b.id
  try {
    await api.mariadbBackupDelete(b.id)
    toast.success('Đã xóa bản sao lưu')
    if (backups.value) backups.value = { ...backups.value, backups: backups.value.backups.filter((x) => x.id !== b.id) }
  } catch (e) {
    toastError(e)
  } finally {
    deletingBackup.value = ''
    void reload()
  }
}
</script>

<template>
  <div class="stack">
    <div v-if="!status && error" class="card">
      <EmptyState icon="alert" title="Không tải được trạng thái MariaDB">
        {{ error }}
        <template #actions>
          <BaseButton @click="poll.refresh()">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Thử lại
          </BaseButton>
        </template>
      </EmptyState>
    </div>

    <template v-else-if="status">
      <p v-if="!strip && stale" class="stale" role="status">
        <span class="stale-dot" aria-hidden="true" />
        Mất kết nối, đang thử lại…
      </p>

      <!-- status strip -->
      <section v-if="strip" class="card strip" aria-label="Trạng thái MariaDB">
        <div class="strip-main">
          <div class="strip-facts">
            <BaseBadge :tone="status.running ? 'ok' : 'danger'">
              <span class="state-dot" aria-hidden="true" />
              {{ status.running ? 'Đang chạy' : 'Đã dừng' }}
            </BaseBadge>
            <span class="fact">
              <span class="fact-k">Phiên bản</span>
              {{ service?.series || status.version || '–' }}
              <span v-if="service?.series && status.version" class="fact-k">({{ status.version }})</span>
            </span>
            <span class="fact"><span class="fact-k">Địa chỉ</span> <code>{{ MARIADB_HOST }}:{{ port }}</code></span>
            <span v-if="status.socket" class="fact"><span class="fact-k">Socket</span> <code>{{ status.socket }}</code></span>
            <span v-if="stale" class="stale" role="status">
              <span class="stale-dot" aria-hidden="true" />
              Mất kết nối, đang thử lại…
            </span>
          </div>
          <ServiceControls name="mariadb" title="MariaDB" :running="status.running" @done="reload" />
        </div>
        <p v-if="service?.source" class="strip-source">Nguồn cài đặt: {{ service.source }}</p>
        <MariaDbUpgrade :service="service" @started="showJob" />
        <div class="strip-tune">
          <p class="tune-text">
            <span class="fact-k">Cấu hình tự tối ưu:</span>
            buffer pool <strong>{{ fromMB(status.tuning.buffer_pool_mb) }}</strong> · log file
            <strong>{{ fromMB(status.tuning.log_file_mb) }}</strong> · tối đa
            <strong>{{ num(status.tuning.max_connections) }}</strong> kết nối · bảng tạm
            <strong>{{ fromMB(status.tuning.tmp_table_mb) }}</strong>
          </p>
          <BaseButton size="sm" variant="ghost" :loading="tuning" @click="retune">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Áp dụng lại
          </BaseButton>
        </div>
      </section>

      <!-- databases -->
      <BaseCard title="Database" :subtitle="`Chỉ nghe trên ${MARIADB_HOST}: ứng dụng trên VPS này kết nối được, bên ngoài thì không.`" flush>
        <template #actions>
          <BaseButton variant="primary" size="sm" @click="creating = true">
            <template #icon><AppIcon name="plus" :size="14" /></template>
            Tạo database
          </BaseButton>
        </template>

        <EmptyState v-if="databases.length === 0" icon="database" title="Chưa có database nào">
          Tạo database cho ứng dụng: panel tạo kèm một user chỉ có quyền trên database đó và cho bạn chuỗi kết nối.
        </EmptyState>
        <div v-else class="table-wrap">
          <table role="table" class="table folds dbtable">
            <thead role="rowgroup">
              <tr role="row">
                <th role="columnheader" scope="col">Tên</th>
                <th role="columnheader" scope="col" class="is-num">Dung lượng</th>
                <th role="columnheader" scope="col" class="is-num">Bảng</th>
                <th role="columnheader" scope="col">User</th>
                <th role="columnheader" v-if="oneToOne" scope="col">Mật khẩu</th>
                <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
              </tr>
            </thead>
            <tbody role="rowgroup">
              <tr role="row" v-for="d in databases" :key="d.name">
                <td role="cell" class="is-mono is-strong">{{ d.name }}</td>
                <td role="cell" class="is-num is-nowrap" data-label="Dung lượng">{{ bytes(d.bytes) }}</td>
                <td role="cell" class="is-num" data-label="Bảng">{{ num(d.tables) }}</td>
                <td role="cell" data-label="User">
                  <span v-if="d.users.length === 0" class="is-muted">–</span>
                  <span v-for="u in d.users" :key="u" class="dbuser">
                    <code>{{ u }}</code>
                    <button
                      type="button"
                      class="icon-btn icon-btn-sm"
                      :title="`Đổi mật khẩu user ${u}`"
                      :aria-label="`Đổi mật khẩu user ${u}`"
                      @click="passwordFor = u"
                    >
                      <AppIcon name="key" :size="14" />
                    </button>
                  </span>
                </td>
                <td role="cell" v-if="oneToOne" class="pwcell" data-label="Mật khẩu">
                  <span v-if="d.users.length === 0" class="is-muted">–</span>
                  <DbUserPassword
                    v-else
                    :key="`${d.users[0]}:${pwGen}`"
                    :user="d.users[0]"
                    :saved="!!userByName.get(d.users[0])?.password_saved"
                    @change="passwordFor = d.users[0]"
                  />
                </td>
                <td role="cell" class="is-action">
                  <div class="row-acts">
                    <BaseButton size="sm" :loading="backingUp === d.name" :disabled="backingUp !== null && backingUp !== d.name" @click="backup(d.name)">
                      <template #icon><AppIcon name="archive" :size="14" /></template>
                      Sao lưu
                    </BaseButton>
                    <BaseButton size="sm" :aria-label="`Nạp file SQL vào ${d.name}`" @click="importInto = d.name">
                      <template #icon><AppIcon name="upload" :size="14" /></template>
                      Nạp file SQL
                    </BaseButton>
                    <BaseButton size="sm" variant="ghost" :aria-label="`Xóa database ${d.name}`" @click="dropping = d">
                      <template #icon><AppIcon name="trash" :size="14" /></template>
                      Xóa
                    </BaseButton>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </BaseCard>

      <!-- users -->
      <BaseCard
        v-if="listedUsers.length > 0"
        :title="oneToOne ? 'User chưa gán database' : 'User'"
        subtitle="Mật khẩu được panel lưu mã hóa. Mỗi lần xem hoặc sao chép đều được ghi vào nhật ký."
        flush
      >
        <div class="table-wrap">
          <table role="table" class="table folds">
            <thead role="rowgroup">
              <tr role="row">
                <th role="columnheader" scope="col">User</th>
                <th role="columnheader" scope="col">Database</th>
                <th role="columnheader" scope="col">Mật khẩu</th>
                <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
              </tr>
            </thead>
            <tbody role="rowgroup">
              <tr role="row" v-for="u in listedUsers" :key="u.name">
                <td role="cell" class="is-mono is-strong">{{ u.name }}</td>
                <td role="cell" data-label="Database">
                  <span v-if="u.databases.length === 0" class="is-muted">–</span>
                  <code v-for="d in u.databases" :key="d" class="dbname">{{ d }}</code>
                </td>
                <td role="cell" class="pwcell" data-label="Mật khẩu">
                  <DbUserPassword
                    :key="`${u.name}:${pwGen}`"
                    :user="u.name"
                    :saved="u.password_saved"
                    @change="passwordFor = u.name"
                  />
                </td>
                <td role="cell" class="is-action">
                  <BaseButton size="sm" @click="passwordFor = u.name">
                    <template #icon><AppIcon name="key" :size="14" /></template>
                    Đổi mật khẩu
                  </BaseButton>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </BaseCard>

      <!-- backups -->
      <BaseCard
        title="Sao lưu"
        subtitle="Bản tạo tay và bản của các lịch sao lưu. Lịch tự động (mặc định 03:00 mỗi ngày, giữ 7 bản) và nơi lưu ngoài S3, SFTP chỉnh trong Tác vụ định kỳ → Sao lưu."
        flush
      >
        <template #actions>
          <RouterLink class="btn btn-ghost btn-sm" :to="{ name: 'tasks', query: { tab: 'backups' } }">Lịch sao lưu</RouterLink>
          <BaseButton
            size="sm"
            :loading="backingUp === ''"
            :disabled="databases.length === 0 || (backingUp !== null && backingUp !== '')"
            @click="backup('')"
          >
            <template #icon><AppIcon name="archive" :size="14" /></template>
            Sao lưu tất cả
          </BaseButton>
        </template>

        <div v-if="!backups" class="card-pad skeleton-stack" aria-hidden="true">
          <SkeletonBlock v-for="i in 3" :key="i" :width="`${80 - i * 10}%`" />
        </div>
        <EmptyState v-else-if="backups.backups.length === 0" icon="archive" title="Chưa có bản sao lưu nào">
          Bản sao lưu tự động đầu tiên sẽ có sau 03:00. Có thể bấm “Sao lưu” ở một database để sao lưu ngay.
        </EmptyState>
        <div v-else class="table-wrap">
          <table role="table" class="table folds">
            <thead role="rowgroup">
              <tr role="row">
                <th role="columnheader" scope="col">Database</th>
                <th role="columnheader" scope="col">Thời điểm</th>
                <th role="columnheader" scope="col" class="is-num">Dung lượng</th>
                <th role="columnheader" scope="col"><span class="sr-only">Loại</span></th>
                <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
              </tr>
            </thead>
            <tbody role="rowgroup">
              <tr role="row" v-for="b in backups.backups" :key="b.id">
                <td role="cell">
                  <span class="is-mono is-strong">{{ b.database }}</span>
                  <span class="cell-sub is-mono">{{ b.id }}</span>
                </td>
                <td role="cell" class="is-nowrap" data-label="Thời điểm">{{ dateTime(b.time) }}</td>
                <td role="cell" class="is-num is-nowrap" data-label="Dung lượng">{{ bytes(b.bytes) }}</td>
                <td role="cell">
                  <BaseBadge v-if="b.auto">Tự động</BaseBadge>
                </td>
                <td role="cell" class="is-action">
                  <div class="row-acts">
                    <a class="btn btn-secondary btn-sm" :href="api.mariadbBackupUrl(b.id)" download :aria-label="`Tải về ${b.id}`">
                      <AppIcon name="download" :size="14" />
                      <span class="btn-label">Tải về</span>
                    </a>
                    <BaseButton size="sm" @click="restoring = b">
                      <template #icon><AppIcon name="restore" :size="14" /></template>
                      Khôi phục
                    </BaseButton>
                    <BaseButton size="sm" variant="ghost" :aria-label="`Xóa bản sao lưu ${b.id}`" :loading="deletingBackup === b.id" @click="deleteBackup(b)">
                      <template #icon><AppIcon name="trash" :size="14" /></template>
                      Xóa
                    </BaseButton>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </BaseCard>
    </template>

    <!-- first load -->
    <div v-else class="stack" aria-hidden="true">
      <div v-if="strip" class="card card-pad skeleton-stack">
        <SkeletonBlock width="40%" />
        <SkeletonBlock width="70%" />
      </div>
      <section class="card">
        <div class="table-wrap">
          <table class="table">
            <tbody>
              <SkeletonRows :cols="5" :rows="3" />
            </tbody>
          </table>
        </div>
      </section>
    </div>

    <DbCreateDialog :open="creating" @close="creating = false" @created="onCreated" />
    <DbCredentialsDialog :creds="creds" @close="creds = null" />
    <DbPasswordDialog :user="passwordFor" @close="passwordFor = null" @changed="onPassword" />
    <DbDropDialog :database="dropping" :users="status?.users ?? []" @close="dropping = null" @deleted="onDropped" />
    <DbImportDialog :database="importInto" @close="importInto = null" @started="showJob" />
    <DbRestoreDialog :backup="restoring" :databases="dbNames" @close="restoring = null" @started="showJob" />
    <JobDialog :job="job" @close="closeJob" @finished="onJobFinished" />
  </div>
</template>

<style scoped>
.strip {
  display: grid;
  gap: 0;
}
.strip-main {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px 16px;
  padding: 14px 16px;
}
.strip-facts {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 18px;
  min-width: 0;
}
.fact {
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
.fact-k {
  color: var(--text-2);
}
.fact code,
.dbuser code,
.dbname {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.state-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}
.strip-source {
  margin-top: -8px;
  padding: 0 16px 10px;
  font-size: var(--fs-xs);
  color: var(--text-3);
  overflow-wrap: anywhere;
}
.strip-tune {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 6px 12px;
  padding: 8px 16px;
  border-top: 1px solid var(--border);
  background: var(--surface-2);
  border-radius: 0 0 var(--radius-lg) var(--radius-lg);
}
.tune-text {
  font-size: var(--fs-sm);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.tune-text strong {
  font-weight: 600;
  color: var(--text);
}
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

.dbuser {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  margin-right: 10px;
  white-space: nowrap;
}
.dbname {
  margin-right: 8px;
  white-space: nowrap;
}
.pwcell {
  min-width: 220px;
}
.row-acts {
  display: inline-flex;
  align-items: center;
  justify-content: flex-end;
  gap: 6px;
}
.is-mono {
  font-family: var(--font-mono);
}
</style>
