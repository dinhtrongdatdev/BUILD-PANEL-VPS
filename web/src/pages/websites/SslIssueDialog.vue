<script setup lang="ts">
import { computed, nextTick, ref, shallowRef, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Job, Site } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import JobLog from '../database/JobLog.vue'
import DomainCheckList from './DomainCheckList.vue'
import type { DomainItem } from './form'
import { LE_AGREEMENT_URL } from './shared'

// "Xin chứng chỉ Let's Encrypt": the agreement, an optional e-mail, and then
// the job's log in the same dialog. Closing it while the job runs only stops
// watching; the page shows the job until it ends.
const props = withDefaults(defineProps<{ open: boolean; site: Site; serverIps?: string[] }>(), {
  serverIps: () => [],
})
const emit = defineEmits<{ close: []; started: [job: Job]; finished: [job: Job] }>()

const formId = useId()
const agree = ref(false)
const email = ref('')
const error = ref('')
const agreeError = ref('')
const busy = ref(false)
const job = shallowRef<Job | null>(null)
/** the job's final state, once it ended */
const result = ref('')

const EMAIL = /^[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9.-]{1,190}\.[A-Za-z]{2,24}$/

/** the site had a Let's Encrypt certificate when the dialog opened (kept while the job replaces it) */
const renewing = ref(false)

watch(
  () => props.open,
  (open) => {
    if (!open) return
    agree.value = false
    email.value = props.site.cert.email
    error.value = ''
    agreeError.value = ''
    busy.value = false
    job.value = null
    result.value = ''
    renewing.value = props.site.cert.mode === 'letsencrypt'
  },
  { immediate: true },
)

const items = computed<DomainItem[]>(() =>
  props.site.domains.map((d) => ({ input: d, domain: d, error: '', converted: false })),
)
const title = computed(() => (renewing.value ? "Xin lại chứng chỉ Let's Encrypt" : "Xin chứng chỉ Let's Encrypt"))

async function start(): Promise<void> {
  if (busy.value) return
  error.value = ''
  agreeError.value = ''
  const mail = email.value.trim()
  if (mail && !EMAIL.test(mail)) {
    error.value = 'Email không hợp lệ (hoặc để trống).'
    return
  }
  if (!agree.value) {
    agreeError.value = "Cần đồng ý với Thỏa thuận thuê bao của Let's Encrypt để xin chứng chỉ."
    return
  }
  busy.value = true
  try {
    const r = await api.siteSsl(props.site.name, { mode: 'letsencrypt', email: mail, agree_tos: true })
    if (r.job) {
      job.value = r.job
      emit('started', r.job)
    }
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

function onFinished(j: Job): void {
  result.value = j.state
  emit('finished', j)
}

async function again(): Promise<void> {
  job.value = null
  result.value = ''
  await nextTick()
  document.getElementById(formId)?.querySelector<HTMLElement>('input')?.focus()
}

function close(): void {
  if (!busy.value) emit('close')
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="title"
    :size="job ? 'lg' : 'md'"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="close"
  >
    <form v-if="!job" :id="formId" novalidate @submit.prevent="start">
      <p class="modal-text">
        Let's Encrypt cấp chứng chỉ miễn phí, hạn 90 ngày, cho
        <strong class="names">{{ site.domains.join(', ') }}</strong>. Panel tự gia hạn trước khi hết hạn: bạn không cần
        làm gì thêm.
      </p>
      <AlertBox v-if="site.cert.mode === 'custom'" tone="warn">
        Chứng chỉ tải lên hiện tại sẽ được thay bằng chứng chỉ Let's Encrypt.
      </AlertBox>

      <div class="req">
        <p class="req-title">Let's Encrypt kiểm tra qua HTTP (port 80) nên cần:</p>
        <ul class="req-list">
          <li>mọi tên miền dưới đây đã trỏ về VPS này (DNS mới có thể cần vài phút);</li>
          <li>port 80 mở từ Internet (tường lửa của panel mở sẵn; kiểm tra cả tường lửa của nhà cung cấp VPS).</li>
        </ul>
      </div>
      <DomainCheckList :items="items" :server-ips="serverIps" :delay="0" />

      <FormField
        v-slot="f"
        label="Email (không bắt buộc)"
        hint="Let's Encrypt không còn gửi email nhắc hết hạn; việc gia hạn do panel tự làm. Email chỉ dùng cho tài khoản Let's Encrypt."
      >
        <input
          :id="f.id"
          v-model="email"
          class="input"
          type="email"
          placeholder="ban@example.com"
          autocomplete="email"
          autocapitalize="none"
          spellcheck="false"
          :aria-describedby="f.describedby"
        />
      </FormField>

      <div class="field">
        <label class="check agree">
          <input
            v-model="agree"
            type="checkbox"
            :aria-invalid="agreeError ? true : undefined"
            @change="agreeError = ''"
          />
          <span>
            Tôi đồng ý với
            <a :href="LE_AGREEMENT_URL" target="_blank" rel="noopener noreferrer"
              >Thỏa thuận thuê bao của Let's Encrypt</a
            >
          </span>
        </label>
        <p v-if="agreeError" class="field-error" role="alert">
          <AppIcon name="alert" :size="14" />
          <span>{{ agreeError }}</span>
        </p>
      </div>

      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
    </form>

    <!-- a <div>, not a fragment: a direct <div> child of the modal body is laid out as a grid -->
    <div v-else class="jobwrap">
      <JobLog :key="job.id" :job="job" :show-title="false" @finished="onFinished" />
      <AlertBox v-if="result === 'done'" tone="ok">
        Đã cấp chứng chỉ và bật HTTPS cho {{ site.domains.join(', ') }}. Panel sẽ tự gia hạn.
      </AlertBox>
      <p v-else-if="result === 'failed'" class="modal-text hint">
        Thường do một tên miền chưa trỏ về VPS này hoặc port 80 bị chặn. Sửa lại rồi bấm “Thử lại”.
      </p>
      <p v-else class="modal-text hint">
        Thường mất dưới một phút. Có thể đóng cửa sổ này: việc xin chứng chỉ vẫn tiếp tục.
      </p>
    </div>

    <template #footer>
      <template v-if="!job">
        <BaseButton :disabled="busy" @click="close">Huỷ</BaseButton>
        <BaseButton type="submit" :form="formId" variant="primary" :loading="busy">
          <template #icon><AppIcon name="lock" :size="14" /></template>
          {{ renewing ? 'Xin lại chứng chỉ' : 'Xin chứng chỉ' }}
        </BaseButton>
      </template>
      <template v-else-if="result === 'failed'">
        <BaseButton @click="close">Đóng</BaseButton>
        <BaseButton variant="primary" @click="again">
          <template #icon><AppIcon name="refresh" :size="14" /></template>
          Thử lại
        </BaseButton>
      </template>
      <BaseButton v-else-if="result === 'done'" variant="primary" data-autofocus @click="close">Xong</BaseButton>
      <BaseButton v-else @click="close">Đóng</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.names {
  overflow-wrap: anywhere;
}
.req {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.req-title {
  color: var(--text);
  font-weight: 500;
}
.req-list {
  display: grid;
  gap: 2px;
  margin: 4px 0 0;
  padding-left: 20px;
}
.agree {
  align-items: flex-start;
  font-weight: 400;
}
.agree input {
  margin-top: 2px;
}
.hint {
  font-size: var(--fs-sm);
}
</style>
