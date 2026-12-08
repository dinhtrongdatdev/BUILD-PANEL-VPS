<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Job, ServiceInfo } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { appInfo, appTitle } from './catalog'

// "Vùng nguy hiểm": uninstalling the app. Keeping the data is the default;
// without it the dialog says what is destroyed and asks for the app's name.
// The page follows the started job: this card goes away with the app.
const props = defineProps<{ service: ServiceInfo; disabled?: boolean }>()
const emit = defineEmits<{ started: [job: Job] }>()

const title = computed(() => appTitle(props.service))
const dataLoss = computed(() => appInfo(props.service.name).dataLoss)
/** what always stays (nginx: the websites); then there is no "keep the data" choice */
const keeps = computed(() => appInfo(props.service.name).keeps ?? '')

const open = ref(false)
const keepData = ref(true)
const typed = ref('')
const error = ref('')
const busy = ref(false)
const field = ref<HTMLInputElement | null>(null)

const confirmed = computed(() => keepData.value || typed.value.trim() === props.service.name)

function show(): void {
  keepData.value = true
  typed.value = ''
  error.value = ''
  busy.value = false
  open.value = true
}

function close(): void {
  if (!busy.value) open.value = false
}

async function onKeepChange(): Promise<void> {
  error.value = ''
  if (!keepData.value) {
    await nextTick()
    field.value?.focus()
  }
}

async function start(): Promise<void> {
  if (busy.value) return
  if (!confirmed.value) {
    error.value = `Gõ đúng tên “${props.service.name}” để xác nhận.`
    field.value?.focus()
    return
  }
  busy.value = true
  error.value = ''
  try {
    const job = await api.serviceUninstall(props.service.name, keepData.value)
    open.value = false
    emit('started', job)
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseCard class="danger-card" title="Vùng nguy hiểm">
    <div class="danger">
      <div class="danger-text">
        <p class="danger-title">Gỡ cài đặt {{ title }}</p>
        <p class="danger-desc">
          Dừng {{ title }} và gỡ phần mềm khỏi máy chủ.{{ keeps ? '' : ' Có thể giữ lại hoặc xóa dữ liệu của nó.' }}
        </p>
      </div>
      <BaseButton variant="danger" :disabled="disabled" @click="show">
        <template #icon><AppIcon name="trash" :size="14" /></template>
        Gỡ cài đặt
      </BaseButton>
    </div>

    <BaseModal
      :open="open"
      :title="`Gỡ cài đặt ${title}?`"
      size="md"
      :dismissible="!busy"
      :close-on-backdrop="false"
      @close="close"
    >
      <form novalidate class="uform" @submit.prevent="start">
        <p class="modal-text">
          Panel sẽ dừng {{ title }} và gỡ phần mềm khỏi máy chủ. Các ứng dụng đang dùng {{ title }} sẽ mất kết nối.
        </p>

        <AlertBox v-if="keeps" tone="info">{{ keeps }}</AlertBox>
        <template v-else>
          <label class="check">
            <input v-model="keepData" type="checkbox" :disabled="busy" @change="onKeepChange" />
            <span>Giữ lại dữ liệu</span>
          </label>
          <p v-if="keepData" class="keep-hint">
            Dữ liệu<template v-if="service.data_dir">
              trong <code>{{ service.data_dir }}</code></template
            >
            được giữ nguyên trên đĩa.
          </p>

          <template v-else>
            <AlertBox tone="danger">
              Không giữ lại dữ liệu: panel sẽ {{ dataLoss }}.
              <template v-if="service.data_dir">
                Thư mục <code>{{ service.data_dir }}</code> bị xóa vĩnh viễn.
              </template>
            </AlertBox>
            <FormField v-slot="f" :label="`Gõ “${service.name}” để xác nhận`" :error="error">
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
          </template>
        </template>

        <AlertBox v-if="error && keepData" tone="danger">{{ error }}</AlertBox>
      </form>

      <template #footer>
        <BaseButton :disabled="busy" @click="close">Huỷ</BaseButton>
        <BaseButton variant="danger" :loading="busy" :disabled="!confirmed" @click="start">
          {{ keepData ? 'Gỡ cài đặt' : 'Gỡ và xóa dữ liệu' }}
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
  flex: 1 1 220px;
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
.uform {
  display: grid;
  gap: 12px;
}
.keep-hint {
  margin-top: -4px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.keep-hint code,
.alert code,
.confirm-name {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
</style>
