<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import FormField from '../../components/ui/FormField.vue'
import FilePicker from '../files/FilePicker.vue'
import { PROJECT_NAME_MAX, slugify } from '../../utils/names'
import { cleanPath, FILE_ROOT, isInRoot, parentDir } from '../files/paths'
import { newEnvRow, SANDBOX_LEVELS, type ProjectForm, type ProjectFormErrors } from './form'

// The fields of a project's settings, shared by the create dialog and the
// "Cấu hình" card. The parent owns `form` (a reactive object edited in place)
// and `errors` (filled by validateForm), and wraps this in its own <form>.
const props = defineProps<{
  form: ProjectForm
  errors: ProjectFormErrors
  /** CPU cores of the VPS, 0 when not known yet */
  cores: number
  /** the name cannot change once the project exists */
  nameLocked?: boolean
}>()

// ---- program and working directory, picked with the file browser ----

/** which field the file browser is open for */
const picking = ref<'' | 'exec' | 'dir'>('')

/** the directory the program is in, when the typed path is usable */
const execDir = computed(() => {
  const exec = cleanPath(props.form.exec)
  return exec && isInRoot(exec) && exec !== FILE_ROOT ? parentDir(exec) : ''
})

const pickerStart = computed(() => (picking.value === 'dir' && cleanPath(props.form.dir)) || execDir.value)

function onPick(path: string): void {
  // a picked path is a valid one: an earlier complaint about the field no longer applies
  if (picking.value === 'exec') {
    props.form.exec = path
    props.errors.exec = ''
  } else if (picking.value === 'dir') {
    props.form.dir = path
    props.errors.dir = ''
  }
  picking.value = ''
}

const envLabelId = useId()
const envHintId = useId()
const envList = ref<HTMLElement | null>(null)

const sandboxHint = computed(() => SANDBOX_LEVELS.find((l) => l.value === props.form.sandbox)?.hint)

const cpuHint = computed(() => {
  const base = '0 = không giới hạn; 100 = một nhân.'
  return props.cores > 0 ? `${base} VPS này có ${props.cores} nhân (dùng hết là ${props.cores * 100}%).` : base
})

async function addEnv(): Promise<void> {
  props.form.env.push(newEnvRow())
  await nextTick()
  envList.value?.querySelector<HTMLElement>('.env-row:last-child input')?.focus()
}

async function removeEnv(index: number): Promise<void> {
  props.form.env.splice(index, 1)
  await nextTick()
  // keep the keyboard where it was: the row that moved up, else the add button
  const rows = envList.value?.querySelectorAll<HTMLElement>('.env-row .env-remove')
  const next = rows?.[Math.min(index, (rows?.length ?? 0) - 1)]
  ;(next ?? envList.value?.querySelector<HTMLElement>('.env-add'))?.focus()
}

// The name becomes the Linux user app-<name>: accents, spaces and other
// characters are turned into a-z, 0-9 and "-" as it is typed.
watch(
  () => props.form.name,
  (n) => {
    if (props.nameLocked) return
    const s = slugify(n, { max: PROJECT_NAME_MAX })
    if (s !== n) props.form.name = s
  },
)
</script>

