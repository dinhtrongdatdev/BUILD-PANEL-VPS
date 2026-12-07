<script setup lang="ts">
import { nextTick, reactive, ref, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Project, ProjectDefaults } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import { baseName, parentDir } from '../files/paths'
import { emptyErrors, formForNew, validateForm, type ProjectForm as FormState } from './form'
import ProjectForm from './ProjectForm.vue'

const props = defineProps<{
  open: boolean
  defaults: ProjectDefaults
  /** program to start from ("Tạo Go project từ file này" in the file manager) */
  exec?: string
}>()
const emit = defineEmits<{ close: []; created: [project: Project] }>()

/** A new form; with a program given, its folder name is suggested as the project name when it can be one. */
function blank(): FormState {
  const form = formForNew(props.defaults, props.exec ?? '')
  const folder = props.exec ? baseName(parentDir(props.exec)).toLowerCase() : ''
  if (/^[a-z][a-z0-9]*(-[a-z0-9]+)*$/.test(folder) && folder.length >= 3 && folder.length <= 28) form.name = folder
  return form
}

const formId = useId()
const form = reactive<FormState>(blank())
const errors = reactive(emptyErrors())
const busy = ref(false)
const error = ref('')
const formEl = ref<HTMLFormElement | null>(null)

watch(
  () => props.open,
  (open) => {
    if (!open) return
    Object.assign(form, blank())
    Object.assign(errors, emptyErrors())
    error.value = ''
    busy.value = false
  },
)

async function submit(): Promise<void> {
  if (busy.value) return
  error.value = ''
  const settings = validateForm(form, errors)
  if (!settings) {
    await nextTick()
    formEl.value?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
    return
  }
  busy.value = true
  try {
    emit('created', await api.createProject(settings))
  } catch (e) {
    if (isHandled(e)) return
    error.value = errorMessage(e)
    // the form is taller than a small screen: bring the message into view
    await nextTick()
    formEl.value?.querySelector('.alert')?.scrollIntoView({ block: 'nearest' })
  } finally {
    busy.value = false
  }
}

function close(): void {
  if (!busy.value) emit('close')
}
</script>

<template>
  <BaseModal :open="open" title="Tạo project" size="md" :dismissible="!busy" :close-on-backdrop="false" @close="close">
    <form :id="formId" ref="formEl" novalidate @submit.prevent="submit">
      <p class="modal-text">
        Project trỏ tới chương trình đã có sẵn trên máy chủ. Panel tạo một user hệ thống và một dịch vụ riêng để chạy
        nó, tự khởi động lại khi gặp lỗi.
      </p>
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <ProjectForm :form="form" :errors="errors" :cores="defaults.cpu_cores" />
    </form>
    <template #footer>
      <BaseButton :disabled="busy" @click="close">Huỷ</BaseButton>
      <BaseButton type="submit" :form="formId" variant="primary" :loading="busy">Tạo project</BaseButton>
    </template>
  </BaseModal>
</template>
