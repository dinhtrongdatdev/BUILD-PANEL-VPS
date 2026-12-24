<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Site } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { TRASH_DAYS } from '../files/paths'

// "Vùng nguy hiểm": deleting the website (its nginx configuration and its
// certificate), confirmed by typing its main domain. A static site's folder
// can go to the recycle bin with it. Needs 2FA (asked by the API layer).
const props = defineProps<{ site: Site }>()
const emit = defineEmits<{ deleted: [] }>()

const open = ref(false)
const typed = ref('')
const deleteFiles = ref(false)
const error = ref('')
const busy = ref(false)
const field = ref<HTMLInputElement | null>(null)

const main = computed(() => props.site.domains[0] ?? props.site.name)
const isStatic = computed(() => props.site.kind === 'static' && !!props.site.root)

function show(): void {
  typed.value = ''
  deleteFiles.value = false
  error.value = ''
  busy.value = false
  open.value = true
}

function close(): void {
  if (!busy.value) open.value = false
}

async function remove(): Promise<void> {
  if (busy.value) return
  if (typed.value.trim().toLowerCase() !== main.value) {
    error.value = `Gõ đúng tên miền “${main.value}” để xác nhận.`
    field.value?.focus()
    return
  }
  busy.value = true
  error.value = ''
  try {
    await api.deleteSite(props.site.name, isStatic.value && deleteFiles.value)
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
  <BaseCard id="xoa-website" class="danger-card" title="Vùng nguy hiểm">
    <div class="danger">
      <div class="danger-text">
        <p class="danger-title">Xoá website này</p>
        <p class="danger-desc">
          Gỡ cấu hình nginx và chứng chỉ SSL của website; các tên miền thôi trỏ vào đâu trên VPS này.
          <template v-if="isStatic">Thư mục website được giữ lại, trừ khi bạn chọn chuyển nó vào thùng rác.</template>
        </p>
      </div>
      <BaseButton variant="danger" @click="show">
        <template #icon><AppIcon name="trash" :size="14" /></template>
        Xoá website
      </BaseButton>
    </div>

    <BaseModal
      :open="open"
      :title="`Xoá website ${main}?`"
      size="md"
      :dismissible="!busy"
      :close-on-backdrop="false"
      @close="close"
    >
      <form novalidate @submit.prevent="remove">
        <p class="modal-text">Panel sẽ:</p>
        <ul class="will">
          <li>gỡ cấu hình nginx của website: {{ site.domains.join(', ') }} thôi được phục vụ;</li>
          <li>xoá chứng chỉ SSL của website (nếu có).</li>
        </ul>
        <template v-if="isStatic">
          <label class="check">
            <input v-model="deleteFiles" type="checkbox" :disabled="busy" />
            <span>Chuyển thư mục website vào thùng rác</span>
          </label>
          <p class="keep">
            <code>{{ site.root }}</code>
            <template v-if="deleteFiles">
              sẽ vào thùng rác của trang File: khôi phục được trong {{ TRASH_DAYS }} ngày.
            </template>
            <template v-else>được giữ nguyên.</template>
          </p>
        </template>
        <p v-else class="modal-text">
          <template v-if="site.kind === 'project'">Project {{ site.project }} vẫn chạy như cũ.</template>
          <template v-else>Ứng dụng tại {{ site.target }} không bị động tới.</template>
        </p>
        <FormField v-slot="f" :label="`Gõ “${main}” để xác nhận`" :error="error">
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
        <BaseButton variant="danger" :loading="busy" :disabled="typed.trim().toLowerCase() !== main" @click="remove">
          Xoá website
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
  flex: 1 1 240px;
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
  overflow-wrap: anywhere;
}
.keep {
  margin-top: -4px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.keep code,
.confirm-name {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  overflow-wrap: anywhere;
}
.keep code {
  color: var(--text);
}
</style>
