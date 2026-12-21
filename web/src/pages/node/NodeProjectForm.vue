<script setup lang="ts">
import { computed, reactive, ref, useId, watch } from 'vue'
import type { EnvVar, NodeStart, ProjectSettings } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import FormField from '../../components/ui/FormField.vue'
import FilePicker from '../files/FilePicker.vue'
import { PROJECT_NAME_MAX, projectNameError, slugify } from '../../utils/names'
import { START_OPTIONS, WRITABLE_SUGGESTIONS } from './shared'

// The settings of a Node.js project, for creating one (`create`) or editing
// it. The parent sends them and shows what the server says; the server
// checks everything again.
const props = defineProps<{
  initial: ProjectSettings
  create?: boolean
  /** installed Node.js versions, newest first */
  nodes: string[]
  /** the scripts of its package.json, offered for "Script" */
  scripts?: string[]
  root: string
  cores: number
  busy?: boolean
  submitLabel: string
}>()
const emit = defineEmits<{ submit: [settings: ProjectSettings]; cancel: [] }>()

const f = reactive({
  name: props.initial.name,
  node: props.initial.node || props.nodes[0] || '',
  // the folder below the root ("blog"): the root itself is shown before the box
  dir: relDir(props.initial.dir),
  start: (props.initial.start || 'script') as NodeStart,
  app: props.initial.app || 'start',
  command: props.initial.start === 'command' ? props.initial.args.join(' ') : 'server.js',
  extra: props.initial.start !== 'command' ? props.initial.args.join(' ') : '',
  port: props.initial.port,
  writable: (props.initial.writable ?? ['data']).join(', '),
  env: props.initial.env.map((e) => ({ ...e })) as EnvVar[],
  memory: props.initial.memory_max_mb,
  cpu: props.initial.cpu_quota_pct,
  sandbox: props.initial.sandbox || 'strict',
  noBuild: !!props.initial.no_build,
})
const errors = reactive<Record<string, string>>({})
const dirTouched = ref(!props.create || !!props.initial.dir)
const ids = { start: useId(), adv: useId(), scripts: useId() }

// The name becomes the Linux user app-<name>: accents, spaces and other
// characters are turned into a-z, 0-9 and "-" as it is typed.
watch(
  () => f.name,
  (n) => {
    if (!props.create) return
    const s = slugify(n, { max: PROJECT_NAME_MAX })
    if (s !== n) f.name = s
  },
)

// The folder follows the name until it is edited.
watch(
  () => f.name,
  (n) => {
    if (!dirTouched.value) f.dir = n
  },
  { immediate: true },
)

// "Chọn…": an existing folder, or one made in the picker.
const picking = ref(false)
const pickerStart = computed(() => (f.dir ? `${props.root}/${f.dir}` : props.root))
function onPick(p: string): void {
  picking.value = false
  const rel = relDir(p)
  if (!rel) {
    errors.dir = `Chọn hoặc tạo một thư mục bên trong ${props.root}, không phải chính nó.`
    return
  }
  f.dir = rel
  dirTouched.value = true
  delete errors.dir
}

/** The part of a path below the root; a full path pasted in is cut down to it. */
function relDir(d: string): string {
  let r = (d ?? '').trim()
  if (r === props.root || r.startsWith(props.root + '/')) r = r.slice(props.root.length)
  return r.replace(/^\/+|\/+$/g, '').replace(/\/{2,}/g, '/')
}

const startHint = computed(() => START_OPTIONS.find((o) => o.value === f.start)?.hint ?? '')
const writableList = computed(() =>
  f.writable
    .split(/[\s,]+/)
    .map((w) => w.replace(/^\/+|\/+$/g, ''))
    .filter(Boolean),
)

function toggleWritable(w: string): void {
  const l = writableList.value
  f.writable = (l.includes(w) ? l.filter((x) => x !== w) : [...l, w]).join(', ')
}

const words = (s: string): string[] => s.split(/\s+/).filter(Boolean)

