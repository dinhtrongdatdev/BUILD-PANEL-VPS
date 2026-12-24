<script setup lang="ts">
import { computed, nextTick, reactive, ref, shallowRef, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Project, Task, TaskSettings } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import FilePicker from '../files/FilePicker.vue'
import { cleanPath, FILE_ROOT, isInRoot } from '../files/paths'
import SchedulePicker from './SchedulePicker.vue'
import {
  ACTIONS,
  emptyTask,
  KINDS,
  SERVICES,
  SHELL_TIMEOUT_DEFAULT,
  URL_TIMEOUT_DEFAULT,
} from './shared'

// "Thêm tác vụ" / "Sửa tác vụ": what to run, then when. The server checks
// everything again; saving a shell task asks for the 2FA code, and so does
// running or turning on one that runs as root.
const props = defineProps<{ open: boolean; task: Task | null }>()
const emit = defineEmits<{ close: []; saved: [task: Task] }>()

const formId = useId()
const kindName = useId()
const formEl = ref<HTMLFormElement | null>(null)
const form = reactive<TaskSettings>(emptyTask())
const errors = reactive({ name: '', command: '', url: '', target: '', days: '', timeout: '' })
const busy = ref(false)
const error = ref('')
const scheduleOk = ref(true)
/** the timeout as typed: minutes for a shell task, seconds for a URL */
const timeout = ref('')

function clearErrors(): void {
  Object.assign(errors, { name: '', command: '', url: '', target: '', days: '', timeout: '' })
}

watch(
  () => props.open,
  (open) => {
    if (!open) return
    const t = props.task
    const base = emptyTask()
    Object.assign(form, t ? { ...base, ...structuredClone({ ...t }) } : base)
    if (t && t.kind !== 'builtin') {
      form.action = base.action
      form.days = base.days
      form.pattern = base.pattern
    }
    if (!form.method) form.method = 'GET'
    // Saved before tasks had the choice: those run as root.
    if (t && t.kind === 'shell' && !form.run_as) form.run_as = 'root'
    if (form.kind === 'shell') void loadOwners()
    timeout.value = t?.timeout_sec
      ? String(t.kind === 'shell' ? Math.round(t.timeout_sec / 60) : t.timeout_sec)
      : ''
    clearErrors()
    error.value = ''
    busy.value = false
  },
)

watch(
  () => form.kind,
  () => {
    if (props.task?.kind !== form.kind) timeout.value = ''
    if (form.kind === 'shell') void loadOwners()
    if (form.kind === 'builtin' && form.action === 'project_restart') void loadProjects()
  },
)
watch(
  () => form.action,
  (a) => {
    if (a === 'project_restart') void loadProjects()
    if (props.task?.action !== a) form.target = a === 'service_restart' ? 'nginx' : ''
    errors.target = ''
  },
)

// ---- projects for "khởi động lại project" ----
const projects = shallowRef<Project[] | null>(null)
const projectsError = ref('')
async function loadProjects(): Promise<void> {
  if (projects.value) return
  try {
    projects.value = (await api.projects(undefined, 'all')).projects
  } catch (e) {
    if (!isHandled(e)) projectsError.value = errorMessage(e)
  }
}

// ---- who a shell command runs as: root, www-data or a project's account ----
const owners = shallowRef<string[] | null>(null)
const ownersError = ref('')
async function loadOwners(): Promise<void> {
  if (!owners.value) {
    try {
      owners.value = await api.fileOwners()
    } catch (e) {
      if (!isHandled(e)) ownersError.value = errorMessage(e)
      return
    }
  }
  // A new task: not root unless chosen. A project's account if there is
  // one, else the web server's.
  if (!form.run_as) {
    const list = owners.value
    form.run_as = list.find((o) => o.startsWith('app-')) ?? list.find((o) => o !== 'root') ?? 'root'
  }
}
const asRoot = computed(() => form.kind === 'shell' && form.run_as === 'root')
const rootInWebRoot = computed(() => asRoot.value && form.command.includes(FILE_ROOT))

// ---- the folder for "xóa file cũ" ----
const picking = ref(false)
const pickerStart = computed(() => {
  const r = cleanPath(form.target)
  return r && isInRoot(r) ? r : FILE_ROOT
})
function onPick(path: string): void {
  form.target = path
  errors.target = ''
  picking.value = false
}

const timeoutLabel = computed(() =>
  form.kind === 'shell' ? 'Thời gian chạy tối đa (phút)' : 'Chờ phản hồi tối đa (giây)',
)
const timeoutPlaceholder = computed(() =>
  form.kind === 'shell' ? String(SHELL_TIMEOUT_DEFAULT / 60) : String(URL_TIMEOUT_DEFAULT),
)

