<script setup lang="ts">
import { nextTick, ref } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'

// "Vùng nguy hiểm": deleting the project (its service and user, not its files), confirmed by typing its name.
const props = defineProps<{ name: string; user: string; dir: string }>()
const emit = defineEmits<{ deleted: [] }>()

const open = ref(false)
const typed = ref('')
const error = ref('')
const busy = ref(false)
const field = ref<HTMLInputElement | null>(null)

function show(): void {
  typed.value = ''
  error.value = ''
  busy.value = false
  open.value = true
}

function close(): void {
  if (!busy.value) open.value = false
}

async function remove(): Promise<void> {
  if (busy.value) return
  if (typed.value.trim() !== props.name) {
    error.value = `Gõ đúng tên project “${props.name}” để xác nhận.`
    field.value?.focus()
    return
  }
  busy.value = true
  error.value = ''
  try {
    await api.deleteProject(props.name)
    open.value = false
    emit('deleted')
  } catch (e) {
    if (isHandled(e)) return
    error.value = errorMessage(e)
    await nextTick()
    field.value?.focus()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseCard class="danger-card" title="Vùng nguy hiểm">
    <div class="danger">
      <div class="danger-text">
        <p class="danger-title">Xoá project này</p>
        <p class="danger-desc">
          Dừng dịch vụ và xoá user hệ thống của project. Các tệp trong thư mục của nó không bị xoá.
        </p>
      </div>
      <BaseButton variant="danger" @click="show">
        <template #icon><AppIcon name="trash" :size="14" /></template>
        Xoá project
      </BaseButton>
    </div>

    <BaseModal
      :open="open"
      :title="`Xoá project ${name}?`"
      size="md"
      :dismissible="!busy"
      :close-on-backdrop="false"
      @close="close"
    >
      <form novalidate @submit.prevent="remove">
        <p class="modal-text">Panel sẽ:</p>
        <ul class="will">
          <li>dừng dịch vụ của project ngay lập tức;</li>
          <li>
            xoá user hệ thống <code>{{ user || name }}</code
            >.
          </li>
        </ul>
        <p class="modal-text">
          Các tệp trong <code class="keep">{{ dir }}</code> <strong>không bị xoá</strong>: muốn dọn, hãy xoá chúng ở
          trang File.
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
  </BaseCard>
</template>

<style scoped>
.danger-card {
  border-color: var(--danger-border);
}
.danger-card :deep(.card-title) {
  color: var(--danger);
}
.danger {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px 16px;
}
.danger-text {
  flex: 1 1 260px;
  min-width: 0;
}
.danger-title {
  font-weight: 600;
}
.danger-desc {
  margin-top: 2px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.will {
  display: grid;
  gap: 4px;
  margin: 0;
  padding-left: 20px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.will code,
.confirm-name {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.will code,
.keep {
  color: var(--text);
  overflow-wrap: anywhere;
}
.keep {
  font-size: var(--fs-sm);
}
</style>
