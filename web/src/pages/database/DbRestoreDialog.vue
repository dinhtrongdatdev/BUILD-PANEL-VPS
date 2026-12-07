<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Job, MariaDBBackup } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { bytes, dateTime } from '../../utils/format'

// "Khôi phục": loads a backup into a database that exists, by default the one
// it was taken from. Runs as a background job.
const props = defineProps<{ backup: MariaDBBackup | null; databases: string[] }>()
const emit = defineEmits<{ close: []; started: [job: Job] }>()

const target = ref('')
const busy = ref(false)
const error = ref('')

watch(
  () => props.backup?.id,
  (id) => {
    if (!id || !props.backup) return
    const own = props.backup.database
    target.value = props.databases.includes(own) ? own : (props.databases[0] ?? '')
    busy.value = false
    error.value = ''
  },
)

const missingOwn = computed(() => {
  const b = props.backup
  return !!b && !props.databases.includes(b.database)
})

async function submit(): Promise<void> {
  const b = props.backup
  if (!b || busy.value) return
  if (!target.value) {
    error.value = 'Chọn database để khôi phục vào.'
    return
  }
  busy.value = true
  error.value = ''
  try {
    emit('started', await api.mariadbRestore(b.id, target.value))
  } catch (e) {
    if (isHandled(e)) return
    error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

function close(): void {
  if (!busy.value) emit('close')
}
</script>

<template>
  <BaseModal :open="!!backup" title="Khôi phục bản sao lưu" size="md" :dismissible="!busy" :close-on-backdrop="false" @close="close">
    <form v-if="backup" class="rform" novalidate @submit.prevent="submit">
      <dl class="kv">
        <div>
          <dt>Bản sao lưu</dt>
          <dd class="is-mono">{{ backup.id }}</dd>
        </div>
        <div>
          <dt>Database gốc</dt>
          <dd class="is-mono">{{ backup.database }}</dd>
        </div>
        <div>
          <dt>Thời điểm</dt>
          <dd>{{ dateTime(backup.time) }} · {{ bytes(backup.bytes) }}</dd>
        </div>
      </dl>

      <AlertBox v-if="missingOwn" tone="info">
        Database <code>{{ backup.database }}</code> không còn. Hãy tạo lại nó, hoặc chọn database khác bên dưới.
      </AlertBox>
      <FormField v-slot="f" label="Khôi phục vào database" :error="error">
        <select
          :id="f.id"
          v-model="target"
          class="input"
          :disabled="databases.length === 0"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
        >
          <option v-if="databases.length === 0" value="">Chưa có database nào</option>
          <option v-for="d in databases" :key="d" :value="d">{{ d }}{{ d === backup.database ? ' (gốc)' : '' }}</option>
        </select>
      </FormField>

      <AlertBox tone="warn">
        Dữ liệu hiện có trong <code>{{ target || '…' }}</code> sẽ bị ghi đè bằng dữ liệu của bản sao lưu. Không hoàn tác
        được: nên sao lưu trước khi khôi phục.
      </AlertBox>
    </form>
    <template #footer>
      <BaseButton :disabled="busy" @click="close">Huỷ</BaseButton>
      <BaseButton variant="danger" :loading="busy" :disabled="!target" @click="submit">Khôi phục</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.rform {
  display: grid;
  gap: 14px;
}
.is-mono,
.rform code {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
</style>
