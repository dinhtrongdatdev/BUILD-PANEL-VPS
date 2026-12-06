<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, useId } from 'vue'
import { api } from '../../api'
import { ensureElevation, errorMessage, isHandled } from '../../api/http'
import type { Project, ProjectUploadResp, Release } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import { confirmDialog } from '../../state/confirm'
import { session } from '../../state/session'
import { toast, toastError } from '../../state/toast'
import { bytes, dateTime, nowSec, num, pct } from '../../utils/format'
import { MAX_UPLOAD_BYTES, shortSha } from './shared'

// "Triển khai": upload a new release (drag and drop or file picker, with
// progress) and the list of uploaded releases with rollback. A release is a
// single Linux binary, or a .zip / .tar.gz with the binary and the
// directories it needs; the server tells them apart by content.
const props = defineProps<{ name: string; releases: Release[] }>()
const emit = defineEmits<{ deployed: [result: ProjectUploadResp]; changed: [project: Project] }>()

/** What a chosen file looks like from here. Only `windows` and `macos` are questioned before sending. */
type FileKind = 'elf' | 'zip' | 'targz' | 'windows' | 'macos' | 'unknown'

const KIND_LABEL: Record<FileKind, string> = {
  elf: 'binary Linux',
  zip: 'gói .zip',
  targz: 'gói .tar.gz',
  windows: 'bản Windows',
  macos: 'bản macOS',
  unknown: '',
}

/** Mach-O (32/64-bit, either byte order) and universal binaries. */
const MACHO = [
  [0xfe, 0xed, 0xfa, 0xce],
  [0xfe, 0xed, 0xfa, 0xcf],
  [0xce, 0xfa, 0xed, 0xfe],
  [0xcf, 0xfa, 0xed, 0xfe],
  [0xca, 0xfe, 0xba, 0xbe],
]

// The server decides what a file is; this guess only labels the choice and
// catches the one obvious slip, a build for the wrong operating system.
function kindOf(name: string, head: Uint8Array): FileKind {
  const lower = name.toLowerCase()
  const starts = (signature: number[]): boolean => signature.every((b, i) => head[i] === b)
  if (starts([0x7f, 0x45, 0x4c, 0x46])) return 'elf'
  if (starts([0x50, 0x4b, 0x03, 0x04]) || lower.endsWith('.zip')) return 'zip'
  if (starts([0x1f, 0x8b]) || lower.endsWith('.tar.gz') || lower.endsWith('.tgz')) return 'targz'
  if (starts([0x4d, 0x5a]) || lower.endsWith('.exe')) return 'windows'
  if (MACHO.some(starts)) return 'macos'
  return 'unknown'
}

const inputId = useId()
const input = ref<HTMLInputElement | null>(null)
const startButton = ref<InstanceType<typeof BaseButton> | null>(null)
const file = shallowRef<File | null>(null)
const kind = ref<FileKind>('unknown')
/** what the server wants the administrator to know about the last upload */
const notes = ref<string[]>([])
const dragging = ref(false)
/** uploading = bytes on their way; processing = all sent, the server is installing the release */
const phase = ref<'idle' | 'uploading' | 'processing'>('idle')
const sent = ref(0)
const total = ref(0)
const error = ref('')
let controller: AbortController | null = null
// dragenter/dragleave also fire for children of the drop zone
let dragDepth = 0

const busy = computed(() => phase.value !== 'idle')
const percent = computed(() => (total.value > 0 ? Math.min(100, (sent.value / total.value) * 100) : 0))

const sorted = computed(() =>
  [...props.releases].sort((a, b) => b.time - a.time || (a.id < b.id ? 1 : a.id > b.id ? -1 : 0)),
)