function validate(): boolean {
  for (const k of Object.keys(errors)) delete errors[k]
  if (props.create) {
    f.name = slugify(f.name, { max: PROJECT_NAME_MAX, final: true })
    const e = projectNameError(f.name)
    if (e) errors.name = e
  }
  if (!f.node) errors.node = 'Hãy cài một bản Node.js trước.'
  f.dir = relDir(f.dir)
  const segs = f.dir.split('/')
  if (!f.dir) errors.dir = 'Nhập tên thư mục, ví dụ shop.'
  else if (segs.some((x) => x === '.' || x === '..' || !/^[A-Za-z0-9._-]+$/.test(x)))
    errors.dir = 'Tên thư mục chỉ gồm chữ không dấu, số, dấu chấm, gạch ngang, gạch dưới (thư mục con ngăn bằng /).'
  if (f.start !== 'command' && !/^\w[\w:.-]*$/.test(f.app.trim()))
    errors.app = 'Tên một script trong "scripts" của package.json, ví dụ start.'
  if (f.start === 'command' && !words(f.command).length) errors.command = 'Nhập file chạy, ví dụ server.js.'
  if (!Number.isInteger(Number(f.port)) || Number(f.port) < 1024 || Number(f.port) > 65535) errors.port = 'Port từ 1024 đến 65535.'
  for (const e of f.env) {
    if (e.key && !/^[A-Z_][A-Z0-9_]*$/.test(e.key)) errors.env = `Tên biến ${e.key} chỉ gồm chữ in hoa, số, gạch dưới.`
  }
  return Object.keys(errors).length === 0
}

function submit(): void {
  if (!validate()) return
  // Only the settings: the server refuses any other field (a project's
  // status, user, job… arrive with it when it is edited).
  emit('submit', {
    name: f.name,
    runtime: 'node',
    node: f.node,
    exec: '',
    dir: `${props.root}/${f.dir}`,
    start: f.start,
    app: f.start === 'command' ? '' : f.app.trim(),
    args: f.start === 'command' ? words(f.command) : words(f.extra),
    port: Number(f.port),
    writable: writableList.value,
    env: f.env.filter((e) => e.key.trim()).map((e) => ({ key: e.key.trim(), value: e.value })),
    memory_max_mb: Number(f.memory) || 0,
    cpu_quota_pct: Number(f.cpu) || 0,
    sandbox: f.sandbox,
    allow_jit: true,
    no_build: f.noBuild,
  })
}

defineExpose({ submit })
</script>

