<script setup lang="ts">
import { computed, onBeforeUnmount, watch } from 'vue'
import type { FileEntry } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import { toast } from '../../state/toast'
import { bytes, dateTime, duration, num, rate } from '../../utils/format'
import FileIcon from './FileIcon.vue'
import { isArchive, shownPath } from './paths'
import {
  cancelAll,
  canOverwrite,
  closeUploads,
  dismiss,
  isActive,
  keepBoth,
  keepBothAll,
  numbered,
  overwrite,
  overwriteAll,
  progress,
  retry,
  skip,
  skipAll,
  type UploadItem,
  uploadRate,
  uploads,
  uploadsOpen,
  type UploadStatus,
} from './uploads'

// Uploading, in one dialog: how far everything is, each file with its own
// progress, and the question what to do with names that are taken. It can be
// closed while files go up: a line on the page then says how far they are and
// opens it again.
const emit = defineEmits<{
  /** pick more files */
  add: []
  /** more files dropped while the dialog is open */
  drop: [dt: DataTransfer]
  extract: [entry: FileEntry]
}>()

const conflicts = computed(() => uploads.filter((u) => u.status === 'exists').length)
const replaceable = computed(() => uploads.filter(canOverwrite).length)
const failed = computed(() => uploads.filter((u) => u.status === 'error').length)
const running = computed(() => progress.value.active > 0)

const dirs = computed(() => [...new Set(uploads.map((u) => u.dir))])
const into = computed(() => (dirs.value.length === 1 ? shownPath(dirs.value[0]) : `${dirs.value.length} thư mục`))

const title = computed(() => {
  if (running.value) return `Đang tải lên ${num(progress.value.files)} tệp`
  if (conflicts.value) return `${num(conflicts.value)} tệp trùng tên`
  if (failed.value) return `${num(failed.value)} tệp tải lên bị lỗi`
  return uploads.some((u) => u.status === 'cancelled') ? 'Đã dừng tải lên' : 'Đã tải lên xong'
})

const summary = computed(() => {
  const p = progress.value
  const parts = [`${num(p.done)}/${num(p.files)} tệp`, `${bytes(p.sent)} / ${bytes(p.total)}`]
  if (running.value && uploadRate.value > 0) {
    parts.push(rate(uploadRate.value))
    const left = (p.total - p.sent) / uploadRate.value
    if (left >= 5) parts.push(`còn khoảng ${duration(left)}`)
  }
  return parts.join(' · ')
})

// ---- the list: what needs an answer first, what is done last ----

const SHOWN = 100
/** a few files stay where they are: nothing jumps */
const FEW = 8
const ORDER: Record<UploadStatus, number> = { exists: 0, error: 1, uploading: 2, checking: 3, queued: 3, cancelled: 4, done: 5 }
const ordered = computed(() =>
  uploads.length <= FEW ? [...uploads] : [...uploads].sort((a, b) => ORDER[a.status] - ORDER[b.status] || a.id - b.id),
)
const shown = computed(() => ordered.value.slice(0, SHOWN))

function percent(u: UploadItem): number {
  if (u.status === 'done') return 100
  return u.total > 0 ? Math.min(99, Math.floor((u.sent / u.total) * 100)) : 0
}

function note(u: UploadItem): string {
  switch (u.status) {
    case 'checking':
      return `${bytes(u.total)} · đang kiểm tra tên…`
    case 'queued':
      return `${bytes(u.total)} · đang chờ`
    case 'uploading':
      return u.total > 0 && u.sent >= u.total ? 'Đang ghi trên máy chủ…' : `${bytes(u.sent)} / ${bytes(u.total)}`
    case 'done':
      return `${bytes(u.total)} · ${u.overwrite ? 'đã ghi đè' : 'xong'}`
    case 'exists':
      if (u.old?.type === 'dir') return 'Đã có thư mục cùng tên, không ghi đè được'
      return u.old
        ? `Đã có: ${bytes(u.old.size)}, sửa ${dateTime(u.old.mtime)}. Tệp mới: ${bytes(u.total)}`
        : `Đã có tệp cùng tên. Tệp mới: ${bytes(u.total)}`
    case 'cancelled':
      return 'Đã huỷ'
    default:
      return u.error || 'Lỗi'
  }
}

function extract(u: UploadItem): void {
  const e = u.made
  closeUploads()
  if (e) emit('extract', e)
}

// The last line was taken off, or all went well while the dialog was closed.
watch(
  () => uploads.length,
  (n) => {
    if (!n) uploadsOpen.value = false
  },
)
watch(running, (on) => {
  if (on || uploadsOpen.value || conflicts.value || failed.value) return
  if (progress.value.done) toast.success(`Đã tải lên ${num(progress.value.done)} tệp vào ${into.value}`)
  closeUploads()
})