async function choose(f: File | undefined): Promise<void> {
  if (!f || busy.value) return
  error.value = ''
  if (f.size === 0) {
    error.value = `“${f.name}” là tệp rỗng (hoặc là một thư mục). Hãy chọn file binary, hoặc nén thư mục thành gói .zip / .tar.gz.`
    return
  }
  if (f.size > MAX_UPLOAD_BYTES) {
    error.value = `“${f.name}” nặng ${bytes(f.size)}, vượt giới hạn ${bytes(MAX_UPLOAD_BYTES)} cho một lần tải lên.`
    return
  }
  const head = await magic(f)
  if (!head) {
    error.value = `Không đọc được “${f.name}”. Hãy chọn lại tệp.`
    return
  }
  kind.value = kindOf(f.name, head)
  file.value = f
  // the picker is hidden now: hand the keyboard to the next step
  await nextTick()
  ;(startButton.value?.$el as HTMLElement | undefined)?.focus()
}

function onPick(e: Event): void {
  const el = e.target as HTMLInputElement
  void choose(el.files?.[0])
  // so that picking the same path again (after a rebuild) fires "change"
  el.value = ''
}

function hasFiles(e: DragEvent): boolean {
  return !!e.dataTransfer && Array.from(e.dataTransfer.types).includes('Files')
}

function onDragEnter(e: DragEvent): void {
  if (!hasFiles(e) || busy.value) return
  dragDepth++
  dragging.value = true
}

function onDragLeave(): void {
  dragDepth = Math.max(0, dragDepth - 1)
  if (dragDepth === 0) dragging.value = false
}

function onDrop(e: DragEvent): void {
  dragDepth = 0
  dragging.value = false
  void choose(e.dataTransfer?.files[0])
}

async function clear(): Promise<void> {
  if (busy.value) return
  file.value = null
  error.value = ''
  await nextTick()
  input.value?.focus()
}

// A file dropped next to the zone would make the browser navigate to it and
// throw the page away (with an upload or unsaved settings in it).
function swallowFileDrop(e: DragEvent): void {
  if (hasFiles(e)) e.preventDefault()
}

onMounted(() => {
  window.addEventListener('dragover', swallowFileDrop)
  window.addEventListener('drop', swallowFileDrop)
})

onBeforeUnmount(() => {
  window.removeEventListener('dragover', swallowFileDrop)
  window.removeEventListener('drop', swallowFileDrop)
})

/** First bytes of the file, or null when it can no longer be read (changed or removed on disk). */
async function magic(f: File): Promise<Uint8Array | null> {
  try {
    return new Uint8Array(await f.slice(0, 4).arrayBuffer())
  } catch {
    return null
  }
}

function fileGone(): void {
  file.value = null
  error.value = 'Không đọc được tệp: có thể nó đã thay đổi trên máy bạn sau khi chọn (build lại?). Hãy chọn lại tệp.'
}

async function start(): Promise<void> {
  const f = file.value
  if (!f || busy.value) return
  error.value = ''

  const head = await magic(f)
  if (!head) {
    fileGone()
    return
  }
  // (read again: the file may have been rebuilt since it was chosen)
  kind.value = kindOf(f.name, head)
  if (kind.value === 'windows' || kind.value === 'macos') {
    const ok = await confirmDialog({
      title: 'Tệp này không chạy được trên Linux',
      message:
        kind.value === 'windows'
          ? `File .exe là bản Windows — hãy build với GOOS=linux. Vẫn tải “${f.name}” lên?`
          : `“${f.name}” là bản macOS — hãy build với GOOS=linux. Vẫn tải tệp này lên?`,
      confirmText: 'Vẫn tải lên',
      danger: true,
    })
    if (!ok) return
  }

  // Deploying needs a fresh 2FA confirmation. When the session is known not
  // to have one, ask before sending rather than after the server has refused
  // a body of up to 300 MB (upload() still handles that answer, once).
  if ((session.user?.elevated_until ?? 0) <= nowSec() && !(await ensureElevation())) return

  controller = new AbortController()
  notes.value = []
  sent.value = 0
  total.value = f.size
  phase.value = 'uploading'
  try {
    const result = await api.uploadBinary(props.name, f, {
      signal: controller.signal,
      onProgress(done, all) {
        sent.value = done
        total.value = all
        phase.value = done >= all ? 'processing' : 'uploading'
      },
    })
    file.value = null
    notes.value = result.notes
    toast.success(`Đã triển khai bản mới (${shortSha(result.release.sha256)})`)
    emit('deployed', result)
  } catch (e) {
    if (isHandled(e)) return
    // A file that changed on disk mid-way fails like a dropped connection.
    if (!(await magic(f))) fileGone()
    else error.value = errorMessage(e)
  } finally {
    controller = null
    phase.value = 'idle'
  }
}

