<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, ref, shallowRef, useId } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Site, SiteNginx, SiteNginxMode, SiteNginxResp, SiteNginxVersion } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { confirmDialog } from '../../state/confirm'
import { toast } from '../../state/toast'
import { dateTime } from '../../utils/format'
import { presetsFor, type NginxPreset } from './nginxPresets'

// "Cấu hình nginx" of a website. Mode "panel": snippets the panel adds to the
// file it writes (in every server block that serves the site, and inside its
// "location /"); the rest stays automatic, so SSL, renewals and project ports
// keep working. Mode "full": the whole file, which the panel then no longer
// rewrites. Saving asks for the 2FA code again (handled by the API layer);
// nginx -t refuses a broken file and the previous one stays.
const props = defineProps<{ site: Site }>()

const CodeEditor = defineAsyncComponent(() => import('../files/CodeEditor.vue'))
type EditorHandle = { getValue: () => string }

const data = shallowRef<SiteNginxResp | null>(null)
const loadError = ref('')
const mode = ref<SiteNginxMode>('panel')
/** what the editors start from; replacing it remounts them (editorKey) */
const docs = ref<Pick<SiteNginx, 'server' | 'location' | 'full'>>({ server: '', location: '', full: '' })
const editorKey = ref(0)
const changed = ref(false)
const saving = ref(false)
const saveError = ref('')
const preview = ref('')
const previewing = ref(false)
const serverEd = ref<EditorHandle | null>(null)
const locationEd = ref<EditorHandle | null>(null)
const fullEd = ref<EditorHandle | null>(null)
const ids = { server: useId(), location: useId(), preset: useId(), presetLoc: useId() }

const serverPresets = computed(() => presetsFor(props.site, 'server'))
const locationPresets = computed(() => presetsFor(props.site, 'location'))

