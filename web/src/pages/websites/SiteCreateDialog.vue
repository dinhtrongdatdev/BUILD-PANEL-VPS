<script setup lang="ts">
import { computed, nextTick, reactive, ref, shallowRef, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Site } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import DomainCheckList from './DomainCheckList.vue'
import {
  emptySiteErrors,
  formForNewSite,
  validateSiteForm,
  type DomainItem,
  type SiteForm as FormState,
  type SitePreset,
} from './form'
import SiteForm from './SiteForm.vue'
import { wildcardOf } from './shared'

// "Thêm website" (also "Gắn tên miền" on a project, with the kind and the
// project chosen already). Once created, the dialog offers the free
// certificate: `done` tells the caller whether to go on with it.
const props = withDefaults(defineProps<{ open: boolean; serverIps?: string[]; preset?: SitePreset }>(), {
  serverIps: () => [],
  preset: () => ({}),
})
const emit = defineEmits<{ close: []; done: [site: Site, ssl: boolean] }>()

const formId = useId()
const sslId = useId()
const form = reactive<FormState>(formForNewSite(props.preset))
const errors = reactive(emptySiteErrors())
const busy = ref(false)
const error = ref('')
const formEl = ref<HTMLFormElement | null>(null)
/** the site, once created: the dialog then shows the next step */
const created = shallowRef<Site | null>(null)

watch(
  () => props.open,
  (open) => {
    if (!open) return
    Object.assign(form, formForNewSite(props.preset))
    Object.assign(errors, emptySiteErrors())
    error.value = ''
    busy.value = false
    created.value = null
  },
)

const createdWildcard = computed(() => (created.value ? wildcardOf(created.value) : ''))

const createdItems = computed<DomainItem[]>(() =>
  (created.value?.domains ?? []).map((d) => ({ input: d, domain: d, error: '', converted: false })),
)

async function submit(): Promise<void> {
  if (busy.value) return
  error.value = ''
  const settings = validateSiteForm(form, errors)
  if (!settings) {
    await nextTick()
    formEl.value?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
    return
  }
  busy.value = true
  try {
    created.value = await api.createSite(settings)
    await nextTick()
    document.getElementById(sslId)?.focus()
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
  if (busy.value) return
  if (created.value) emit('done', created.value, false)
  else emit('close')
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="created ? `Đã tạo website ${created.domains[0] ?? ''}` : preset.project ? 'Gắn tên miền' : 'Thêm website'"
    size="md"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="close"
  >
    <form v-if="!created" :id="formId" ref="formEl" novalidate @submit.prevent="submit">
      <p class="modal-text">
        <template v-if="preset.project">
          nginx nhận truy cập cho các tên miền dưới đây và gửi tới project <strong>{{ preset.project }}</strong>.
        </template>
        <template v-else>nginx nhận truy cập cho các tên miền dưới đây và gửi tới nơi bạn chọn.</template>
        Có thể xin chứng chỉ SSL miễn phí ngay sau khi tạo.
      </p>
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <SiteForm :form="form" :errors="errors" :server-ips="serverIps" :for-project="!!preset.project" />
    </form>

    <div v-else class="done">
      <AlertBox tone="ok">
        nginx đã nhận cấu hình mới: website đang chạy bằng HTTP<template v-if="created.kind === 'static'">
          với thư mục <code class="path">{{ created.root }}</code></template
        >.
      </AlertBox>
      <p v-if="created.kind === 'static'" class="modal-text">
        Tải file của website lên thư mục này bằng trang
        <RouterLink :to="{ name: 'files', query: { path: created.root } }">File</RouterLink>.
      </p>

      <section class="offer" :aria-labelledby="`${sslId}-title`">
        <span class="offer-icon" aria-hidden="true"><AppIcon name="lock" :size="20" /></span>
        <div class="offer-text">
          <h3 :id="`${sslId}-title`" class="offer-title">
            {{ createdWildcard ? 'Bật HTTPS' : 'Bật HTTPS miễn phí' }}
          </h3>
          <p v-if="createdWildcard">
            Tên miền wildcard {{ createdWildcard }} cần chứng chỉ tải lên (Let's Encrypt chỉ cấp loại này qua DNS). Sau
            Cloudflare: dùng chứng chỉ Origin CA miễn phí của Cloudflare.
          </p>
          <p v-else>
            Let's Encrypt cấp chứng chỉ trong khoảng một phút và panel tự gia hạn trước khi hết hạn. Điều kiện: mọi tên
            miền đã trỏ về VPS này.
          </p>
        </div>
      </section>
      <DomainCheckList :items="createdItems" :server-ips="serverIps" :delay="0" />
    </div>

    <template #footer>
      <template v-if="!created">
        <BaseButton :disabled="busy" @click="close">Huỷ</BaseButton>
        <BaseButton type="submit" :form="formId" variant="primary" :loading="busy">
          {{ preset.project ? 'Gắn tên miền' : 'Thêm website' }}
        </BaseButton>
      </template>
      <template v-else>
        <BaseButton @click="emit('done', created, false)">Để sau</BaseButton>
        <BaseButton :id="sslId" variant="primary" @click="emit('done', created, true)">
          <template #icon><AppIcon :name="createdWildcard ? 'upload' : 'lock'" :size="14" /></template>
          {{ createdWildcard ? 'Tải lên chứng chỉ' : 'Xin SSL miễn phí ngay' }}
        </BaseButton>
      </template>
    </template>
  </BaseModal>
</template>

<style scoped>
.done {
  display: grid;
  gap: 12px;
}
.path {
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
.offer {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 12px 14px;
  border: 1px solid var(--accent-border);
  border-radius: var(--radius);
  background: var(--accent-soft);
}
.offer-icon {
  flex: none;
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  border-radius: var(--radius);
  background: var(--surface);
  color: var(--accent);
}
.offer-text {
  display: grid;
  gap: 2px;
  min-width: 0;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.offer-title {
  font-size: var(--fs-md);
  font-weight: 600;
  color: var(--text);
}
</style>