<template>
  <form class="nodeform" novalidate @submit.prevent="submit">
    <AlertBox v-if="!nodes.length" tone="warn">
      Chưa cài Node.js nào cho project.
      <RouterLink :to="{ name: 'app-node' }">Cài Node.js trong Ứng dụng → Node.js</RouterLink>
      rồi quay lại đây.
    </AlertBox>

    <div class="grid2">
      <FormField v-if="create" v-slot="{ id, describedby, invalid }" label="Tên project" :error="errors.name"
        hint="Thành user chạy app (app-tên): a–z, 0–9 và dấu gạch ngang; dấu và ký tự khác được tự đổi.">
        <input :id="id" v-model.trim="f.name" class="input" autocomplete="off" spellcheck="false"
          :aria-describedby="describedby" :aria-invalid="invalid" placeholder="shop" :maxlength="PROJECT_NAME_MAX * 2"
          @blur="f.name = slugify(f.name, { max: PROJECT_NAME_MAX, final: true })" />
      </FormField>
      <FormField v-slot="{ id, describedby, invalid }" label="Phiên bản Node.js" :error="errors.node"
        hint="Cùng phiên bản lớn với máy dùng để build.">
        <select :id="id" v-model="f.node" class="input" :aria-describedby="describedby" :aria-invalid="invalid">
          <option v-for="v in nodes" :key="v" :value="v">Node.js {{ v }}</option>
          <option v-if="f.node && !nodes.includes(f.node)" :value="f.node">Node.js {{ f.node }} (chưa cài)</option>
        </select>
      </FormField>
    </div>

    <FormField v-slot="{ id, describedby, invalid }" label="Thư mục code" :error="errors.dir"
      :hint="create
        ? 'Gõ tên thư mục (mặc định theo tên project), hoặc bấm Chọn… để lấy thư mục có sẵn hay tạo thư mục mới. Chưa có thì panel tự tạo. Sau khi tạo, trang project dẫn từng bước: tải code đã build vào thư mục → cài thư viện → khởi động. Đã có code sẵn trong thư mục thì panel cài thư viện ngay.'
        : 'Code đã build của project, có package.json ở ngay trong thư mục này.'">
      <div class="path-input" :class="{ invalid }">
        <span class="path-root" aria-hidden="true">{{ root }}/</span>
        <input :id="id" v-model.trim="f.dir" class="input mono" spellcheck="false" autocomplete="off"
          :aria-describedby="describedby" :aria-invalid="invalid" :aria-label="`Thư mục code, bên trong ${root}`"
          :placeholder="f.name || 'shop'" @input="dirTouched = true" @blur="f.dir = relDir(f.dir)" />
        <BaseButton class="path-pick" aria-label="Chọn thư mục code" @click="picking = true">Chọn…</BaseButton>
      </div>
    </FormField>
    <FilePicker :open="picking" mode="dir" :start="pickerStart" title="Chọn thư mục code" @close="picking = false"
      @pick="onPick" />

    <fieldset class="field">
      <legend :id="ids.start" class="field-label">Cách chạy</legend>
      <div class="seg" role="radiogroup" :aria-labelledby="ids.start">
        <button v-for="o in START_OPTIONS" :key="o.value" type="button" class="seg-btn" role="radio"
          :aria-checked="f.start === o.value" :aria-pressed="f.start === o.value" @click="f.start = o.value">
          {{ o.label }}
        </button>
      </div>
      <p class="field-hint">{{ startHint }}</p>
    </fieldset>

    <div class="grid2">
      <FormField v-if="f.start !== 'command'" v-slot="{ id, describedby, invalid }" label="Tên script"
        :error="errors.app">
        <input :id="id" v-model.trim="f.app" class="input mono" spellcheck="false" :aria-describedby="describedby"
          :aria-invalid="invalid" placeholder="start" :list="ids.scripts" />
        <datalist :id="ids.scripts"><option v-for="x in scripts ?? []" :key="x" :value="x" /></datalist>
      </FormField>
      <FormField v-else v-slot="{ id, describedby, invalid }" label="File chạy và tham số (sau node)" :error="errors.command">
        <input :id="id" v-model="f.command" class="input mono" spellcheck="false" :aria-describedby="describedby"
          :aria-invalid="invalid" placeholder="server.js" />
      </FormField>
      <FormField v-slot="{ id, describedby, invalid }" label="Port" :error="errors.port"
        hint="App phải đọc port từ biến môi trường PORT (Next.js, NestJS… thường có sẵn).">
        <input :id="id" v-model.number="f.port" class="input" type="number" min="1024" max="65535"
          :aria-describedby="describedby" :aria-invalid="invalid" />
      </FormField>
    </div>

    <FormField v-if="f.start !== 'command'" v-slot="{ id, describedby }" label="Tham số thêm (tùy chọn)"
      hint="Thêm vào sau script, ví dụ --port 3000.">
      <input :id="id" v-model="f.extra" class="input mono" spellcheck="false" :aria-describedby="describedby" />
    </FormField>

    <FormField v-slot="{ id, describedby }" label="Thư mục app được ghi"
      hint="Khi chạy, code và node_modules chỉ đọc: app bị hack cũng không sửa được code. Chỉ các thư mục này (bên trong thư mục code) được ghi; cách nhau bằng dấu phẩy.">
      <input :id="id" v-model="f.writable" class="input mono" spellcheck="false" :aria-describedby="describedby" />
    </FormField>
    <div class="chips" aria-label="Thêm nhanh thư mục được ghi">
      <button v-for="w in WRITABLE_SUGGESTIONS" :key="w" type="button" class="chip"
        :aria-pressed="writableList.includes(w)" @click="toggleWritable(w)">
        {{ w }}
      </button>
    </div>

    <fieldset class="field">
      <legend class="field-label">Biến môi trường</legend>
      <p class="field-hint">
        API key, mật khẩu database… Lưu riêng ở panel (file chỉ root đọc được), không cần file .env trong thư mục code.
        PORT do panel tự đặt; NODE_ENV mặc định là production.
      </p>
      <div v-for="(e, i) in f.env" :key="i" class="env-row">
        <input v-model.trim="e.key" class="input mono" placeholder="TÊN_BIẾN" spellcheck="false"
          :aria-label="`Tên biến ${i + 1}`" />
        <input v-model="e.value" class="input mono" placeholder="giá trị" spellcheck="false" autocomplete="off"
          :aria-label="`Giá trị biến ${i + 1}`" />
        <BaseButton size="sm" variant="ghost" :aria-label="`Xóa biến ${e.key || i + 1}`" @click="f.env.splice(i, 1)">
          <template #icon><AppIcon name="trash" :size="14" /></template>
        </BaseButton>
      </div>
      <p v-if="errors.env" class="field-error" role="alert">{{ errors.env }}</p>
      <BaseButton size="sm" @click="f.env.push({ key: '', value: '' })">
        <template #icon><AppIcon name="plus" :size="14" /></template>
        Thêm biến
      </BaseButton>
    </fieldset>

    <details class="adv">
      <summary :id="ids.adv">Nâng cao: giới hạn tài nguyên, sandbox, cách cài thư viện</summary>
      <div class="grid2">
        <FormField v-slot="{ id, describedby }" label="Giới hạn RAM (MB)" hint="0 = không giới hạn. Panel tự đặt giới hạn heap của Node.js theo số này.">
          <input :id="id" v-model.number="f.memory" class="input" type="number" min="0" :aria-describedby="describedby" />
        </FormField>
        <FormField v-slot="{ id, describedby }" label="Giới hạn CPU (%)" :hint="`100 = một lõi, tối đa ${cores * 100}; 0 = không giới hạn.`">
          <input :id="id" v-model.number="f.cpu" class="input" type="number" min="0" :aria-describedby="describedby" />
        </FormField>
      </div>
      <FormField v-slot="{ id, describedby }" label="Sandbox"
        hint="Nghiêm ngặt: chặn mọi thứ app không cần (khuyên dùng). Chuẩn/Tương thích cho thư viện cần quyền hệ thống đặc biệt.">
        <select :id="id" v-model="f.sandbox" class="input" :aria-describedby="describedby">
          <option value="strict">Nghiêm ngặt</option>
          <option value="standard">Chuẩn</option>
          <option value="compat">Tương thích</option>
        </select>
      </FormField>
      <label class="check">
        <input v-model="f.noBuild" type="checkbox" />
        <span>
          Không chạy script cài đặt của thư viện (--ignore-scripts)
          <span class="check-hint">An toàn hơn, nhưng gói cần tải hoặc biên dịch phần gốc (như better-sqlite3) sẽ không chạy được. Bật nếu cài báo lỗi ở script “prepare” (husky…).</span>
        </span>
      </label>
    </details>

    <div class="foot">
      <BaseButton v-if="create" :disabled="busy" @click="emit('cancel')">Hủy</BaseButton>
      <BaseButton type="submit" variant="primary" :loading="busy" :disabled="!nodes.length && create">
        {{ submitLabel }}
      </BaseButton>
    </div>
  </form>