<template>
  <div class="pform">
    <ul class="pform-note">
      <li>
        Đưa file của ứng dụng vào <code>{{ FILE_ROOT }}/&lt;tên&gt;</code> bằng trang
        <RouterLink :to="{ name: 'files' }">File</RouterLink> trước, rồi chọn file chạy ở đây.
      </li>
      <li>
        Panel chạy chương trình bằng user riêng <code>app-{{ form.name || '&lt;tên&gt;' }}</code>; user này sở hữu thư
        mục chạy và được ghi vào mọi chỗ trong đó.
      </li>
      <li>Ứng dụng phải lắng nghe trên <code>127.0.0.1:$PORT</code>.</li>
    </ul>

    <div class="pform-row">
      <FormField
        v-slot="f"
        label="Tên project"
        :error="errors.name"
        :hint="
          nameLocked
            ? 'Tên không đổi được sau khi tạo.'
            : '3–28 ký tự a–z, 0–9, dấu gạch ngang; dấu và ký tự khác được tự đổi. Không đổi được sau khi tạo.'
        "
      >
        <input
          :id="f.id"
          v-model.trim="form.name"
          class="input is-mono"
          type="text"
          name="project-name"
          placeholder="shop-api"
          maxlength="28"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          :disabled="nameLocked"
          @blur="form.name = slugify(form.name, { max: PROJECT_NAME_MAX, final: true })"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
        />
      </FormField>
      <FormField
        v-slot="f"
        label="Port"
        :error="errors.port"
        hint="Panel đặt biến PORT bằng giá trị này. Ứng dụng phải lắng nghe trên 127.0.0.1:$PORT."
      >
        <input
          :id="f.id"
          v-model="form.port"
          class="input is-mono"
          type="text"
          inputmode="numeric"
          autocomplete="off"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
        />
      </FormField>
    </div>

    <FormField
      v-slot="f"
      label="File chạy"
      :error="errors.exec"
      :hint="`Đường dẫn tuyệt đối của chương trình, trong ${FILE_ROOT}. Ví dụ ${FILE_ROOT}/myapp/server.`"
    >
      <div class="pick">
        <input
          :id="f.id"
          v-model="form.exec"
          class="input is-mono"
          type="text"
          :placeholder="`${FILE_ROOT}/myapp/server`"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @input="errors.exec = ''"
        />
        <BaseButton aria-label="Chọn file chạy" @click="picking = 'exec'">Chọn…</BaseButton>
      </div>
    </FormField>

    <FormField
      v-slot="f"
      label="Thư mục chạy"
      :error="errors.dir"
      hint="Không bắt buộc. Để trống thì dùng thư mục chứa file chạy. Đây là thư mục làm việc và là thư mục ứng dụng được ghi."
    >
      <div class="pick">
        <input
          :id="f.id"
          v-model="form.dir"
          class="input is-mono"
          type="text"
          :placeholder="execDir || 'thư mục chứa file chạy'"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @input="errors.dir = ''"
        />
        <BaseButton aria-label="Chọn thư mục chạy" @click="picking = 'dir'">Chọn…</BaseButton>
      </div>
    </FormField>

    <FormField v-slot="f" label="Đối số dòng lệnh" hint="Mỗi dòng là một đối số, không cần dấu nháy. Để trống nếu không cần.">
      <textarea
        :id="f.id"
        v-model="form.args"
        class="input is-mono pform-lines pform-args"
        rows="3"
        placeholder="--config&#10;/etc/shop/config.yaml"
        autocomplete="off"
        autocapitalize="none"
        spellcheck="false"
        :aria-describedby="f.describedby"
      />
    </FormField>

    <div ref="envList" class="field" role="group" :aria-labelledby="envLabelId" :aria-describedby="envHintId">
      <span :id="envLabelId" class="field-label">Biến môi trường</span>
      <ul v-if="form.env.length" class="env">
        <li v-for="(row, i) in form.env" :key="row.id" class="env-row">
          <input
            v-model="row.key"
            class="input is-mono"
            type="text"
            placeholder="TEN_BIEN"
            autocomplete="off"
            autocapitalize="characters"
            spellcheck="false"
            :aria-label="`Tên biến ${i + 1}`"
            :aria-invalid="errors.env[row.id] ? true : undefined"
            :aria-describedby="errors.env[row.id] ? `${envLabelId}-e${row.id}` : undefined"
          />
          <input
            v-model="row.value"
            class="input is-mono"
            type="text"
            placeholder="giá trị"
            autocomplete="off"
            autocapitalize="none"
            spellcheck="false"
            :aria-label="`Giá trị biến ${i + 1}`"
          />
          <button
            type="button"
            class="icon-btn env-remove"
            :aria-label="`Xoá biến ${row.key || i + 1}`"
            title="Xoá biến này"
            @click="removeEnv(i)"
          >
            <AppIcon name="trash" />
          </button>
          <p v-if="errors.env[row.id]" :id="`${envLabelId}-e${row.id}`" class="field-error env-error" role="alert">
            <AppIcon name="alert" :size="14" />
            <span>{{ errors.env[row.id] }}</span>
          </p>
        </li>
      </ul>
      <div>
        <BaseButton class="env-add" size="sm" @click="addEnv">
          <template #icon><AppIcon name="plus" :size="14" /></template>
          Thêm biến
        </BaseButton>
      </div>
      <p :id="envHintId" class="field-hint">PORT và GOMEMLIMIT do panel tự đặt, không khai báo ở đây.</p>
    </div>

    <FormField v-slot="f" label="Mức sandbox" :error="errors.sandbox" :hint="sandboxHint">
      <select
        :id="f.id"
        v-model="form.sandbox"
        class="input"
        :aria-invalid="f.invalid || undefined"
        :aria-describedby="f.describedby"
      >
        <option v-for="l in SANDBOX_LEVELS" :key="l.value" :value="l.value">{{ l.label }}</option>
      </select>
    </FormField>

    <div class="pform-row">
      <FormField v-slot="f" label="Giới hạn RAM (MB)" :error="errors.memory" hint="0 = không giới hạn.">
        <input
          :id="f.id"
          v-model="form.memory"
          class="input is-mono"
          type="text"
          inputmode="numeric"
          autocomplete="off"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
        />
      </FormField>
      <FormField v-slot="f" label="CPU quota (%)" :error="errors.cpu" :hint="cpuHint">
        <input
          :id="f.id"
          v-model="form.cpu"
          class="input is-mono"
          type="text"
          inputmode="numeric"
          autocomplete="off"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
        />
      </FormField>
    </div>

    <div class="field">
      <label class="check">
        <input v-model="form.allowJit" type="checkbox" :aria-describedby="`${envLabelId}-jit`" />
        <span>Cho phép JIT</span>
      </label>
      <p :id="`${envLabelId}-jit`" class="field-hint">
        Chỉ bật khi binary có nhúng JIT: bỏ quy tắc “bộ nhớ không được vừa ghi vừa thực thi”.
      </p>
    </div>

    <FilePicker
      :open="picking !== ''"
      :mode="picking === 'dir' ? 'dir' : 'file'"
      :start="pickerStart"
      :title="picking === 'dir' ? 'Chọn thư mục chạy' : 'Chọn file chạy'"
      @close="picking = ''"
      @pick="onPick"
    />
  </div>
