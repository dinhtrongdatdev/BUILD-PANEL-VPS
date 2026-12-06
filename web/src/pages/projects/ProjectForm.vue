<script setup lang="ts">
import { computed, nextTick, ref, useId } from 'vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import FormField from '../../components/ui/FormField.vue'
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
</script>

<template>
  <div class="pform">
    <div class="pform-row">
      <FormField
        v-slot="f"
        label="Tên project"
        :error="errors.name"
        :hint="
          nameLocked
            ? 'Tên không đổi được sau khi tạo.'
            : '3–28 ký tự: chữ thường, chữ số, dấu gạch ngang. Không đổi được sau khi tạo.'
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

    <!-- what a deployed archive needs to know: where its executable is, and which directories stay writable -->
    <fieldset class="pform-group">
      <legend class="pform-legend">Gói triển khai và thư mục dữ liệu</legend>
      <FormField
        v-slot="f"
        label="File thực thi trong gói"
        :error="errors.exec"
        hint="Chỉ cần điền khi gói có nhiều hơn một file thực thi. Áp dụng từ lần tải lên kế tiếp."
      >
        <input
          :id="f.id"
          v-model="form.exec"
          class="input is-mono"
          type="text"
          placeholder="tự tìm"
          maxlength="255"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
        />
      </FormField>
      <FormField
        v-slot="f"
        label="Thư mục ghi được"
        :error="errors.writable"
        hint="Tên thư mục cấp trên cùng mà ứng dụng ghi vào, ví dụ upload. Dữ liệu trong đó được giữ qua các lần deploy và không bị ghi đè bởi gói mới."
      >
        <textarea
          :id="f.id"
          v-model="form.writable"
          class="input is-mono pform-lines"
          rows="2"
          placeholder="upload"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
        />
      </FormField>
    </fieldset>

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
.pform-group {
  display: grid;
  gap: 14px;
  min-width: 0;
  margin: 0;
  padding: 10px 14px 14px;
  border: 1px solid var(--border);
  border-radius: var(--radius-lg);
}
.pform-legend {
  margin-left: -6px;
  padding: 0 6px;
  font-size: var(--fs-sm);
  font-weight: 600;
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