</template>

<style scoped>
.nodeform {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.grid2 {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 240px), 1fr));
  gap: 14px;
}
.mono {
  font-family: var(--font-mono);
}
/* the root is fixed: only the folder below it is typed */
.path-input {
  display: flex;
  align-items: stretch;
}
.path-root {
  display: inline-flex;
  align-items: center;
  padding: 0 10px;
  border: 1px solid var(--border-strong);
  border-right: 0;
  border-radius: var(--radius) 0 0 var(--radius);
  background: var(--surface-2);
  color: var(--text-2);
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  white-space: nowrap;
}
.path-pick {
  flex: none;
  margin-left: 8px;
}
.path-input.invalid .path-root {
  border-color: var(--danger);
}
.path-input .input {
  flex: 1;
  min-width: 0;
  border-top-left-radius: 0;
  border-bottom-left-radius: 0;
}
fieldset.field {
  border: 0;
  margin: 0;
  padding: 0;
  min-width: 0;
}
.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: -6px;
}
.chip {
  padding: 2px 10px;
  border: 1px solid var(--border-strong);
  border-radius: 999px;
  background: var(--surface);
  color: var(--text-2);
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  cursor: pointer;
}
.chip[aria-pressed='true'] {
  border-color: var(--accent);
  background: var(--accent-soft);
  color: var(--accent);
}
.env-row {
  display: grid;
  grid-template-columns: minmax(0, 2fr) minmax(0, 3fr) auto;
  gap: 6px;
  margin-bottom: 6px;
}
.adv {
  border: 1px solid var(--border);
  border-radius: var(--radius);
  padding: 10px 12px;
}
.adv > summary {
  cursor: pointer;
  font-weight: 600;
  font-size: var(--fs-sm);
}
.adv[open] > summary {
  margin-bottom: 12px;
}
.adv > * + * {
  margin-top: 12px;
}
.check {
  display: flex;
  gap: 8px;
  align-items: flex-start;
  font-size: var(--fs-sm);
}
.check input {
  margin-top: 3px;
}
.check-hint {
  display: block;
  color: var(--text-2);
  font-size: var(--fs-xs);
}
.foot {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>