</template>

<style scoped>
/* its own container, so the two-column rows fold the same way in a card and in a dialog */
.pform {
  display: grid;
  gap: 14px;
  container-type: inline-size;
}
.pform-row {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px 12px;
  align-items: start;
}
.is-mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
/* textareas that take one value per line */
.pform-lines {
  display: block;
  min-height: 56px;
  line-height: 1.5;
  resize: vertical;
}
.pform-args {
  min-height: 72px;
}
.pform-note {
  display: grid;
  gap: 3px;
  margin: 0;
  padding: 10px 12px 10px 28px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--surface-2);
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.pform-note code {
  font-size: var(--fs-xs);
  color: var(--text);
  overflow-wrap: anywhere;
}
.pick {
  display: flex;
  gap: 6px;
}
.pick .input {
  flex: 1;
  min-width: 0;
}
.env {
  display: grid;
  gap: 8px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.env-row {
  display: grid;
  grid-template-columns: minmax(0, 2fr) minmax(0, 3fr) auto;
  gap: 6px;
  align-items: center;
}
.env-error {
  grid-column: 1 / -1;
}
.env-remove {
  width: 36px;
  height: 36px;
}
.env-remove:hover {
  color: var(--danger);
}

@container (max-width: 420px) {
  .pform-row {
    grid-template-columns: minmax(0, 1fr);
  }
  .env-row {
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .env-row > .input:first-child {
    grid-column: 1 / -1;
  }
}
</style>
