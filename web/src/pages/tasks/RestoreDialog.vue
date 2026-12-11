<script setup lang="ts">
import { computed, ref, shallowRef, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Backup, BackupTarget, Job } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import FilePicker from '../files/FilePicker.vue'
import { FILE_ROOT } from '../files/paths'

// Restore one backup: a folder backup into a folder of /www/wwwroot, a
// MariaDB backup into a database. Needs the 2FA re-check (the API layer
// asks); the restore runs as a background job.
const props = defineProps<{ backup: Backup | null; targets: BackupTarget[] }>()
const emit = defineEmits<{ close: []; started: [job: Job] }>()

const formId = useId()
const dest = ref(FILE_ROOT)
const overwrite = ref(false)
const database = ref('')
const from = ref(0)
const databases = shallowRef<string[]>([])
const busy = ref(false)
const error = ref('')
const picking = ref(false)

const sources = computed(() => {
  const b = props.backup
  if (!b) return []
  const out: { id: number; label: string }[] = []
  if (b.local) out.push({ id: 0, label: 'VPS này' })
  for (const id of b.targets) out.push({ id, label: props.targets.find((t) => t.id === id)?.name ?? `#${id}` })
  return out
})

watch(
  () => props.backup,
  async (b) => {
    if (!b) return
    dest.value = FILE_ROOT
    overwrite.value = false
    database.value = b.database
    from.value = b.local ? 0 : (b.targets[0] ?? 0)
    error.value = ''
    busy.value = false
    if (b.kind === 'mariadb') {
      try {
        databases.value = (await api.mariadb()).databases.map((d) => d.name)
      } catch {
        databases.value = []
      }
    }
  },
)

async function submit(): Promise<void> {
  const b = props.backup
  if (!b || busy.value) return
  busy.value = true
  error.value = ''
  try {
    const job = await api.restoreBackup(b.id, {
      dest: b.kind === 'files' ? dest.value : '',
      overwrite: overwrite.value,
      database: b.kind === 'mariadb' ? database.value : '',
      from: b.local && from.value === 0 ? 0 : from.value,
    })
    emit('started', job)
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseModal
    :open="!!backup"
    :title="`Khôi phục ${backup?.name ?? ''}`"
    size="md"
    :dismissible="!busy"
    @close="emit('close')"
  >
    <form v-if="backup" :id="formId" class="rform" novalidate @submit.prevent="submit">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>

      <template v-if="backup.kind === 'files'">
        <p class="modal-text">
          Mỗi thư mục trong bản sao lưu được giải nén với tên của nó vào thư mục dưới đây. Để
          <code>{{ FILE_ROOT }}</code> là đưa về đúng chỗ cũ.
        </p>
        <FormField v-slot="f" label="Giải nén vào">
          <div class="pick">
            <input :id="f.id" v-model.trim="dest" class="input is-mono" type="text" spellcheck="false" />
            <BaseButton @click="picking = true">Chọn…</BaseButton>
          </div>
        </FormField>
        <label class="check">
          <input v-model="overwrite" type="checkbox" />
          <span>Ghi đè file đã có <span class="muted">(không chọn: file đang có được giữ nguyên)</span></span>
        </label>
        <AlertBox v-if="overwrite" tone="warn">File hiện tại trùng tên sẽ bị thay bằng bản trong sao lưu.</AlertBox>
      </template>

      <template v-else>
        <AlertBox tone="warn">
          Dữ liệu trong bản sao lưu được nạp vào database đã chọn: các bảng trùng tên bị thay thế.
        </AlertBox>
        <FormField v-slot="f" label="Nạp vào database" hint="Database phải có sẵn (tạo trong trang Cơ sở dữ liệu).">
          <select :id="f.id" v-model="database" class="input">
            <option v-if="!databases.includes(database)" :value="database">{{ database }} (không thấy)</option>
            <option v-for="d in databases" :key="d" :value="d">{{ d }}</option>
          </select>
        </FormField>
      </template>

      <FormField v-if="sources.length > 1" v-slot="f" label="Lấy bản từ">
        <select :id="f.id" v-model.number="from" class="input">
          <option v-for="s in sources" :key="s.id" :value="s.id">{{ s.label }}</option>
        </select>
      </FormField>
      <p class="field-hint">Panel kiểm tra SHA-256 của bản sao lưu trước khi khôi phục; bản bị thay đổi sẽ bị từ chối.</p>
    </form>

    <template #footer>
      <BaseButton :disabled="busy" @click="emit('close')">Huỷ</BaseButton>
      <BaseButton type="submit" :form="formId" variant="primary" :loading="busy">Khôi phục</BaseButton>
    </template>
  </BaseModal>

  <FilePicker
    :open="picking"
    mode="dir"
    :start="dest"
    title="Khôi phục vào thư mục"
    @close="picking = false"
    @pick="
      (p: string) => {
        dest = p
        picking = false
      }
    "
  />
</template>

<style scoped>
.rform {
  display: grid;
  gap: 12px;
}
.pick {
  display: flex;
  gap: 6px;
}
.pick .input {
  flex: 1;
  min-width: 0;
}
.is-mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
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
.muted {
  color: var(--text-2);
  font-size: var(--fs-xs);
}
code {
  font-size: var(--fs-xs);
}
</style>