/** The panel's file as a starting point for writing one's own: its first line says the panel rewrites it. */
function adopt(generated: string): string {
  return generated.replace(/^# Managed by VPanel.*/, `# Website ${props.site.name}: tự viết trong panel (Website → Cấu hình nginx)`)
}

function fill(r: SiteNginxResp): void {
  data.value = r
  mode.value = r.mode
  docs.value = { server: r.server, location: r.location, full: r.full || adopt(r.generated) }
  editorKey.value++
  changed.value = false
  saveError.value = ''
  preview.value = ''
}

async function load(): Promise<void> {
  loadError.value = ''
  try {
    fill(await api.siteNginx(props.site.name))
  } catch (e) {
    if (!isHandled(e)) loadError.value = errorMessage(e)
  }
}

onMounted(load)

function current(): SiteNginx {
  return {
    mode: mode.value,
    server: serverEd.value?.getValue() ?? docs.value.server,
    location: locationEd.value?.getValue() ?? docs.value.location,
    full: fullEd.value?.getValue() ?? docs.value.full,
  }
}

/** keeps what was typed in the other mode's editors when switching */
function setMode(m: SiteNginxMode): void {
  if (m === mode.value) return
  const c = current()
  docs.value = { server: c.server, location: c.location, full: c.full }
  editorKey.value++
  mode.value = m
  changed.value = changed.value || m !== data.value?.mode
  saveError.value = ''
  preview.value = ''
}

function onDirty(d: boolean): void {
  if (d) changed.value = true
}

function insertPreset(where: 'server' | 'location', e: Event): void {
  const sel = e.target as HTMLSelectElement
  const p: NginxPreset | undefined = (where === 'server' ? serverPresets.value : locationPresets.value).find(
    (x) => x.id === sel.value,
  )
  sel.value = ''
  if (!p) return
  const c = current()
  const before = (where === 'server' ? c.server : c.location).trimEnd()
  const text = (before ? `${before}\n\n` : '') + p.text(props.site)
  docs.value = { ...c, [where]: text }
  editorKey.value++
  changed.value = true
  preview.value = ''
}

async function showPreview(): Promise<void> {
  previewing.value = true
  saveError.value = ''
  try {
    const c = current()
    preview.value = await api.previewSiteNginx(props.site.name, { server: c.server, location: c.location })
  } catch (e) {
    if (!isHandled(e)) saveError.value = errorMessage(e)
  } finally {
    previewing.value = false
  }
}

async function save(): Promise<void> {
  if (saving.value) return
  const c = current()
  if (c.mode === 'full' && data.value?.mode !== 'full') {
    const ok = await confirmDialog({
      title: 'Tự viết toàn bộ file cấu hình?',
      message:
        'Từ giờ panel không tự sửa file nginx của website này nữa: đổi tên miền, port của project, bật HTTPS… ở các tab khác sẽ không cập nhật file. Bạn có thể quay lại cấu hình của panel bất cứ lúc nào.',
      confirmText: 'Lưu file của tôi',
    })
    if (!ok) return
  }
  saving.value = true
  saveError.value = ''
  try {
    fill(await api.setSiteNginx(props.site.name, c))
    toast.success('Đã áp dụng cấu hình nginx')
  } catch (e) {
    if (!isHandled(e)) saveError.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

async function backToPanel(): Promise<void> {
  const ok = await confirmDialog({
    title: 'Dùng lại cấu hình của panel?',
    message:
      'File bạn tự viết được thay bằng file panel tạo từ cài đặt của website (giữ phần cấu hình bổ sung). Bản tự viết vẫn nằm trong lịch sử để mở lại.',
    confirmText: 'Dùng cấu hình của panel',
  })
  if (!ok) return
  saving.value = true
  saveError.value = ''
  try {
    const c = current()
    fill(await api.setSiteNginx(props.site.name, { ...c, mode: 'panel' }))
    toast.success('Website dùng lại cấu hình của panel')
  } catch (e) {
    if (!isHandled(e)) saveError.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

const opening = ref(0)

async function openVersion(v: SiteNginxVersion): Promise<void> {
  opening.value = v.id
  try {
    const ng = await api.siteNginxVersion(props.site.name, v.id)
    const c = current()
    mode.value = ng.mode
    docs.value = { server: ng.server, location: ng.location, full: ng.full || c.full }
    editorKey.value++
    changed.value = true
    saveError.value = ''
    preview.value = ''
    toast.success(`Đã mở bản lúc ${dateTime(v.time)}: bấm “Lưu và áp dụng” để dùng lại`)
  } catch (e) {
    if (!isHandled(e)) toast.error(errorMessage(e))
  } finally {
    opening.value = 0
  }
}

const modeLabel = (m: SiteNginxMode): string => (m === 'full' ? 'Tự viết toàn bộ file' : 'Cấu hình bổ sung')
</script>

<template>
  <div class="stack">
    <div v-if="loadError" class="card">
      <EmptyState icon="alert" title="Không tải được cấu hình nginx">
        {{ loadError }}
        <template #actions><BaseButton @click="load">Thử lại</BaseButton></template>
      </EmptyState>
    </div>

    <div v-else-if="!data" class="card card-pad skeleton-stack" aria-hidden="true">
      <SkeletonBlock width="30%" />
      <SkeletonBlock height="200px" />
    </div>

    <template v-else>
      <BaseCard title="Cấu hình nginx">
        <template #actions>
          <div class="seg" role="group" aria-label="Cách cấu hình">
            <button type="button" class="seg-btn" :aria-pressed="mode === 'panel'" @click="setMode('panel')">
              Bổ sung vào cấu hình của panel
            </button>
            <button type="button" class="seg-btn" :aria-pressed="mode === 'full'" @click="setMode('full')">
              Tự viết toàn bộ file
            </button>
          </div>
        </template>

        <p class="lead">
          File của website: <code>{{ data.path }}</code>.
          <template v-if="mode === 'panel'">
            Panel tạo file từ cài đặt của website và thêm phần bạn viết dưới đây, nên SSL, gia hạn chứng chỉ và đổi port
            project vẫn tự động.
          </template>
          <template v-else>
            Bạn viết toàn bộ file; panel không ghi đè nó nữa. Khi đổi tên miền, port hay SSL, hãy tự sửa file.
          </template>
          Lưu cần nhập lại mã 2FA; panel kiểm tra bằng <code>nginx -t</code>, lỗi thì giữ nguyên file cũ.
        </p>

        <AlertBox v-if="mode === 'full' && data.mode === 'full' && data.warnings.length" tone="warn" class="block">
          <p class="alert-title">File đang dùng có vấn đề</p>
          <ul class="warn-list">
            <li v-for="w in data.warnings" :key="w">{{ w }}</li>
          </ul>
        </AlertBox>

        <AlertBox v-if="saveError" tone="danger" class="block">
          <p class="alert-title">Chưa áp dụng được</p>
          <pre class="err">{{ saveError }}</pre>
        </AlertBox>

        <template v-if="mode === 'panel'">
          <section class="part">
            <div class="part-head">
              <div>
                <h3 :id="ids.server" class="part-title">Trong khối server</h3>
                <p class="part-help">
                  Thêm location, rewrite, header, chặn đường dẫn… cho mọi khối server phục vụ website (HTTP và HTTPS).
                </p>
              </div>
              <label class="sr-only" :for="ids.preset">Chèn mẫu vào khối server</label>
              <select :id="ids.preset" class="input preset" @change="insertPreset('server', $event)">
                <option value="">Chèn mẫu…</option>
                <option v-for="p in serverPresets" :key="p.id" :value="p.id">{{ p.label }}</option>
              </select>
            </div>
            <div class="editor" :aria-labelledby="ids.server">
              <CodeEditor
                :key="`s-${editorKey}`"
                ref="serverEd"
                :doc="docs.server"
                filename="server.nginx"
                :autofocus="false"
                @dirty="onDirty"
              />
            </div>
          </section>

          <section class="part">
            <div class="part-head">
              <div>
                <h3 :id="ids.location" class="part-title">Trong location /</h3>
                <p class="part-help">
                  {{
                    site.kind === 'static'
                      ? 'Áp dụng cho mọi file của website, sau dòng try_files của panel.'
                      : 'Áp dụng cho mọi yêu cầu chuyển tới app, sau các dòng proxy của panel.'
                  }}
                </p>
              </div>
              <label class="sr-only" :for="ids.presetLoc">Chèn mẫu vào location /</label>
              <select :id="ids.presetLoc" class="input preset" @change="insertPreset('location', $event)">
                <option value="">Chèn mẫu…</option>
                <option v-for="p in locationPresets" :key="p.id" :value="p.id">{{ p.label }}</option>
              </select>
            </div>
            <div class="editor editor-sm" :aria-labelledby="ids.location">
              <CodeEditor
                :key="`l-${editorKey}`"
                ref="locationEd"
                :doc="docs.location"
                filename="location.nginx"
                :autofocus="false"
                @dirty="onDirty"
              />
            </div>
          </section>
        </template>

        <section v-else class="part">
          <div class="editor editor-lg">
            <CodeEditor
              :key="`f-${editorKey}`"
              ref="fullEd"
              :doc="docs.full"
              :filename="`${site.name}.nginx`"
              :autofocus="false"
              @dirty="onDirty"
            />
          </div>
        </section>

        <div class="actions">
          <BaseButton v-if="mode === 'panel'" :loading="previewing" @click="showPreview">
            <template #icon><AppIcon name="eye" :size="14" /></template>
            Xem file hoàn chỉnh
          </BaseButton>
          <BaseButton
            v-if="mode === 'full' && data.mode === 'full'"
            :disabled="saving"
            @click="backToPanel"
          >
            Dùng lại cấu hình của panel
          </BaseButton>
          <span class="grow" />
          <span v-if="!changed" class="muted">Chưa có thay đổi</span>
          <BaseButton variant="primary" :loading="saving" :disabled="!changed" @click="save">
            <template #icon><AppIcon name="check" :size="14" /></template>
            Lưu và áp dụng
          </BaseButton>
        </div>

        <div v-if="preview" class="preview">
          <div class="preview-head">
            <span>File panel sẽ ghi (chưa lưu)</span>
            <button type="button" class="link" @click="preview = ''">Đóng</button>
          </div>
          <pre class="code">{{ preview }}</pre>
        </div>
      </BaseCard>

      <details class="card current">
        <summary class="current-head">
          <AppIcon class="chev" name="chevron-right" :size="16" />
          <span class="current-title">File nginx đang dùng</span>
          <span class="badge-mode">{{ modeLabel(data.mode) }}</span>
        </summary>
        <pre class="code">{{ data.file || '(chưa có file: nginx chưa được cài hoặc đang chạy thử)' }}</pre>
      </details>

      <BaseCard title="Các bản đã lưu" subtitle="10 lần lưu gần nhất; mở một bản rồi bấm “Lưu và áp dụng” để dùng lại" flush>
        <ul v-if="data.history.length" class="history">
          <li v-for="(v, i) in data.history" :key="v.id" class="history-row">
            <span class="history-time">{{ dateTime(v.time) }}</span>
            <span class="history-mode">{{ modeLabel(v.mode) }}</span>
            <span v-if="i === 0" class="history-now">đang dùng</span>
            <span class="grow" />
            <BaseButton size="sm" variant="ghost" :loading="opening === v.id" @click="openVersion(v)">
              Mở bản này<span class="sr-only"> ({{ dateTime(v.time) }})</span>
            </BaseButton>
          </li>
        </ul>
        <p v-else class="history-empty">Chưa lưu lần nào: website đang dùng nguyên cấu hình của panel.</p>
      </BaseCard>
    </template>
  </div>
</template>

<style scoped>
.lead {
  margin: 0 0 14px;
  color: var(--text-2);
  font-size: var(--fs-sm);
  line-height: 1.6;
}
.block {
  margin-bottom: 14px;
}
.alert-title {
  font-weight: 600;
  margin: 0 0 4px;
}
.warn-list {
  margin: 0;
  padding-left: 18px;
}
.err {
  margin: 0;
  white-space: pre-wrap;
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
}
.part + .part {
  margin-top: 18px;
}
.part-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  justify-content: space-between;
  gap: 8px 16px;
  margin-bottom: 8px;
}
.part-head > div {
  flex: 1 1 320px;
  min-width: 0;
}
.part-title {
  font-size: var(--fs-md, 15px);
  font-weight: 600;
}
.part-help {
  margin: 2px 0 0;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.preset {
  width: auto;
  max-width: 100%;
  min-width: 220px;
}
.editor {
  height: 240px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  overflow: hidden;
}
.editor-sm {
  height: 150px;
}
.editor-lg {
  height: 520px;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-top: 16px;
}
.grow {
  flex: 1;
}
.muted {
  font-size: var(--fs-sm);
  color: var(--text-3);
}
.preview {
  margin-top: 16px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  overflow: hidden;
}
.preview-head {
  display: flex;
  justify-content: space-between;
  gap: 8px;
  padding: 8px 12px;
  background: var(--surface-2);
  border-bottom: 1px solid var(--border);
  font-size: var(--fs-sm);
  font-weight: 600;
}
.code {
  margin: 0;
  padding: 12px 14px;
  max-height: 420px;
  overflow: auto;
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  line-height: 1.55;
  white-space: pre;
  tab-size: 4;
  background: var(--surface);
}
.current {
  overflow: hidden;
}
.current-head {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 14px 16px;
  cursor: pointer;
  list-style: none;
}
.current-head::-webkit-details-marker {
  display: none;
}
.current[open] .chev {
  transform: rotate(90deg);
}
.current[open] .current-head {
  border-bottom: 1px solid var(--border);
}
.current-title {
  font-weight: 600;
}
.badge-mode {
  margin-left: auto;
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.history {
  margin: 0;
  padding: 0;
  list-style: none;
}
.history-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 12px;
  padding: 8px 16px;
  border-top: 1px solid var(--border);
}
.history-row:first-child {
  border-top: 0;
}
.history-time {
  font-variant-numeric: tabular-nums;
  font-weight: 600;
  font-size: var(--fs-sm);
}
.history-mode {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.history-now {
  font-size: var(--fs-xs);
  color: var(--ok, var(--accent));
}
.history-empty {
  margin: 0;
  padding: 14px 16px;
  color: var(--text-2);
  font-size: var(--fs-sm);
}
</style>
