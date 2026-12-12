<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onMounted, reactive, ref, shallowRef } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { ConfigParam, ServiceConfig, ServiceConfigSetReq, ServiceInfo } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import FormField from '../../components/ui/FormField.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { confirmDialog } from '../../state/confirm'
import { toast } from '../../state/toast'
import { num } from '../../utils/format'
import { appTitle, type ConfigSource } from './catalog'

// "Cấu hình" of an app: a form built from the parameters the server describes
// (each one automatic unless overridden), extra raw configuration in the code
// editor, and the file the panel generates, read-only. Saving restarts the
// service; when it does not come back the server restores the old
// configuration and says why.
const props = defineProps<{ service?: ServiceInfo; source?: ConfigSource }>()
const emit = defineEmits<{ saved: [] }>()

// CodeMirror is a chunk of its own, loaded with this tab.
const CodeEditor = defineAsyncComponent(() => import('../files/CodeEditor.vue'))
type EditorHandle = { getValue: () => string; markSaved: () => void; setValue: (text: string) => void }

const title = computed(() => props.source?.title ?? (props.service ? appTitle(props.service) : ''))

function loadConfig(): Promise<ServiceConfig> {
  if (props.source) return props.source.load()
  return api.serviceConfig(props.service?.name ?? '')
}

function saveConfig(req: ServiceConfigSetReq): Promise<ServiceConfig> {
  if (props.source) return props.source.save(req)
  return api.serviceConfigSet(props.service?.name ?? '', req)
}

const config = shallowRef<ServiceConfig | null>(null)
const loadError = ref('')
const loading = ref(false)
/** key -> override as typed ("" = automatic) */
const values = reactive<Record<string, string>>({})
const errors = reactive<Record<string, string>>({})
const customDirty = ref(false)
const saving = ref(false)
const saveError = ref('')
const editor = ref<EditorHandle | null>(null)
const formEl = ref<HTMLFormElement | null>(null)

const params = computed(() => config.value?.params ?? [])
const valuesDirty = computed(() => params.value.some((p) => (values[p.key] ?? '').trim() !== p.value))
const dirty = computed(() => valuesDirty.value || customDirty.value)

/** the editor highlights by file name: MariaDB's .cnf gets ini colours */
const customName = computed(() => {
  const path = config.value?.custom_path ?? ''
  return path.slice(path.lastIndexOf('/') + 1) || 'custom.conf'
})

function fill(c: ServiceConfig): void {
  config.value = c
  for (const k of Object.keys(values)) delete values[k]
  for (const k of Object.keys(errors)) delete errors[k]
  for (const p of c.params) values[p.key] = p.value
}

async function load(): Promise<void> {
  if (loading.value) return
  loading.value = true
  loadError.value = ''
  try {
    fill(await loadConfig())
  } catch (e) {
    if (!isHandled(e)) loadError.value = errorMessage(e)
  } finally {
    loading.value = false
  }
}

onMounted(load)

// ---- one parameter ----
const isAuto = (p: ConfigParam): boolean => (values[p.key] ?? '').trim() === ''

function onInput(p: ConfigParam, e: Event): void {
  values[p.key] = (e.target as HTMLInputElement | HTMLSelectElement).value
  errors[p.key] = ''
  saveError.value = ''
}

/** Pressed = automatic. Releasing it starts an override from the automatic value. */
async function toggleAuto(p: ConfigParam, inputId: string): Promise<void> {
  errors[p.key] = ''
  if (!isAuto(p)) {
    values[p.key] = ''
    return
  }
  values[p.key] = p.auto
  await nextTick()
  const el = document.getElementById(inputId)
  if (el instanceof HTMLInputElement) {
    el.focus()
    el.select()
  }
}

function onOff(v: string): string {
  return v === 'on' ? 'bật' : v === 'off' ? 'tắt' : v || '–'
}

/** an override the server reports that is not among the options is still shown */
function optionsOf(p: ConfigParam): string[] {
  return p.value && !p.options.includes(p.value) ? [...p.options, p.value] : p.options
}

const autoText = (p: ConfigParam): string => (p.auto ? `${p.auto}${p.unit ? ` ${p.unit}` : ''}` : '–')

function validate(): boolean {
  let ok = true
  for (const p of params.value) {
    errors[p.key] = ''
    const v = (values[p.key] ?? '').trim()
    if (!v || p.type !== 'int') continue
    const unit = p.unit ? ` ${p.unit}` : ''
    if (!/^-?\d+$/.test(v)) {
      errors[p.key] = 'Nhập một số nguyên, hoặc bấm “Tự động”.'
      ok = false
    } else if (p.max > p.min && (Number(v) < p.min || Number(v) > p.max)) {
      errors[p.key] = `Nhập số từ ${num(p.min)} đến ${num(p.max)}${unit}.`
      ok = false
    }
  }
  return ok
}

// ---- save ----
function syncEditor(text: string): void {
  const ed = editor.value
  if (!ed) return
  if (ed.getValue() === text) ed.markSaved()
  else ed.setValue(text)
}

