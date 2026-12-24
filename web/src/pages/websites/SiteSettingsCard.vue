<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Site } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import { toast } from '../../state/toast'
import { emptySiteErrors, formFromSite, parseDomains, siteFormKey, siteSettingsKey, validateSiteForm } from './form'
import type { SiteForm as FormState } from './form'
import SiteForm from './SiteForm.vue'
import { covers } from './shared'

// "Cài đặt": the settings of an existing website. The page polls the site
// every few seconds, so the form is only refilled from the server while the
// user has not started editing it. The HTTPS switches live in the SSL tab;
// saving here keeps whatever they are set to.
const props = withDefaults(defineProps<{ site: Site; serverIps?: string[] }>(), { serverIps: () => [] })
const emit = defineEmits<{ saved: [site: Site] }>()

const form = reactive<FormState>(formFromSite(props.site))
const errors = reactive(emptySiteErrors())
const busy = ref(false)
const error = ref('')
const formEl = ref<HTMLFormElement | null>(null)

/** the form as it was right after it was last filled from the server */
const pristine = ref(siteFormKey(form))
/** the server-side settings it was filled from */
let filledFrom = siteSettingsKey(props.site)

const dirty = computed(() => siteFormKey(form) !== pristine.value)

function fill(s: Site): void {
  Object.assign(form, formFromSite(s))
  Object.assign(errors, emptySiteErrors())
  pristine.value = siteFormKey(form)
  filledFrom = siteSettingsKey(s)
}

watch(
  () => props.site,
  (s) => {
    if (!dirty.value && !busy.value && siteSettingsKey(s) !== filledFrom) fill(s)
  },
)

/** names being added that the current certificate does not cover (the SSL tab speaks of the others) */
const notCovered = computed(() => {
  if (!props.site.cert.mode) return []
  return parseDomains(form.domains)
    .filter((d) => !d.error && !props.site.domains.includes(d.domain) && !covers(props.site.cert.domains, d.domain))
    .map((d) => d.domain)
})

function reset(): void {
  error.value = ''
  fill(props.site)
}

async function save(): Promise<void> {
  if (busy.value || !dirty.value) return
  error.value = ''
  const settings = validateSiteForm(form, errors, { force_https: props.site.force_https, hsts: props.site.hsts })
  if (!settings) {
    await nextTick()
    formEl.value?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
    return
  }
  busy.value = true
  try {
    const saved = await api.updateSite(props.site.name, { ...settings, name: props.site.name })
    fill(saved)
    emit('saved', saved)
    toast.success('Đã lưu cài đặt, nginx đã nạp lại cấu hình')
  } catch (e) {
    if (isHandled(e)) return
    error.value = errorMessage(e)
    await nextTick()
    formEl.value?.closest('.card')?.querySelector('.alert')?.scrollIntoView({ block: 'nearest' })
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseCard title="Tên miền và nơi website trỏ tới">
    <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
    <form ref="formEl" class="form" novalidate @submit.prevent="save">
      <SiteForm :form="form" :errors="errors" :server-ips="serverIps" editing />
      <AlertBox v-if="notCovered.length" tone="warn">
        Chứng chỉ SSL hiện tại chưa có {{ notCovered.join(', ') }}. Sau khi lưu, hãy xin lại chứng chỉ ở thẻ SSL để
        HTTPS chạy được với các tên miền này.
      </AlertBox>
      <div class="save">
        <div class="form-actions">
          <BaseButton type="submit" variant="primary" :loading="busy" :disabled="!dirty">Lưu cài đặt</BaseButton>
          <BaseButton v-if="dirty" variant="ghost" :disabled="busy" @click="reset">Hoàn tác thay đổi</BaseButton>
        </div>
        <p class="save-note">
          Panel kiểm tra cấu hình bằng nginx -t trước khi nạp; lỗi thì cấu hình cũ được giữ nguyên.
        </p>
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
  flex: 1 1 240px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
</style>