function validate(): boolean {
  clearErrors()
  if (!form.name.trim()) errors.name = 'Hãy đặt tên cho tác vụ'
  if (form.kind === 'shell' && !form.command.trim()) errors.command = 'Hãy nhập lệnh cần chạy'
  if (form.kind === 'url' && !/^https?:\/\/\S+$/i.test(form.url.trim()))
    errors.url = 'Địa chỉ phải bắt đầu bằng http:// hoặc https://'
  if (form.kind === 'builtin') {
    if (!form.target) errors.target = form.action === 'clean_files' ? 'Hãy chọn thư mục' : 'Hãy chọn một mục'
    if (form.action === 'clean_files' && !(form.days >= 1 && form.days <= 3650)) errors.days = 'Từ 1 đến 3650 ngày'
  }
  form.timeout_sec = 0
  if (form.kind !== 'builtin' && timeout.value.trim()) {
    const n = Number(timeout.value)
    const [lo, hi, mul] = form.kind === 'shell' ? [1, 1440, 60] : [5, 600, 1]
    if (!Number.isInteger(n) || n < lo || n > hi) errors.timeout = `Từ ${lo} đến ${hi}`
    else form.timeout_sec = n * mul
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
    const body: TaskSettings = { ...form, schedule: { ...form.schedule, weekdays: [...form.schedule.weekdays] } }
    const saved = props.task ? await api.updateTask(body) : await api.createTask(body)
    emit('saved', saved)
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
    :title="task ? `Sửa tác vụ ${task.name}` : 'Thêm tác vụ định kỳ'"
    size="md"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="emit('close')"
  >
    <form :id="formId" ref="formEl" class="tform" novalidate @submit.prevent="submit">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>

      <FormField v-slot="f" label="Tên tác vụ" :error="errors.name">
        <input
          :id="f.id"
          v-model="form.name"
          class="input"
          type="text"
          maxlength="64"
          placeholder="Ví dụ: Gửi email hằng ngày"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @input="errors.name = ''"
        />
      </FormField>

      <div class="field">
        <span :id="`${kindName}-label`" class="field-label">Loại tác vụ</span>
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

      <!-- shell -->
      <template v-if="form.kind === 'shell'">
        <FormField
          v-slot="f"
          label="Lệnh"
          :error="errors.command"
          hint="Chạy bằng bash, thư mục làm việc /www/wwwroot. Kết quả in ra (tối đa 64 KB cuối) được lưu trong lịch sử chạy."
        >
          <textarea
            :id="f.id"
            v-model="form.command"
            class="input is-mono lines"
            rows="6"
            placeholder="cd /www/wwwroot/shop && php artisan schedule:run"
            autocomplete="off"
            autocapitalize="none"
            spellcheck="false"
            :aria-invalid="f.invalid || undefined"
            :aria-describedby="f.describedby"
            @input="errors.command = ''"
          />
        </FormField>
        <FormField
          v-slot="f"
          label="Chạy bằng user"
          :error="ownersError"
          hint="Nên chọn user của project mà lệnh làm việc trên đó: lệnh chỉ có quyền của user ấy."
        >
          <select :id="f.id" v-model="form.run_as" class="input" :aria-describedby="f.describedby">
            <option v-if="!owners" :value="form.run_as" disabled>{{ form.run_as || 'Đang tải…' }}</option>
            <option v-if="owners && form.run_as && !owners.includes(form.run_as)" :value="form.run_as">
              {{ form.run_as }} (không còn)
            </option>
            <option v-for="o in owners ?? []" :key="o" :value="o">
              {{ o === 'root' ? 'root (toàn quyền trên VPS)' : o }}
            </option>
          </select>
        </FormField>
        <AlertBox v-if="asRoot" tone="danger">
          Lệnh chạy bằng root có toàn quyền trên VPS. Panel hỏi lại mã 2FA khi lưu, khi bấm chạy ngay và khi bật lại tác
          vụ.
          <template v-if="rootInWebRoot">
            Lệnh này gọi tới file trong {{ FILE_ROOT }}: user của project và trình quản lý file sửa được các file đó, nên
            ai sửa được chúng là chạy được lệnh bằng root. Hãy chọn user của project.
          </template>
        </AlertBox>
        <AlertBox v-else tone="warn">
          Khi lưu, panel sẽ hỏi lại mã 2FA; mọi thay đổi được ghi vào Nhật ký thao tác. Lệnh không dùng được sudo.
        </AlertBox>
      </template>

      <!-- url -->
      <div v-else-if="form.kind === 'url'" class="url-row">
        <FormField v-slot="f" label="Phương thức">
          <select :id="f.id" v-model="form.method" class="input">
            <option value="GET">GET</option>
            <option value="POST">POST</option>
          </select>
        </FormField>
        <FormField v-slot="f" label="Địa chỉ" :error="errors.url">
          <input
            :id="f.id"
            v-model.trim="form.url"
            class="input is-mono"
            type="url"
            placeholder="https://example.com/cron.php?key=…"
            autocomplete="off"
            autocapitalize="none"
            spellcheck="false"
            :aria-invalid="f.invalid || undefined"
            :aria-describedby="f.describedby"
            @input="errors.url = ''"
          />
        </FormField>
      </div>

      <!-- builtin -->
      <template v-else>
        <FormField v-slot="f" label="Việc cần làm">
          <select :id="f.id" v-model="form.action" class="input">
            <option v-for="a in ACTIONS" :key="a.value" :value="a.value">{{ a.label }}</option>
          </select>
        </FormField>

        <FormField v-if="form.action === 'project_restart'" v-slot="f" label="Project" :error="errors.target || projectsError">
          <select
            :id="f.id"
            v-model="form.target"
            class="input"
            :aria-invalid="f.invalid || undefined"
            :aria-describedby="f.describedby"
            @change="errors.target = ''"
          >
            <option value="" disabled>{{ projects ? 'Chọn project' : 'Đang tải…' }}</option>
            <option v-if="form.target && projects && !projects.some((p) => p.name === form.target)" :value="form.target">
              {{ form.target }} (không còn)
            </option>
            <option v-for="p in projects ?? []" :key="p.name" :value="p.name">
              {{ p.name }} ({{ p.runtime === 'python' ? 'Python' : p.runtime === 'node' ? 'Node.js' : 'Go' }})
            </option>
          </select>
        </FormField>

        <FormField v-else-if="form.action === 'service_restart'" v-slot="f" label="Dịch vụ">
          <select :id="f.id" v-model="form.target" class="input">
            <option v-for="s in SERVICES" :key="s.value" :value="s.value">{{ s.label }}</option>
          </select>
        </FormField>

        <template v-else>
          <FormField
            v-slot="f"
            label="Thư mục"
            :error="errors.target"
            hint="Xóa hẳn (không vào thùng rác) các file cũ ở mọi cấp bên trong. Thư mục con và liên kết được giữ nguyên."
          >
            <div class="pick">
              <input
                :id="f.id"
                v-model.trim="form.target"
                class="input is-mono"
                type="text"
                :placeholder="`${FILE_ROOT}/shop/storage/logs`"
                autocomplete="off"
                spellcheck="false"
                :aria-invalid="f.invalid || undefined"
                :aria-describedby="f.describedby"
                @input="errors.target = ''"
              />
              <BaseButton aria-label="Chọn thư mục" @click="picking = true">Chọn…</BaseButton>
            </div>
          </FormField>
          <div class="url-row">
            <FormField v-slot="f" label="Cũ hơn (ngày)" :error="errors.days">
              <input
                :id="f.id"
                v-model.number="form.days"
                class="input"
                type="number"
                min="1"
                max="3650"
                :aria-invalid="f.invalid || undefined"
                :aria-describedby="f.describedby"
              />
            </FormField>
            <FormField
              v-slot="f"
              label="Tên file khớp"
              hint="Nhiều mẫu cách nhau bằng dấu phẩy, ví dụ *.log, *.tmp, *.gz; để trống = mọi file"
            >
              <input
                :id="f.id"
                v-model.trim="form.pattern"
                class="input is-mono"
                type="text"
                placeholder="*.log, *.tmp"
                :aria-describedby="f.describedby"
              />
            </FormField>
          </div>
        </template>
      </template>

      <section class="block" aria-label="Lịch chạy">
        <h3 class="block-title">Lịch chạy</h3>
        <SchedulePicker :schedule="form.schedule" @valid="scheduleOk = $event" />
      </section>

      <div class="foot-row">
        <FormField v-if="form.kind !== 'builtin'" v-slot="f" :label="timeoutLabel" :error="errors.timeout">
          <input
            :id="f.id"
            v-model.trim="timeout"
            class="input narrow"
            type="text"
            inputmode="numeric"
            :placeholder="timeoutPlaceholder"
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
            <span class="switch-hint">Tắt thì tác vụ không chạy theo lịch, vẫn chạy tay được.</span>
          </span>
        </label>
      </div>
    </form>

    <template #footer>
      <BaseButton :disabled="busy" @click="emit('close')">Hủy</BaseButton>
      <BaseButton type="submit" :form="formId" variant="primary" :loading="busy">
        {{ task ? 'Lưu' : 'Thêm tác vụ' }}
      </BaseButton>
    </template>
  </BaseModal>

  <FilePicker
    :open="picking"
    mode="dir"
    :start="pickerStart"
    title="Chọn thư mục cần dọn"
    @close="picking = false"
    @pick="onPick"
  />
</template>

<style scoped>
.tform {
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
  min-height: 110px;
  line-height: 1.5;
  resize: vertical;
}
.url-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 2.4fr);
  gap: 12px;
  align-items: start;
}
.pick {
  display: flex;
  gap: 6px;
}
.pick .input {
  flex: 1;
  min-width: 0;
}
.narrow {
  max-width: 140px;
}
.block {
  display: grid;
  gap: 10px;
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

/* the kind: radio options drawn as cards (as in "Thêm website") */
.kinds {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;
}
@container (max-width: 440px) {
  .kinds,
  .url-row {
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