async function save(): Promise<void> {
  const c = config.value
  if (saving.value || !c) return
  saveError.value = ''
  if (!validate()) {
    await nextTick()
    formEl.value?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
    return
  }
  const ok = await confirmDialog({
    title: dirty.value ? `Lưu và khởi động lại ${title.value}?` : `Áp dụng lại cấu hình và khởi động lại ${title.value}?`,
    message:
      `${title.value} khởi động lại với cấu hình mới: các kết nối đang mở bị ngắt trong vài giây. ` +
      `Nếu ${title.value} không chạy được với cấu hình mới, panel tự quay về cấu hình cũ.`,
    confirmText: 'Lưu và khởi động lại',
  })
  if (!ok) return
  saving.value = true
  try {
    const next = await saveConfig({
      values: Object.fromEntries(c.params.map((p) => [p.key, (values[p.key] ?? '').trim()])),
      custom: editor.value?.getValue() ?? c.custom,
    })
    fill(next)
    syncEditor(next.custom)
    toast.success(`Đã lưu cấu hình và khởi động lại ${title.value}`)
    emit('saved')
  } catch (e) {
    // The server put the previous configuration back; the form keeps the edits so they can be fixed.
    if (!isHandled(e)) saveError.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

function revert(): void {
  const c = config.value
  if (!c) return
  saveError.value = ''
  fill(c)
  syncEditor(c.custom)
}
</script>

<template>
  <div v-if="!config && loadError" class="card">
    <EmptyState icon="alert" title="Không tải được cấu hình">
      {{ loadError }}
      <template #actions>
        <BaseButton :loading="loading" @click="load">
          <template #icon><AppIcon name="refresh" :size="14" /></template>
          Thử lại
        </BaseButton>
      </template>
    </EmptyState>
  </div>

  <div v-else-if="!config" class="stack" aria-hidden="true">
    <div class="card card-pad skeleton-stack">
      <SkeletonBlock width="20%" />
      <SkeletonBlock v-for="i in 4" :key="i" height="34px" :width="`${70 - i * 8}%`" />
    </div>
    <div class="card card-pad skeleton-stack">
      <SkeletonBlock width="25%" />
      <SkeletonBlock height="160px" />
    </div>
  </div>

  <form v-else ref="formEl" class="stack" novalidate @submit.prevent="save">
    <BaseCard
      title="Thông số"
      subtitle="Để “Tự động” thì panel tự tính theo RAM và CPU của VPS này; chỉ đặt giá trị riêng khi bạn biết mình cần gì."
    >
      <p v-if="params.length === 0" class="muted">Ứng dụng này không có thông số nào chỉnh được ở đây.</p>
      <div v-else class="params">
        <div v-for="p in params" :key="p.key" class="param" :class="{ 'is-custom': !isAuto(p) }">
          <FormField v-slot="f" :label="p.label || p.key" :hint="p.help || undefined" :error="errors[p.key] || undefined">
            <div v-if="p.type === 'int'" class="param-row">
              <span class="param-input">
                <input
                  :id="f.id"
                  class="input is-mono"
                  type="number"
                  inputmode="numeric"
                  step="1"
                  :min="p.max > p.min ? p.min : undefined"
                  :max="p.max > p.min ? p.max : undefined"
                  :placeholder="p.auto"
                  :value="values[p.key]"
                  :disabled="saving"
                  :aria-invalid="f.invalid || undefined"
                  :aria-describedby="f.describedby"
                  @input="onInput(p, $event)"
                />
                <span v-if="p.unit" class="param-unit">{{ p.unit }}</span>
              </span>
              <span class="param-auto">Tự động: {{ autoText(p) }}</span>
              <button
                type="button"
                class="auto-btn"
                :aria-pressed="isAuto(p)"
                :disabled="saving"
                :title="isAuto(p) ? 'Đặt giá trị riêng' : 'Quay về giá trị tự động'"
                @click="toggleAuto(p, f.id)"
              >
                Tự động
              </button>
            </div>

            <select
              v-else-if="p.type === 'bool'"
              :id="f.id"
              class="input param-select"
              :value="values[p.key]"
              :disabled="saving"
              :aria-describedby="f.describedby"
              @change="onInput(p, $event)"
            >
              <option value="">Tự động ({{ onOff(p.auto) }})</option>
              <option value="on">Bật</option>
              <option value="off">Tắt</option>
            </select>

            <select
              v-else-if="p.type === 'enum'"
              :id="f.id"
              class="input param-select"
              :value="values[p.key]"
              :disabled="saving"
              :aria-describedby="f.describedby"
              @change="onInput(p, $event)"
            >
              <option value="">Tự động ({{ p.auto || '–' }})</option>
              <option v-for="o in optionsOf(p)" :key="o" :value="o">{{ o }}</option>
            </select>

            <div v-else class="param-row">
              <input
                :id="f.id"
                class="input is-mono param-text"
                type="text"
                autocomplete="off"
                spellcheck="false"
                :placeholder="p.auto"
                :value="values[p.key]"
                :disabled="saving"
                :aria-describedby="f.describedby"
                @input="onInput(p, $event)"
              />
              <span class="param-auto">Tự động: {{ autoText(p) }}</span>
            </div>
          </FormField>
          <p class="param-meta">
            <code>{{ p.key }}</code>
            <span v-if="!isAuto(p)" class="param-flag">Đã đặt riêng</span>
          </p>
        </div>
      </div>
    </BaseCard>

    <BaseCard title="Cấu hình bổ sung" :subtitle="config.custom_help || undefined">
      <p v-if="config.custom_path" class="path">
        Lưu tại <code>{{ config.custom_path }}</code>
      </p>
      <div class="custom-editor">
        <CodeEditor
          ref="editor"
          :doc="config.custom"
          :filename="customName"
          :autofocus="false"
          @dirty="customDirty = $event"
        />
      </div>
    </BaseCard>

    <details class="card effective">
      <summary class="effective-head">
        <AppIcon class="effective-chevron" name="chevron-right" :size="16" />
        <span class="effective-title">File cấu hình do panel tạo</span>
        <code v-if="config.effective_path" class="effective-path">{{ config.effective_path }}</code>
      </summary>
      <div class="effective-body">
        <p class="effective-note">
          Chỉ để xem: panel ghi lại file này mỗi lần lưu. Muốn đổi, dùng các thông số hoặc “Cấu hình bổ sung” ở trên.
        </p>
        <pre class="effective-text">{{ config.effective || '(trống)' }}</pre>
      </div>
    </details>

    <div class="card savebar">
      <AlertBox v-if="saveError" tone="danger">
        <p class="save-error-title">Chưa áp dụng được cấu hình mới</p>
        <p class="save-error-text">{{ saveError }}</p>
      </AlertBox>
      <div class="savebar-row">
        <span class="savebar-note" role="status">{{ dirty ? 'Có thay đổi chưa lưu.' : 'Không có thay đổi.' }}</span>
        <BaseButton :disabled="!dirty || saving" @click="revert">Hoàn tác</BaseButton>
        <BaseButton type="submit" variant="primary" :loading="saving">
          <template #icon><AppIcon name="refresh" :size="14" /></template>
          Lưu và khởi động lại
        </BaseButton>
      </div>
    </div>
  </form>
</template>

<style scoped>
.muted {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.params {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 340px), 1fr));
  gap: 18px 24px;
  align-items: start;
}
.param {
  display: grid;
  gap: 4px;
  min-width: 0;
}
.param-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 10px;
}
.param-input {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.param-input .input {
  width: 9.5em;
}
.param-unit {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.param-text {
  flex: 1 1 160px;
  min-width: 0;
}
.param-select {
  max-width: 100%;
  width: auto;
  min-width: 12em;
}
.param-auto {
  font-size: var(--fs-sm);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
/* a small toggle: pressed = the automatic value is used */
.auto-btn {
  padding: 2px 10px;
  border: 1px solid var(--border-strong);
  border-radius: 999px;
  background: var(--surface);
  font-size: var(--fs-xs);
  font-weight: 600;
  color: var(--text-2);
}
.auto-btn:hover:not(:disabled) {
  color: var(--text);
  background: var(--surface-3);
}
.auto-btn[aria-pressed='true'] {
  border-color: var(--accent-border);
  background: var(--accent-soft);
  color: var(--accent);
}
.auto-btn:disabled {
  opacity: 0.5;
}
.param-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 8px;
}
.param-meta code {
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  color: var(--text-3);
  overflow-wrap: anywhere;
}
.param-flag {
  font-size: var(--fs-xs);
  font-weight: 600;
  color: var(--accent);
}

.path {
  margin-bottom: 10px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.path code,
.effective-path {
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  color: var(--text);
  overflow-wrap: anywhere;
}
.custom-editor {
  display: flex;
  height: 300px;
  min-height: 160px;
  overflow: hidden;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius);
  resize: vertical;
}

.effective-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 10px;
  padding: 14px 16px;
  cursor: pointer;
  list-style: none;
  border-radius: var(--radius-lg);
}
.effective-head::-webkit-details-marker {
  display: none;
}
.effective-head:hover {
  background: var(--surface-2);
}
.effective-chevron {
  flex: none;
  color: var(--text-2);
  transition: transform 0.15s ease;
}
.effective[open] .effective-chevron {
  transform: rotate(90deg);
}
.effective-title {
  font-weight: 600;
}
.effective[open] .effective-head {
  border-bottom: 1px solid var(--border);
  border-radius: var(--radius-lg) var(--radius-lg) 0 0;
}
.effective-body {
  display: grid;
  gap: 10px;
  padding: 12px 16px 16px;
}
.effective-note {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.effective-text {
  max-height: 420px;
  margin: 0;
  padding: 10px 14px;
  overflow: auto;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--surface-2);
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  line-height: 1.55;
  white-space: pre;
  tab-size: 4;
}

/* stays in view at the bottom of the window while the form is longer than it */
.savebar {
  position: sticky;
  bottom: 12px;
  z-index: 5;
  display: grid;
  gap: 10px;
  padding: 12px 16px;
  box-shadow: var(--shadow-pop);
}
.savebar-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
}
.savebar-note {
  margin-right: auto;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.save-error-title {
  font-weight: 600;
}
.save-error-text {
  margin-top: 2px;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