function cancel(): void {
  controller?.abort()
}

onBeforeUnmount(cancel)

// ---- releases ----

const rolling = ref('')

async function rollback(r: Release): Promise<void> {
  if (rolling.value) return
  const ok = await confirmDialog({
    title: 'Quay lại bản trước',
    message: `Chạy lại bản tải lên lúc ${dateTime(r.time)} (${shortSha(r.sha256)})? Dịch vụ sẽ khởi động lại bằng bản đó; các thư mục đi kèm trong gói cũng quay về bản đó, còn thư mục ghi được thì giữ nguyên.`,
    confirmText: 'Quay lại bản này',
  })
  if (!ok) return
  rolling.value = r.id
  try {
    emit('changed', await api.rollbackProject(props.name, r.id))
    toast.success(`Đã quay lại bản ${shortSha(r.sha256)}`)
  } catch (e) {
    toastError(e)
  } finally {
    rolling.value = ''
  }
}
</script>

<template>
  <BaseCard title="Triển khai" subtitle="Tải binary hoặc gói mới lên; dịch vụ khởi động lại bằng bản vừa tải" flush>
    <div class="deploy">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>

      <!-- what the server had to say about the release that was just installed -->
      <AlertBox v-if="notes.length" tone="info">
        <p class="notes-title">Lưu ý về bản vừa triển khai</p>
        <ul class="notes">
          <li v-for="(note, i) in notes" :key="i">{{ note }}</li>
        </ul>
        <button type="button" class="link" @click="notes = []">Đã hiểu, ẩn lưu ý</button>
      </AlertBox>

      <!-- upload in progress -->
      <div v-if="busy && file" class="up" role="group" aria-label="Tiến trình tải lên">
        <div class="up-head">
          <span class="up-name">{{ file.name }}</span>
          <span class="up-num">
            {{ phase === 'processing' ? 'Đang xử lý trên máy chủ…' : `${bytes(sent)} / ${bytes(total)}` }}
            <strong>{{ pct(percent) }}</strong>
          </span>
        </div>
        <div
          class="up-bar"
          :class="{ 'is-processing': phase === 'processing' }"
          role="progressbar"
          aria-label="Tải tệp lên"
          aria-valuemin="0"
          aria-valuemax="100"
          :aria-valuenow="Math.round(percent)"
          :aria-valuetext="phase === 'processing' ? 'Đã gửi xong, máy chủ đang xử lý' : undefined"
        >
          <div class="up-fill" :style="{ width: `${percent}%` }" />
        </div>
        <div class="form-actions">
          <BaseButton size="sm" @click="cancel">Huỷ tải lên</BaseButton>
        </div>
      </div>

      <!-- a file is chosen: confirm before it replaces the running release -->
      <div v-else-if="file" class="chosen">
        <AppIcon name="box" :size="20" />
        <div class="chosen-text">
          <span class="up-name">{{ file.name }}</span>
          <span class="chosen-size">
            {{ bytes(file.size) }}
            <template v-if="KIND_LABEL[kind]">
              ·
              <span :class="{ 'is-wrong': kind === 'windows' || kind === 'macos' }">{{ KIND_LABEL[kind] }}</span>
            </template>
          </span>
        </div>
        <div class="form-actions">
          <BaseButton ref="startButton" variant="primary" @click="start">
            <template #icon><AppIcon name="upload" :size="14" /></template>
            Tải lên và triển khai
          </BaseButton>
          <BaseButton @click="clear">Bỏ chọn</BaseButton>
        </div>
      </div>

      <!-- drop zone / file picker -->
      <label
        v-show="!file"
        class="drop"
        :class="{ 'is-over': dragging }"
        :for="inputId"
        @dragenter.prevent="onDragEnter"
        @dragover.prevent
        @dragleave="onDragLeave"
        @drop.prevent="onDrop"
      >
        <input :id="inputId" ref="input" class="sr-only" type="file" :disabled="busy" @change="onPick" />
        <AppIcon name="upload" :size="24" />
        <span class="drop-title">
          Kéo thả binary hoặc gói .zip / .tar.gz vào đây, hoặc <span class="drop-link">chọn tệp</span>
        </span>
        <span class="drop-hint">
          Binary build bằng <code>GOOS=linux go build</code>. Tối đa {{ bytes(MAX_UPLOAD_BYTES) }} mỗi lần tải lên.
        </span>
      </label>

      <!-- how deployments work, in three lines -->
      <ul class="how">
        <li>
          Tải lên <strong>một file binary Linux</strong>, hoặc <strong>một gói .zip / .tar.gz</strong> chứa binary cùng
          các thư mục đi kèm (web, templates, cấu hình…).
        </li>
        <li>
          Các thư mục trong gói đi theo từng bản phát hành: chỉ đọc, và quay lại bản cũ thì chúng cũng quay lại.
        </li>
        <li>
          Thư mục ứng dụng cần ghi (ví dụ <code>upload</code>) khai báo ở mục “Thư mục ghi được” trong Cấu hình: chúng
          được giữ nguyên qua mọi lần deploy.
        </li>
        <li>
          Thư mục làm việc của ứng dụng chính là thư mục dữ liệu của nó, nên đường dẫn tương đối như
          <code>./web</code> và <code>./upload</code> dùng được ngay.
        </li>
      </ul>
    </div>

    <h3 class="rel-title">Các bản đã tải lên</h3>
    <div v-if="sorted.length" class="table-wrap">
      <!-- explicit roles: on a narrow screen each release is laid out as a block (display: grid) -->
      <table class="table rel" role="table">
        <thead role="rowgroup">
          <tr role="row">
            <th role="columnheader" scope="col">Thời gian</th>
            <th role="columnheader" scope="col">File thực thi</th>
            <th role="columnheader" scope="col" class="is-num">Kích thước</th>
            <th role="columnheader" scope="col">SHA-256</th>
            <th role="columnheader" scope="col" class="is-action">
              <span class="sr-only">Trạng thái và thao tác</span>
            </th>
          </tr>
        </thead>
        <tbody role="rowgroup">
          <tr v-for="r in sorted" :key="r.id" role="row">
            <td role="cell" class="is-time is-nowrap is-num-left">
              {{ dateTime(r.time) }}
              <span class="cell-sub is-mono">{{ r.id }}</span>
            </td>
            <td role="cell" class="is-exec">
              <span class="rel-exec">{{ r.exec || '–' }}</span>
              <span v-if="r.files > 1" class="cell-sub">{{ num(r.files) }} tệp</span>
            </td>
            <td role="cell" class="is-size is-num">{{ bytes(r.size) }}</td>
            <td role="cell" class="is-sha is-mono" :title="r.sha256">{{ shortSha(r.sha256) }}</td>
            <td role="cell" class="is-action">
              <BaseBadge v-if="r.current" tone="ok">
                <AppIcon name="check" :size="14" />
                Đang dùng
              </BaseBadge>
              <BaseButton
                v-else
                size="sm"
                :loading="rolling === r.id"
                :disabled="busy || (!!rolling && rolling !== r.id)"
                @click="rollback(r)"
              >
                Quay lại bản này
              </BaseButton>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-else class="rel-none">Chưa có bản nào. Bản đầu tiên bạn tải lên sẽ được chạy ngay.</p>
  </BaseCard>
