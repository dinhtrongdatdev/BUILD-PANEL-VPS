<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { FileEntry } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'

// "Phân quyền": the octal mode and the rwx boxes show the same nine bits and
// follow each other; the owner is one of the names the server offers.
const props = defineProps<{
  open: boolean
  entry: FileEntry | null
  /** opened as "Chủ sở hữu": start on the owner instead of the mode */
  focusOwner?: boolean
}>()
const emit = defineEmits<{ close: []; done: [] }>()

const WHO = ['Chủ sở hữu', 'Nhóm', 'Người khác']
const WHAT = [
  { bit: 4, label: 'Đọc' },
  { bit: 2, label: 'Ghi' },
  { bit: 1, label: 'Chạy' },
]

const mode = ref('')
const owner = ref('')
const owners = ref<string[]>([])
const recursive = ref(false)
const busy = ref(false)
const error = ref('')
const modeError = ref('')
/** as loaded, to send only what changed */
let startMode = ''
let startOwner = ''

const MODE = /^[0-7]{3,4}$/

/** "0755" -> "755"; a mode with setuid/setgid/sticky keeps its fourth digit */
function tidy(m: string): string {
  return m.length === 4 && m[0] === '0' ? m.slice(1) : m
}

watch(
  () => props.open,
  async (open) => {
    const e = props.entry
    if (!open || !e) return
    mode.value = startMode = tidy(e.mode)
    owner.value = startOwner = e.owner
    owners.value = [e.owner]
    recursive.value = false
    busy.value = false
    error.value = ''
    modeError.value = ''
    try {
      const names = await api.fileOwners()
      owners.value = names.includes(e.owner) ? names : [e.owner, ...names]
    } catch (err) {
      if (!isHandled(err)) error.value = errorMessage(err)
    }
  },
)

/** the three rwx digits, or null while the text is not a mode */
const digits = computed(() => (MODE.test(mode.value) ? mode.value.slice(-3).split('').map(Number) : null))

function has(who: number, bit: number): boolean {
  return digits.value ? (digits.value[who] & bit) !== 0 : false
}

function toggle(who: number, bit: number): void {
  const d = digits.value ? [...digits.value] : [0, 0, 0]
  d[who] ^= bit
  const special = MODE.test(mode.value) && mode.value.length === 4 ? mode.value[0] : ''
  mode.value = special + d.join('')
  modeError.value = ''
}

async function submit(): Promise<void> {
  const e = props.entry
  if (busy.value || !e) return
  error.value = ''
  if (!MODE.test(mode.value)) {
    modeError.value = 'Quyền là số bát phân gồm 3 hoặc 4 chữ số từ 0 đến 7, ví dụ 755.'
    return
  }
  const chmod = mode.value !== startMode || recursive.value
  const chown = owner.value !== startOwner || (recursive.value && !!owner.value)
  if (!chmod && !chown) {
    emit('close')
    return
  }
  busy.value = true
  try {
    if (chown) await api.fileChown([e.path], owner.value, recursive.value)
    if (chmod) await api.fileChmod([e.path], mode.value, recursive.value)
    emit('done')
  } catch (err) {
    if (!isHandled(err)) error.value = errorMessage(err)
  } finally {
    busy.value = false
  }
}

function close(): void {
  if (!busy.value) emit('close')
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="`Phân quyền “${entry?.name ?? ''}”`"
    size="md"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="close"
  >
    <form novalidate @submit.prevent="submit">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>

      <div class="perm-top">
        <FormField v-slot="f" label="Quyền (bát phân)" :error="modeError">
          <input
            :id="f.id"
            v-model.trim="mode"
            class="input perm-mode"
            type="text"
            inputmode="numeric"
            maxlength="4"
            autocomplete="off"
            :aria-invalid="f.invalid || undefined"
            :aria-describedby="f.describedby"
            @input="modeError = ''"
          />
        </FormField>
        <FormField v-slot="f" label="Chủ sở hữu" hint="Nhóm đổi theo nhóm riêng của user này.">
          <select
            :id="f.id"
            v-model="owner"
            class="input"
            :aria-describedby="f.describedby"
            :data-autofocus="focusOwner || undefined"
          >
            <option v-for="o in owners" :key="o" :value="o">{{ o }}</option>
          </select>
        </FormField>
      </div>

      <table class="perm-grid">
        <thead>
          <tr>
            <td />
            <th v-for="w in WHAT" :key="w.bit" scope="col">{{ w.label }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(who, i) in WHO" :key="who">
            <th scope="row">{{ who }}</th>
            <td v-for="w in WHAT" :key="w.bit">
              <input
                type="checkbox"
                :checked="has(i, w.bit)"
                :aria-label="`${who}: ${w.label}`"
                @change="toggle(i, w.bit)"
              />
            </td>
          </tr>
        </tbody>
      </table>

      <div v-if="entry?.type === 'dir'" class="field">
        <label class="check">
          <input v-model="recursive" type="checkbox" />
          <span>Áp dụng cho cả thư mục con</span>
        </label>
        <p class="field-hint">Mọi tệp và thư mục bên trong nhận cùng quyền và chủ sở hữu này.</p>
      </div>
    </form>
    <template #footer>
      <BaseButton :disabled="busy" @click="close">Huỷ</BaseButton>
      <BaseButton variant="primary" :loading="busy" @click="submit">Áp dụng</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.perm-top {
  display: grid;
  grid-template-columns: 140px minmax(0, 1fr);
  gap: 12px;
  align-items: start;
}
.perm-mode {
  font-family: var(--font-mono);
  font-size: var(--fs-lg);
  letter-spacing: 0.12em;
}
.perm-grid {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--fs-sm);
}
.perm-grid th,
.perm-grid td {
  padding: 6px 8px;
  border-bottom: 1px solid var(--border);
  text-align: center;
}
.perm-grid thead th {
  font-size: var(--fs-xs);
  font-weight: 600;
  color: var(--text-2);
}
.perm-grid th[scope='row'] {
  font-weight: 500;
  text-align: left;
}
.perm-grid tbody tr:last-child th,
.perm-grid tbody tr:last-child td {
  border-bottom: 0;
}
.perm-grid input {
  width: 16px;
  height: 16px;
  margin: 0;
  vertical-align: middle;
  accent-color: var(--accent-solid);
}
</style>
