<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { MariaDBDatabase, MariaDBUser } from '../../api/types'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'

// Deleting a database, confirmed by typing its name. The accounts that only
// had access to it go too unless the box is unticked.
const props = defineProps<{ database: MariaDBDatabase | null; users: MariaDBUser[] }>()
const emit = defineEmits<{ close: []; deleted: [name: string] }>()

const typed = ref('')
const dropUsers = ref(true)
const busy = ref(false)
const error = ref('')
const field = ref<HTMLInputElement | null>(null)

const name = computed(() => props.database?.name ?? '')
/** accounts that have rights on this database and nothing else */
const onlyHere = computed(() =>
  props.users.filter((u) => u.databases.length === 1 && u.databases[0] === name.value).map((u) => u.name),
)
/** accounts of this database that also reach others: never deleted */
const shared = computed(() => (props.database?.users ?? []).filter((u) => !onlyHere.value.includes(u)))

watch(name, (n) => {
  if (!n) return
  typed.value = ''
  dropUsers.value = true
  busy.value = false
  error.value = ''
})

async function remove(): Promise<void> {
  if (busy.value || !name.value) return
  if (typed.value.trim() !== name.value) {
    error.value = `Gõ đúng tên database “${name.value}” để xác nhận.`
    field.value?.focus()
    return
  }
  busy.value = true
  error.value = ''
  try {
    await api.mariadbDrop(name.value, dropUsers.value)
    emit('deleted', name.value)
  } catch (e) {
    if (isHandled(e)) return
    error.value = errorMessage(e)
    await nextTick()
    field.value?.focus()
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
    :open="!!database"
    :title="`Xoá database ${name}?`"
    size="md"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="close"
  >
    <form class="dropform" novalidate @submit.prevent="remove">
      <p class="modal-text">
        Mọi bảng và dữ liệu trong <code>{{ name }}</code> sẽ bị xoá vĩnh viễn. Các bản sao lưu đã có vẫn được giữ lại.
      </p>
      <label class="check">
        <input v-model="dropUsers" type="checkbox" :disabled="busy" />
        <span>Xóa cả user chỉ dùng cho database này</span>
      </label>
      <p class="drop-users">
        <template v-if="onlyHere.length">
          {{ dropUsers ? 'Sẽ xoá' : 'Sẽ giữ lại' }}: <code v-for="u in onlyHere" :key="u">{{ u }}</code>
        </template>
        <template v-else>Không có user nào chỉ dùng cho database này.</template>
        <template v-if="shared.length">
          <br />
          Giữ lại (còn dùng cho database khác): <code v-for="u in shared" :key="u">{{ u }}</code>
        </template>
      </p>
      <FormField v-slot="f" :label="`Gõ “${name}” để xác nhận`" :error="error">
        <input
          :id="f.id"
          ref="field"
          v-model="typed"
          class="input confirm-name"
          type="text"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @input="error = ''"
        />
      </FormField>
    </form>
    <template #footer>
      <BaseButton :disabled="busy" @click="close">Huỷ</BaseButton>
      <BaseButton variant="danger" :loading="busy" :disabled="typed.trim() !== name" @click="remove">
        Xoá vĩnh viễn
      </BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.dropform {
  display: grid;
  gap: 12px;
}
.modal-text code,
.drop-users code,
.confirm-name {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.modal-text code,
.drop-users code {
  color: var(--text);
  overflow-wrap: anywhere;
}
.drop-users {
  margin-top: -4px;
  padding-left: 24px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.drop-users code + code {
  margin-left: 6px;
}
</style>