// ---- files dropped anywhere while the dialog is open: never let the browser
// open them, which would leave the panel and cut the uploads off ----

function onDragOver(e: DragEvent): void {
  e.preventDefault()
}
function onDrop(e: DragEvent): void {
  // A drop on the file list opens this dialog before the event has reached
  // the window: the page has taken those files already.
  if (e.defaultPrevented) return
  e.preventDefault()
  if (e.dataTransfer) emit('drop', e.dataTransfer)
}
function listen(on: boolean): void {
  const fn = on ? window.addEventListener : window.removeEventListener
  fn('dragover', onDragOver as EventListener)
  fn('drop', onDrop as EventListener)
}
watch(uploadsOpen, (on) => listen(on), { immediate: true })
onBeforeUnmount(() => listen(false))
</script>

<template>
  <!-- closed with files still going up or waiting for an answer -->
  <section v-if="uploads.length && !uploadsOpen" class="card upline" aria-label="Tải lên">
    <AppIcon name="upload" :size="16" />
    <span class="upline-text">
      <template v-if="running">Đang tải lên {{ num(progress.done) }}/{{ num(progress.files) }} tệp</template>
      <template v-if="running && conflicts"> · </template>
      <strong v-if="conflicts" class="upline-warn">{{ num(conflicts) }} tệp trùng tên đang chờ bạn chọn</strong>
      <strong v-else-if="failed && !running" class="upline-warn">{{ num(failed) }} tệp tải lên bị lỗi</strong>
    </span>
    <span v-if="running" class="upline-bar" aria-hidden="true"><span class="fill" :style="{ width: `${progress.percent}%` }" /></span>
    <span v-if="running" class="upline-pct">{{ progress.percent }}%</span>
    <BaseButton size="sm" @click="uploadsOpen = true">Mở</BaseButton>
  </section>

  <BaseModal :open="uploadsOpen && uploads.length > 0" :title="title" size="lg" :close-on-backdrop="false" @close="closeUploads">
    <div v-if="progress.files" class="total">
      <span class="total-pct" :class="{ 'is-done': !running }">{{ progress.percent }}%</span>
      <div class="total-side">
        <div
          class="bar"
          role="progressbar"
          aria-label="Tổng tiến độ tải lên"
          aria-valuemin="0"
          aria-valuemax="100"
          :aria-valuenow="progress.percent"
        >
          <div class="fill" :style="{ width: `${progress.percent}%` }" />
        </div>
        <p class="total-text">{{ summary }}</p>
      </div>
    </div>
    <p class="into">
      Vào <code>{{ into }}</code>
    </p>

    <div v-if="conflicts" class="ask" role="alert">
      <p>
        <strong>{{ num(conflicts) }} tệp trùng tên</strong> với mục đã có, chưa được tải lên. Chọn cho từng tệp<template
          v-if="conflicts > 1"
        >, hoặc cho tất cả</template>:
      </p>
      <span v-if="conflicts > 1" class="acts">
        <BaseButton v-if="replaceable" size="sm" variant="danger" @click="overwriteAll">Ghi đè tất cả</BaseButton>
        <BaseButton size="sm" @click="keepBothAll">Giữ cả hai tất cả</BaseButton>
        <BaseButton size="sm" variant="ghost" @click="skipAll">Bỏ qua tất cả</BaseButton>
      </span>
    </div>

    <ul class="list" aria-label="Các tệp tải lên">
      <li v-for="u in shown" :key="u.id" class="row" :class="`is-${u.status}`">
        <FileIcon class="icon" :name="u.name" type="file" :size="24" />
        <div class="what">
          <span class="name">{{ u.name }}</span>
          <span class="note">{{ note(u) }}</span>
          <span v-if="u.status === 'uploading'" class="bar is-thin" aria-hidden="true">
            <span class="fill" :style="{ width: `${percent(u)}%` }" />
          </span>
        </div>
        <span class="acts">
          <template v-if="u.status === 'exists'">
            <BaseButton v-if="canOverwrite(u)" size="sm" variant="danger" @click="overwrite(u.id)">Ghi đè</BaseButton>
            <BaseButton
              size="sm"
              :title="`Lưu tệp mới thành ${numbered(u.base ?? u.name, (u.copy ?? 0) + 1)}`"
              @click="keepBoth(u.id)"
            >
              Giữ cả hai
            </BaseButton>
            <BaseButton size="sm" variant="ghost" @click="skip(u.id)">Bỏ qua</BaseButton>
          </template>
          <template v-else>
            <span v-if="u.status === 'uploading'" class="pct">{{ percent(u) }}%</span>
            <AppIcon v-else-if="u.status === 'done'" class="ok" name="check-circle" :size="18" />
            <BaseButton v-if="u.status === 'done' && u.made && isArchive(u.name)" size="sm" @click="extract(u)">
              Giải nén
            </BaseButton>
            <BaseButton v-if="u.status === 'error' || u.status === 'cancelled'" size="sm" @click="retry(u.id)">Thử lại</BaseButton>
            <button
              v-if="u.status !== 'done'"
              type="button"
              class="icon-btn icon-btn-sm"
              :aria-label="isActive(u) ? `Huỷ tải lên ${u.name}` : `Bỏ ${u.name} khỏi danh sách`"
              :title="isActive(u) ? 'Huỷ' : 'Bỏ khỏi danh sách'"
              @click="dismiss(u.id)"
            >
              <AppIcon name="close" :size="14" />
            </button>
          </template>
        </span>
      </li>
      <li v-if="ordered.length > SHOWN" class="more">… và {{ num(ordered.length - SHOWN) }} tệp nữa</li>
    </ul>
    <p v-if="conflicts" class="hint">“Giữ cả hai” lưu tệp mới kèm số thứ tự, ví dụ <code>{{ numbered('index.php', 1) }}</code>.</p>

    <template #footer>
      <BaseButton class="foot-add" @click="emit('add')">
        <template #icon><AppIcon name="plus" :size="14" /></template>
        Thêm tệp
      </BaseButton>
      <BaseButton v-if="running" @click="cancelAll">Huỷ tải lên</BaseButton>
      <BaseButton data-autofocus :variant="running || conflicts ? 'secondary' : 'primary'" @click="closeUploads">
        {{ running ? 'Chạy nền' : conflicts ? 'Để sau' : 'Đóng' }}
      </BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.upline {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 12px;
  margin-bottom: 16px;
  padding: 10px 16px;
  font-size: var(--fs-sm);
}
.upline-text {
  font-weight: 500;
}
.upline-warn {
  color: var(--warn);
}
.upline-bar {
  flex: 1 1 120px;
}
.upline-pct,
.pct {
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.upline > .btn {
  margin-left: auto;
}

.bar,
.upline-bar {
  display: block;
  height: 10px;
  border-radius: 5px;
  background: color-mix(in srgb, var(--meter-ok) 17%, var(--surface));
  overflow: hidden;
}
.upline-bar {
  height: 6px;
}
.bar.is-thin {
  height: 4px;
  margin-top: 4px;
}
.fill {
  display: block;
  height: 100%;
  border-radius: inherit;
  background: var(--meter-ok);
  transition: width 0.2s ease;
}

.total {
  display: flex;
  align-items: center;
  gap: 16px;
}
.total-pct {
  flex: none;
  min-width: 3ch;
  font-size: 32px;
  font-weight: 700;
  line-height: 1;
  font-variant-numeric: tabular-nums;
}
.total-pct.is-done,
.ok {
  color: var(--ok);
}
.total-side {
  flex: 1;
  min-width: 0;
}
.total-text {
  margin: 6px 0 0;
  color: var(--text-2);
  font-size: var(--fs-sm);
  font-variant-numeric: tabular-nums;
}
.into {
  margin: 10px 0;
  color: var(--text-2);
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
.ask {
  display: grid;
  gap: 8px;
  margin-bottom: 10px;
  padding: 10px 12px;
  border: 1px solid var(--warn-border);
  border-radius: var(--radius);
  background: var(--warn-soft);
  font-size: var(--fs-sm);
}
.ask p {
  margin: 0;
}

.list {
  max-height: 46vh;
  margin: 0;
  padding: 0;
  overflow-y: auto;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  list-style: none;
}
.row {
  display: flex;
  align-items: center;
  gap: 10px;
  min-height: 52px;
  padding: 8px 10px 8px 12px;
}
.row + .row,
.more {
  border-top: 1px solid var(--border);
}
.row.is-exists {
  background: color-mix(in srgb, var(--warn-soft) 55%, transparent);
}
.what {
  display: grid;
  flex: 1;
  gap: 1px;
  min-width: 0;
}
.name {
  font-size: var(--fs-sm);
  font-weight: 600;
  overflow-wrap: anywhere;
}
.note,
.hint,
.more {
  color: var(--text-2);
  font-size: var(--fs-xs);
  font-variant-numeric: tabular-nums;
}
.is-error .note {
  color: var(--danger);
}
.hint {
  margin: 8px 0 0;
}
.more {
  padding: 10px 12px;
}
.acts {
  display: flex;
  flex: none;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
.foot-add {
  margin-right: auto;
}

/* phones: the choices of a taken name go under it, all in sight */
@media (max-width: 720px) {
  .row.is-exists {
    flex-wrap: wrap;
  }
  .row.is-exists .what {
    flex-basis: calc(100% - 40px);
  }
  .row.is-exists .acts {
    width: 100%;
  }
}
</style>
