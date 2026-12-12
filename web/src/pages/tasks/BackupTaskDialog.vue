<script setup lang="ts">
import { computed, nextTick, reactive, ref, shallowRef, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { BackupTarget, Task, TaskSettings } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import FilePicker from '../files/FilePicker.vue'
import { FILE_ROOT } from '../files/paths'
import SchedulePicker from './SchedulePicker.vue'
import { DEFAULT_EXCLUDE, emptyBackupTask } from './shared'

// "Thêm lịch sao lưu" / "Sửa": what to back up, how many copies to keep,
// where the copies go, then when.
const props = defineProps<{ open: boolean; task: Task | null }>()
const emit = defineEmits<{ close: []; saved: [task: Task]; targets: [] }>()

const formId = useId()
const kindName = useId()
const formEl = ref<HTMLFormElement | null>(null)
const form = reactive<TaskSettings>(emptyBackupTask('backup_files'))
const exclude = ref('')
const timeoutHours = ref('')
const errors = reactive({ name: '', sources: '', keep: '', timeout: '' })
const busy = ref(false)
const error = ref('')
const scheduleOk = ref(true)

const targets = shallowRef<BackupTarget[] | null>(null)
const databases = shallowRef<string[] | null>(null)
const mariaMissing = ref(false)

const KINDS = [
  { value: 'backup_files', label: 'Thư mục', desc: 'Website, project, file tải lên trong /www/wwwroot', icon: 'folder' },
  { value: 'backup_mariadb', label: 'MariaDB', desc: 'Mỗi database một file .sql.gz', icon: 'database' },
] as const

watch(
  () => props.open,
  (open) => {
    if (!open) return
    const t = props.task
    Object.assign(form, t ? structuredClone({ ...emptyBackupTask('backup_files'), ...t }) : emptyBackupTask('backup_files'))
    exclude.value = form.exclude.join('\n')
    timeoutHours.value = t?.timeout_sec ? String(Math.round(t.timeout_sec / 3600) || 1) : ''
    Object.assign(errors, { name: '', sources: '', keep: '', timeout: '' })
    error.value = ''
    busy.value = false
    void load()
  },
)

watch(
  () => form.kind,
  (k, was) => {
    if (!props.task && was && k !== was) exclude.value = k === 'backup_files' ? DEFAULT_EXCLUDE.join('\n') : ''
  },
)

async function load(): Promise<void> {
  try {
    targets.value = await api.backupTargets()
  } catch (e) {
    if (!isHandled(e)) targets.value = []
  }
  try {
    const m = await api.mariadb()
    mariaMissing.value = !m.installed
    databases.value = m.databases.map((d) => d.name)
  } catch {
    // not installed (or not reachable): nothing to pick
    mariaMissing.value = true
    databases.value = []
  }
}

const hasTargets = computed(() => form.targets.length > 0)
watch(hasTargets, (has) => {
  if (!has) form.keep_local = true
})

function toggleTarget(id: number): void {
  form.targets = form.targets.includes(id) ? form.targets.filter((x) => x !== id) : [...form.targets, id]
}
function toggleDb(name: string): void {
  form.databases = form.databases.includes(name) ? form.databases.filter((x) => x !== name) : [...form.databases, name]
}

// ---- sources ----
const picking = ref(false)
function onPick(path: string): void {
  if (!form.sources.includes(path)) form.sources = [...form.sources, path]
  errors.sources = ''
  picking.value = false
}
function removeSource(p: string): void {
  form.sources = form.sources.filter((x) => x !== p)
}

function validate(): boolean {
  Object.assign(errors, { name: '', sources: '', keep: '', timeout: '' })
  if (!form.name.trim()) errors.name = 'Hãy đặt tên'
  if (form.kind === 'backup_files' && form.sources.length === 0) errors.sources = 'Hãy chọn ít nhất một thư mục'
  if (!(Number.isInteger(form.keep) && form.keep >= 1 && form.keep <= 365)) errors.keep = 'Từ 1 đến 365'
  form.timeout_sec = 0
  if (timeoutHours.value.trim()) {
    const n = Number(timeoutHours.value)
    if (!Number.isInteger(n) || n < 1 || n > 24) errors.timeout = 'Từ 1 đến 24 giờ'
    else form.timeout_sec = n * 3600
  }
  return !Object.values(errors).some(Boolean) && scheduleOk.value
}

async function submit(): Promise<void> {
  if (busy.value) return
  error.value = ''
  if (!validate()) {
    await nextTick()
    formEl.value?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
    return
  }
  busy.value = true
  try {
    const body: TaskSettings = {
      ...form,
      exclude:
        form.kind === 'backup_files'
          ? exclude.value
              .split('\n')
              .map((s) => s.trim())
              .filter(Boolean)
          : [],
      sources: form.kind === 'backup_files' ? [...form.sources] : [],
      databases: form.kind === 'backup_mariadb' ? [...form.databases] : [],
      targets: [...form.targets],
      schedule: { ...form.schedule, weekdays: [...form.schedule.weekdays] },
    }
    emit('saved', props.task ? await api.updateTask(body) : await api.createTask(body))
  } catch (e) {
    if (isHandled(e)) return
    error.value = errorMessage(e)
    await nextTick()
    formEl.value?.querySelector('.alert')?.scrollIntoView({ block: 'nearest' })
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="task ? `Sửa lịch sao lưu ${task.name}` : 'Thêm lịch sao lưu'"
    size="md"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="emit('close')"
  >
    <form :id="formId" ref="formEl" class="bform" novalidate @submit.prevent="submit">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>

      <FormField v-slot="f" label="Tên" :error="errors.name">
        <input
          :id="f.id"
          v-model="form.name"
          class="input"
          type="text"
          maxlength="64"
          placeholder="Ví dụ: Website shop hằng đêm"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @input="errors.name = ''"
        />
      </FormField>

      <div v-if="!task" class="field">
        <span :id="`${kindName}-label`" class="field-label">Sao lưu gì</span>
        <div class="kinds" role="radiogroup" :aria-labelledby="`${kindName}-label`">
          <label v-for="k in KINDS" :key="k.value" class="kind" :class="{ 'is-on': form.kind === k.value }">
            <input v-model="form.kind" type="radio" :name="kindName" :value="k.value" />
            <span class="kind-icon" aria-hidden="true"><AppIcon :name="k.icon" :size="18" /></span>
            <span class="kind-text">
              <span class="kind-title">{{ k.label }}</span>
              <span class="kind-desc">{{ k.desc }}</span>
            </span>
          </label>
        </div>
      </div>

      <!-- folders -->
      <template v-if="form.kind === 'backup_files'">
        <div class="field" :class="{ 'has-error': !!errors.sources }">
          <span class="field-label">Thư mục cần sao lưu</span>
          <ul v-if="form.sources.length" class="chips">
            <li v-for="p in form.sources" :key="p" class="chip">
              <code>{{ p }}</code>
              <button type="button" class="chip-x" :aria-label="`Bỏ ${p}`" @click="removeSource(p)">
                <AppIcon name="close" :size="12" />
              </button>
            </li>
          </ul>
          <div>
            <BaseButton size="sm" @click="picking = true">
              <template #icon><AppIcon name="plus" :size="14" /></template>
              Chọn thư mục
            </BaseButton>
          </div>
          <p v-if="errors.sources" class="field-error" role="alert">{{ errors.sources }}</p>
        </div>
        <FormField
          v-slot="f"
          label="Loại trừ"
          hint="Mỗi dòng một mẫu. Không có dấu / thì so với tên ở mọi cấp (node_modules, *.log); có dấu / thì so với đường dẫn bên trong thư mục (storage/logs)."
        >
          <textarea
            :id="f.id"
            v-model="exclude"
            class="input is-mono lines"
            rows="4"
            spellcheck="false"
            :aria-describedby="f.describedby"
          />
        </FormField>
      </template>

      <!-- databases -->
      <div v-else class="field">
        <span class="field-label">Database</span>
        <AlertBox v-if="mariaMissing" tone="warn">MariaDB chưa được cài trên VPS này.</AlertBox>
        <p class="field-hint">Không chọn database nào = sao lưu mọi database, kể cả database tạo sau này.</p>
        <div v-if="databases && databases.length" class="checks">
          <label v-for="d in databases" :key="d" class="check">
            <input type="checkbox" :checked="form.databases.includes(d)" @change="toggleDb(d)" />
            <span class="is-mono">{{ d }}</span>
          </label>
        </div>
      </div>

      <section class="block" aria-label="Giữ lại và nơi lưu">
        <h3 class="block-title">Giữ lại và nơi lưu</h3>
        <FormField
          v-slot="f"
          :label="form.kind === 'backup_mariadb' ? 'Số bản giữ lại (mỗi database)' : 'Số bản giữ lại'"
          :error="errors.keep"
          hint="Bản cũ hơn bị xóa ở mọi nơi sau mỗi lần sao lưu thành công."
        >
          <input
            :id="f.id"
            v-model.number="form.keep"
            class="input narrow"
            type="number"
            min="1"
            max="365"
            :aria-invalid="f.invalid || undefined"
            :aria-describedby="f.describedby"
          />
        </FormField>
        <div class="field">
          <span class="field-label">Chép thêm lên</span>
          <p v-if="targets && targets.length === 0" class="field-hint">
            Chưa có nơi lưu trữ ngoài nào.
            <a href="#" @click.prevent="emit('targets')">Thêm một bucket S3 trong thẻ Nơi lưu trữ</a>.
          </p>
          <div v-else-if="targets" class="checks">
            <label v-for="t in targets" :key="t.id" class="check">
              <input
                type="checkbox"
                :checked="form.targets.includes(t.id)"
                :disabled="t.kind !== 's3' && !form.targets.includes(t.id)"
                @change="toggleTarget(t.id)"
              />
              <span>
                {{ t.name }}
                <span class="muted">{{ t.kind === 's3' ? '(S3)' : '(SFTP, không còn hỗ trợ: bỏ chọn)' }}</span>
              </span>
            </label>
          </div>
        </div>
        <label class="check">
          <input v-model="form.keep_local" type="checkbox" :disabled="!hasTargets" />
          <span>
            Giữ một bản trên VPS này
            <span class="muted">{{
              hasTargets ? '(bỏ chọn để tiết kiệm ổ đĩa: bản trên VPS bị xóa sau khi chép xong)' : '(bắt buộc khi không chép đi đâu)'
            }}</span>
          </span>
        </label>
      </section>

      <section class="block" aria-label="Lịch chạy">
        <h3 class="block-title">Lịch chạy</h3>
        <SchedulePicker :schedule="form.schedule" @valid="scheduleOk = $event" />
      </section>

      <div class="foot-row">
        <FormField v-slot="f" label="Thời gian chạy tối đa (giờ)" :error="errors.timeout">
          <input
            :id="f.id"
            v-model.trim="timeoutHours"
            class="input narrow"
            type="text"
            inputmode="numeric"
            placeholder="6"
            :aria-invalid="f.invalid || undefined"
            :aria-describedby="f.describedby"
            @input="errors.timeout = ''"
          />
        </FormField>
        <label class="switch">
          <input v-model="form.enabled" type="checkbox" role="switch" />
          <span class="switch-track" aria-hidden="true"><span class="switch-thumb" /></span>
          <span class="switch-text">
            <span class="switch-label">Bật</span>
            <span class="switch-hint">Tắt thì không chạy theo lịch, vẫn chạy tay được.</span>
          </span>
        </label>
      </div>
    </form>

    <template #footer>
      <BaseButton :disabled="busy" @click="emit('close')">Huỷ</BaseButton>
      <BaseButton type="submit" :form="formId" variant="primary" :loading="busy">
        {{ task ? 'Lưu' : 'Thêm lịch sao lưu' }}
      </BaseButton>
    </template>
  </BaseModal>

  <FilePicker :open="picking" mode="dir" :start="FILE_ROOT" title="Chọn thư mục cần sao lưu" @close="picking = false" @pick="onPick" />
</template>

<style scoped>
.bform {
  display: grid;
  gap: 14px;
  container-type: inline-size;
}
.is-mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.lines {
  display: block;
  line-height: 1.5;
  resize: vertical;
}
.narrow {
  max-width: 140px;
}
.muted {
  color: var(--text-2);
  font-size: var(--fs-xs);
}
.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin: 0 0 6px;
  padding: 0;
  list-style: none;
}
.chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 3px 4px 3px 8px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius);
  background: var(--surface-2);
}
.chip code {
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
.chip-x {
  display: grid;
  place-items: center;
  width: 20px;
  height: 20px;
  border: 0;
  border-radius: var(--radius-sm);
  background: none;
  color: var(--text-2);
  cursor: pointer;
}
.chip-x:hover {
  background: var(--surface-3);
  color: var(--text);
}
.checks {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(180px, 1fr));
  gap: 6px 12px;
}
.check {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  font-size: var(--fs-sm);
  cursor: pointer;
}
.check input {
  margin-top: 3px;
}
.block {
  display: grid;
  gap: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--border);
}
.block-title {
  font-size: var(--fs-md);
  font-weight: 600;
}
.foot-row {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: 14px 24px;
}
.kinds {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}
@container (max-width: 400px) {
  .kinds {
    grid-template-columns: minmax(0, 1fr);
  }
}
.kind {
  position: relative;
  display: flex;
  align-items: flex-start;
  gap: 10px;
  min-width: 0;
  padding: 10px 12px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius);
  background: var(--surface);
  cursor: pointer;
}
.kind:hover {
  border-color: var(--text-3);
}
.kind.is-on {
  border-color: var(--accent);
  background: var(--accent-soft);
  box-shadow: inset 0 0 0 1px var(--accent);
}
.kind input {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  margin: 0;
  opacity: 0;
  cursor: pointer;
}
.kind:has(input:focus-visible) {
  outline: 2px solid var(--focus);
  outline-offset: 2px;
}
.kind-icon {
  flex: none;
  display: grid;
  place-items: center;
  width: 30px;
  height: 30px;
  border-radius: var(--radius);
  background: var(--surface-2);
  color: var(--text-2);
}
.kind.is-on .kind-icon {
  background: var(--surface);
  color: var(--accent);
}
.kind-text {
  display: grid;
  gap: 2px;
  min-width: 0;
}
.kind-title {
  font-weight: 600;
  font-size: var(--fs-sm);
}
.kind.is-on .kind-title {
  color: var(--accent);
}
.kind-desc {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
</style>
