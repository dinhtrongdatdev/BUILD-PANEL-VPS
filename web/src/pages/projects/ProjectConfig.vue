<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Project } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import { toast } from '../../state/toast'
import { emptyErrors, formFromProject, formKey, settingsKey, validateForm, type ProjectForm as FormState } from './form'
import ProjectForm from './ProjectForm.vue'

// "Cấu hình": the settings of an existing project. The page polls the
// project every few seconds, so the form is only refilled from the server
// while the user has not started editing it.
const props = defineProps<{ project: Project; cores: number }>()
const emit = defineEmits<{ saved: [project: Project] }>()

const form = reactive<FormState>(formFromProject(props.project))
const errors = reactive(emptyErrors())
const busy = ref(false)
const error = ref('')
const formEl = ref<HTMLFormElement | null>(null)

/** the form as it was right after it was last filled from the server */
const pristine = ref(formKey(form))
/** the server-side settings it was filled from */
let filledFrom = settingsKey(props.project)

const dirty = computed(() => formKey(form) !== pristine.value)

function fill(p: Project): void {
  Object.assign(form, formFromProject(p))
  Object.assign(errors, emptyErrors())
  pristine.value = formKey(form)
  filledFrom = settingsKey(p)
}

watch(
  () => props.project,
  (p) => {
    if (!dirty.value && !busy.value && settingsKey(p) !== filledFrom) fill(p)
  },
)

function reset(): void {
  error.value = ''
  fill(props.project)
}

async function save(): Promise<void> {
  if (busy.value || !dirty.value) return
  error.value = ''
  const settings = validateForm(form, errors)
  if (!settings) {
    await nextTick()
    formEl.value?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
    return
  }
  busy.value = true
  try {
    const saved = await api.updateProject(props.project.name, settings)
    fill(saved)
    emit('saved', saved)
    toast.success('Đã lưu cấu hình, dịch vụ đang khởi động lại')
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseCard title="Cấu hình">
    <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
    <form ref="formEl" class="form" novalidate @submit.prevent="save">
      <ProjectForm :form="form" :errors="errors" :cores="cores" name-locked />
      <div class="save">
        <div class="form-actions">
          <BaseButton type="submit" variant="primary" :loading="busy" :disabled="!dirty">Lưu cấu hình</BaseButton>
          <BaseButton v-if="dirty" variant="ghost" :disabled="busy" @click="reset">Hoàn tác thay đổi</BaseButton>
        </div>
        <p class="save-note">Lưu sẽ khởi động lại dịch vụ để áp dụng cấu hình mới.</p>
      </div>
    </form>
  </BaseCard>
</template>

<style scoped>
.save {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 14px;
  padding-top: 14px;
  border-top: 1px solid var(--border);
}
.save-note {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
</style>