</template>

<style scoped>
.deploy {
  display: grid;
  gap: 12px;
  padding: 16px;
}

.drop {
  display: grid;
  justify-items: center;
  gap: 6px;
  padding: 26px 16px;
  border: 1.5px dashed var(--border-strong);
  border-radius: var(--radius-lg);
  background: var(--surface-2);
  color: var(--text-3);
  text-align: center;
  cursor: pointer;
  transition: border-color 0.12s ease, background-color 0.12s ease;
}
.drop:hover {
  border-color: var(--text-3);
}
.drop:focus-within {
  outline: 2px solid var(--focus);
  outline-offset: 2px;
}
.drop.is-over {
  border-color: var(--accent);
  background: var(--accent-soft);
  color: var(--accent);
}
.drop-title {
  font-weight: 500;
  color: var(--text);
}
.drop-link {
  color: var(--accent);
  text-decoration: underline;
  text-underline-offset: 2px;
}
.drop-hint {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.drop-hint code {
  font-size: var(--fs-xs);
  color: var(--text);
}

.chosen {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 12px;
  padding: 12px 14px;
  border: 1px solid var(--border);
  border-radius: var(--radius-lg);
  background: var(--surface-2);
  color: var(--text-2);
}
.chosen-text {
  flex: 1 1 180px;
  display: grid;
  min-width: 0;
  line-height: 1.35;
}
.chosen-size {
  font-size: var(--fs-xs);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.chosen-size .is-wrong {
  font-weight: 600;
  color: var(--warn);
}

.notes-title {
  font-weight: 600;
}
.notes {
  display: grid;
  gap: 2px;
  margin: 4px 0 6px;
  padding-left: 18px;
  overflow-wrap: anywhere;
}

.how {
  display: grid;
  gap: 4px;
  margin: 2px 0 0;
  padding-left: 18px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.how strong {
  font-weight: 600;
  color: var(--text);
}
.how code {
  font-size: var(--fs-xs);
  color: var(--text);
}

.up {
  display: grid;
  gap: 8px;
  padding: 12px 14px;
  border: 1px solid var(--border);
  border-radius: var(--radius-lg);
  background: var(--surface-2);
}
.up-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: 2px 12px;
}
.up-name {
  min-width: 0;
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  font-weight: 600;
  color: var(--text);
  overflow-wrap: anywhere;
}
.up-num {
  font-size: var(--fs-sm);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.up-num strong {
  margin-left: 6px;
  color: var(--text);
}
.up-bar {
  height: 8px;
  border-radius: 4px;
  background: color-mix(in srgb, var(--meter-ok) 17%, var(--surface));
  overflow: hidden;
}
.up-fill {
  height: 100%;
  border-radius: 4px;
  background: var(--meter-ok);
  transition: width 0.2s ease;
}
.up-bar.is-processing .up-fill {
  animation: pulse 1.2s ease-in-out infinite;
}

.rel-title {
  padding: 12px 16px 10px;
  border-top: 1px solid var(--border);
  font-size: var(--fs-sm);
  font-weight: 600;
}
.rel-none {
  padding: 0 16px 16px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.cell-sub.is-mono,
.rel-exec {
  font-family: var(--font-mono);
}
.rel-exec {
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}

/* Narrow content column: a release is three lines (time + action, executable,
   size + hash) instead of a row that has to be scrolled sideways to reach
   its button. */
@container page (max-width: 560px) {
  .rel,
  .rel tbody,
  .rel td {
    display: block;
  }
  .rel thead {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
  }
  .rel tbody tr {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 4px 12px;
    align-items: center;
    padding: 10px 16px;
    border-top: 1px solid var(--border);
  }
  .rel td,
  .rel td:first-child,
  .rel td:last-child {
    width: auto;
    padding: 0;
    border: 0;
    text-align: left;
    white-space: normal;
  }
  .rel tbody tr:hover td {
    background: transparent;
  }
  .rel .is-time {
    grid-area: 1 / 1;
  }
  .rel .is-action {
    grid-area: 1 / 2;
  }
  .rel .is-exec {
    grid-area: 2 / 1 / auto / -1;
  }
  .rel .is-exec .cell-sub {
    display: inline;
    margin-left: 8px;
  }
  .rel .is-size {
    grid-area: 3 / 1;
    color: var(--text-2);
  }
  .rel .is-sha {
    grid-area: 3 / 2;
    text-align: right;
    color: var(--text-2);
  }
}

@keyframes pulse {
  50% {
    opacity: 0.45;
  }
}
</style>
