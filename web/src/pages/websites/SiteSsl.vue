<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../../api'
import type { Job, Site } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import { dateOnly, dateTime } from '../../utils/format'
import AppJobStrip from '../apps/AppJobStrip.vue'
import JobDialog from '../database/JobDialog.vue'
import DomainCheckList from './DomainCheckList.vue'
import type { DomainItem } from './form'
import { certState, covers, issuerText, isSslRunning, settingsOf, uncovered, wildcardOf } from './shared'
import SslIssueDialog from './SslIssueDialog.vue'
import SslUploadDialog from './SslUploadDialog.vue'

// The "SSL" tab: the certificate (who issued it, until when, which names,
// when the panel renews it, the last failure), getting one from Let's
// Encrypt or uploading one, removing it, and the HTTPS switches.
const props = withDefaults(
  defineProps<{
    site: Site
    now: number
    serverIps?: string[]
    /** open the Let's Encrypt dialog once (arrived from "Xin SSL miễn phí ngay") */
    autoIssue?: boolean
  }>(),
  { serverIps: () => [] },
)
const emit = defineEmits<{
  /** an action answered with the updated site */
  changed: [site: Site]
  /** something changed on the server that the answer did not carry (a job): read the site again */
  refresh: []
  /** the auto-open request was handled */
  consumed: []
}>()

const cert = computed(() => props.site.cert)
const st = computed(() => certState(cert.value, props.now))
const running = computed(() => isSslRunning(props.site))
const missing = computed(() => uncovered(props.site))
const isLe = computed(() => cert.value.mode === 'letsencrypt')
/** Let's Encrypt gives "*." names through DNS only, which the panel does not do */
const wildcard = computed(() => wildcardOf(props.site))
/** the DNS and port 80 requirements are worth showing */
const explain = computed(() => !st.value.has || !!cert.value.last_error || missing.value.length > 0)
const items = computed<DomainItem[]>(() =>
  props.site.domains.map((d) => ({ input: d, domain: d, error: '', converted: false })),
)

// ---- dialogs ----

const issuing = ref(false)
const uploading = ref(false)
/** a running job opened from the strip */
const shown = ref<Job | null>(null)

watch(
  () => props.autoIssue,
  (want) => {
    if (!want) return
    if (wildcard.value) uploading.value = true
    else if (!running.value) issuing.value = true
    emit('consumed')
  },
  { immediate: true },
)

function onUploaded(s: Site): void {
  uploading.value = false
  toast.success('Đã cài chứng chỉ, HTTPS đang hoạt động')
  emit('changed', s)
}

function onIssueFinished(j: Job): void {
  if (j.state === 'done') toast.success(`Đã cấp chứng chỉ SSL cho ${props.site.domains[0] ?? props.site.name}`)
  emit('refresh')
}

function closeJob(): void {
  shown.value = null
  emit('refresh')
}

// ---- remove ----

const removing = ref(false)

async function removeCert(): Promise<void> {
  if (removing.value) return
  const ok = await confirmDialog({
    title: 'Gỡ chứng chỉ SSL?',
    message:
      'Website quay về chỉ dùng HTTP; chuyển hướng sang HTTPS và HSTS cũng tắt.' +
      (props.site.hsts
        ? ' Trình duyệt đã ghi nhớ HSTS của website sẽ không mở được nó cho tới khi có chứng chỉ mới.'
        : '') +
      (isLe.value ? ' Panel thôi tự gia hạn.' : ''),
    confirmText: 'Gỡ chứng chỉ',
    danger: true,
  })
  if (!ok) return
  removing.value = true
  try {
    const r = await api.siteSsl(props.site.name, { mode: 'none' })
    if (r.site) emit('changed', r.site)
    else emit('refresh')
    toast.success('Đã gỡ chứng chỉ: website chỉ còn HTTP')
  } catch (e) {
    toastError(e)
  } finally {
    removing.value = false
  }
}

// ---- HTTPS switches ----

type Switch = 'force_https' | 'hsts'
const pending = ref<{ field: Switch; value: boolean } | null>(null)

function checked(field: Switch): boolean {
  return pending.value?.field === field ? pending.value.value : props.site[field]
}

async function toggle(field: Switch, e: Event): Promise<void> {
  const input = e.target as HTMLInputElement
  const want = input.checked
  if (pending.value) {
    input.checked = !want
    return
  }
  if (field === 'hsts' && want) {
    const ok = await confirmDialog({
      title: 'Bật HSTS?',
      message:
        'Trình duyệt đã vào website qua HTTPS sẽ ghi nhớ trong một năm: chỉ dùng HTTPS cho các tên miền này và từ chối HTTP, kể cả khi sau này bạn gỡ chứng chỉ hay chứng chỉ hết hạn. Chỉ bật khi chắc chắn website luôn có HTTPS.',
      confirmText: 'Bật HSTS',
    })
    if (!ok) {
      input.checked = false
      return
    }
  }
  pending.value = { field, value: want }
  try {
    const s = await api.updateSite(props.site.name, { ...settingsOf(props.site), [field]: want })
    emit('changed', s)
    if (field === 'force_https') {
      toast.success(want ? 'Đã bật chuyển hướng HTTP → HTTPS' : 'Đã tắt chuyển hướng sang HTTPS')
    } else {
      toast.success(want ? 'Đã bật HSTS' : 'Đã tắt HSTS (trình duyệt đã ghi nhớ vẫn giữ tới khi hết hạn)')
    }
  } catch (err) {
    input.checked = !want
    toastError(err)
  } finally {
    pending.value = null
  }
}
</script>

<template>
  <div class="stack">
    <AppJobStrip v-if="running && site.job" :job="site.job" @open="shown = site.job" />

    <BaseCard title="Chứng chỉ SSL">
      <template #actions>
        <BaseBadge v-if="st.has" :tone="st.tone">{{ st.left }}</BaseBadge>
        <BaseBadge v-else tone="neutral">Chưa có HTTPS</BaseBadge>
      </template>

      <div class="ssl">
        <div v-if="!st.has" class="nocert">
          <span class="nocert-icon" aria-hidden="true"><AppIcon name="lock" :size="22" /></span>
          <div class="nocert-text">
            <p class="nocert-title">Website chưa có chứng chỉ SSL</p>
            <p>
              Website đang chạy bằng HTTP: trình duyệt báo “Không bảo mật” và dữ liệu đi qua mạng không được mã hóa.
              {{
                wildcard
                  ? 'Tải lên chứng chỉ bạn đã có.'
                  : "Xin chứng chỉ Let's Encrypt miễn phí (panel tự gia hạn) hoặc tải lên chứng chỉ bạn đã có."
              }}
            </p>
          </div>
        </div>

        <dl v-else class="kv">
          <div>
            <dt>Cấp bởi</dt>
            <dd>
              {{ issuerText(cert) }}
              <BaseBadge v-if="cert.test" tone="warn" class="inline-badge">chứng chỉ thử</BaseBadge>
            </dd>
          </div>
          <div>
            <dt>Nguồn</dt>
            <dd>{{ isLe ? "Let's Encrypt, panel tự gia hạn" : 'Tải lên, không tự gia hạn' }}</dd>
          </div>
          <div>
            <dt>Hiệu lực</dt>
            <dd>
              {{ dateOnly(cert.not_before) }} – {{ dateOnly(cert.not_after) }}
              <span class="left" :class="`is-${st.tone}`">({{ st.left }})</span>
            </dd>
          </div>
          <div>
            <dt>Gia hạn</dt>
            <dd v-if="isLe">
              <template v-if="cert.renew_at">Tự động, dự kiến ngày {{ dateOnly(cert.renew_at) }}</template>
              <template v-else>Tự động (panel kiểm tra mỗi 6 giờ)</template>
            </dd>
            <dd v-else>Không tự gia hạn: tải lên chứng chỉ mới trước ngày {{ dateOnly(cert.not_after) }}</dd>
          </div>
          <div>
            <dt>Tên miền được bảo vệ</dt>
            <dd>
              <ul class="names">
                <li v-for="d in site.domains" :key="d" :class="covers(cert.domains, d) ? 'is-in' : 'is-out'">
                  <AppIcon :name="covers(cert.domains, d) ? 'check' : 'x-circle'" :size="13" />
                  <span>{{ d }}</span>
                  <span v-if="!covers(cert.domains, d)" class="sr-only">(chưa có trong chứng chỉ)</span>
                </li>
                <li v-for="d in cert.domains.filter((n) => !site.domains.includes(n))" :key="`c-${d}`" class="is-extra">
                  <AppIcon name="check" :size="13" />
                  <span>{{ d }}</span>
                </li>
              </ul>
            </dd>
          </div>
          <div v-if="cert.key_type">
            <dt>Khóa</dt>
            <dd>{{ cert.key_type }}</dd>
          </div>
          <div v-if="cert.email">
            <dt>Email Let's Encrypt</dt>
            <dd>{{ cert.email }}</dd>
          </div>
        </dl>

        <AlertBox v-if="st.has && st.days <= 0" tone="danger">
          Chứng chỉ đã hết hạn: trình duyệt chặn website với cảnh báo bảo mật.
          {{ isLe ? 'Bấm “Xin lại chứng chỉ”.' : "Tải lên chứng chỉ mới hoặc chuyển sang Let's Encrypt." }}
        </AlertBox>
        <AlertBox v-else-if="st.has && !isLe && st.tone !== 'ok'" tone="warn">
          Chứng chỉ tải lên sắp hết hạn ({{ st.expires }}) và panel không tự gia hạn nó: tải lên bản mới, hoặc chuyển
          sang Let's Encrypt để được gia hạn tự động.
        </AlertBox>
        <AlertBox v-if="cert.test" tone="warn">
          Chứng chỉ này do CA thử nghiệm cấp (không phải Let's Encrypt thật): trình duyệt sẽ không tin nó.
        </AlertBox>
        <AlertBox v-if="missing.length" tone="warn">
          Chứng chỉ chưa có {{ missing.join(', ') }}: mở các tên miền này bằng HTTPS sẽ bị cảnh báo.
          {{ isLe ? 'Bấm “Xin lại chứng chỉ” để cấp chứng chỉ mới cho mọi tên miền.' : '' }}
        </AlertBox>
        <AlertBox v-if="cert.last_error && !running" tone="danger">
          <p class="err-title">
            {{ st.has ? 'Lần gia hạn gần nhất thất bại' : 'Lần xin chứng chỉ gần nhất thất bại' }}
            <template v-if="cert.last_try">({{ dateTime(cert.last_try) }})</template>
          </p>
          <p class="err-text">{{ cert.last_error }}</p>
          <p v-if="st.has && isLe" class="err-text">
            Chứng chỉ hiện tại vẫn dùng được tới {{ st.expires }}; panel sẽ tự thử lại.
          </p>
        </AlertBox>

        <AlertBox v-if="wildcard" tone="info">
          Website có tên miền wildcard <code>{{ wildcard }}</code>: Let's Encrypt chỉ cấp loại này qua DNS, panel chưa hỗ
          trợ. Hãy tải lên chứng chỉ phủ cả <code>{{ wildcard }}</code>. Website chạy sau Cloudflare (đám mây cam): tạo
          chứng chỉ miễn phí ở Cloudflare → SSL/TLS → Origin Server → Create Certificate, hạn tới 15 năm, rồi bật chế độ
          SSL Full (strict).
        </AlertBox>

        <div v-else-if="explain" class="req">
          <p class="req-title">Để Let's Encrypt cấp được chứng chỉ (kiểm tra HTTP-01):</p>
          <ul class="req-list">
            <li>mọi tên miền của website trỏ về VPS này (bản ghi A/AAAA);</li>
            <li>
              port 80 mở từ Internet — tường lửa của panel mở sẵn, hãy kiểm tra cả tường lửa của nhà cung cấp VPS;
            </li>
            <li>nginx đang chạy. Chứng chỉ chỉ cấp cho tên miền, không cấp cho địa chỉ IP.</li>
          </ul>
          <DomainCheckList :items="items" :server-ips="serverIps" :delay="0" />
        </div>

        <div class="ssl-actions">
          <BaseButton
            v-if="!wildcard"
            :variant="!st.has || missing.length || cert.last_error || st.tone !== 'ok' ? 'primary' : 'secondary'"
            :disabled="running"
            @click="issuing = true"
          >
            <template #icon><AppIcon :name="isLe ? 'refresh' : 'lock'" :size="14" /></template>
            {{ isLe ? 'Xin lại chứng chỉ' : "Xin chứng chỉ Let's Encrypt" }}
          </BaseButton>
          <BaseButton :variant="wildcard ? 'primary' : 'secondary'" :disabled="running" @click="uploading = true">
            <template #icon><AppIcon name="upload" :size="14" /></template>
            Tải lên chứng chỉ
          </BaseButton>
          <BaseButton
            v-if="st.has"
            variant="ghost"
            class="remove"
            :loading="removing"
            :disabled="running"
            @click="removeCert"
          >
            <template #icon><AppIcon name="trash" :size="14" /></template>
            Gỡ chứng chỉ
          </BaseButton>
        </div>
      </div>
    </BaseCard>

    <BaseCard title="HTTPS" subtitle="Áp dụng khi website có chứng chỉ">
      <div class="switches">
        <label class="switch">
          <input
            type="checkbox"
            role="switch"
            :checked="checked('force_https')"
            :disabled="!st.has || !!pending"
            :aria-busy="pending?.field === 'force_https' || undefined"
            @change="toggle('force_https', $event)"
          />
          <span class="switch-track" aria-hidden="true"><span class="switch-thumb" /></span>
          <span class="switch-text">
            <span class="switch-label">Chuyển HTTP sang HTTPS</span>
            <span class="switch-hint">
              Mọi truy cập http:// được chuyển hướng sang https://. Riêng đường dẫn kiểm tra của Let's Encrypt vẫn qua
              HTTP để việc gia hạn không bị ảnh hưởng.
            </span>
          </span>
        </label>
        <label class="switch">
          <input
            type="checkbox"
            role="switch"
            :checked="checked('hsts')"
            :disabled="!st.has || !!pending"
            :aria-busy="pending?.field === 'hsts' || undefined"
            @change="toggle('hsts', $event)"
          />
          <span class="switch-track" aria-hidden="true"><span class="switch-thumb" /></span>
          <span class="switch-text">
            <span class="switch-label">HSTS</span>
            <span class="switch-hint">
              Trình duyệt ghi nhớ trong một năm: chỉ dùng HTTPS cho website và từ chối HTTP, kể cả khi chứng chỉ bị gỡ
              hay hết hạn. Chỉ bật khi chắc chắn website luôn có HTTPS.
            </span>
          </span>
        </label>
        <p v-if="!st.has" class="switch-note">
          <AppIcon name="info" :size="14" />
          <span>Xin hoặc tải lên chứng chỉ trước, rồi bật các tuỳ chọn này.</span>
        </p>
      </div>
    </BaseCard>

    <SslIssueDialog
      :open="issuing"
      :site="site"
      :server-ips="serverIps"
      @close="issuing = false"
      @started="emit('refresh')"
      @finished="onIssueFinished"
    />
    <SslUploadDialog :open="uploading" :site="site" @close="uploading = false" @saved="onUploaded" />
    <JobDialog :job="shown" @close="closeJob" @finished="emit('refresh')" />
  </div>
</template>

<style scoped>
.ssl {
  display: grid;
  gap: 14px;
}
.nocert {
  display: flex;
  align-items: flex-start;
  gap: 12px;
}
.nocert-icon {
  flex: none;
  display: grid;
  place-items: center;
  width: 40px;
  height: 40px;
  border-radius: var(--radius);
  background: var(--surface-2);
  color: var(--text-2);
}
.nocert-text {
  display: grid;
  gap: 2px;
  min-width: 0;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.nocert-title {
  font-size: var(--fs-md);
  font-weight: 600;
  color: var(--text);
}
.inline-badge {
  margin-left: 6px;
}
.left {
  margin-left: 4px;
  font-weight: 500;
}
.left.is-ok {
  color: var(--ok);
}
.left.is-warn {
  color: var(--warn);
}
.left.is-danger {
  color: var(--danger);
}
.names {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 12px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.names li {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
.names .is-in .icon,
.names .is-extra .icon {
  color: var(--ok);
}
.names .is-out {
  color: var(--danger);
}
.names .is-extra {
  color: var(--text-2);
}
.err-title {
  font-weight: 600;
}
.err-text {
  margin-top: 2px;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
.req {
  display: grid;
  gap: 8px;
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.req-title {
  font-weight: 500;
  color: var(--text);
}
.req-list {
  display: grid;
  gap: 2px;
  margin: 0;
  padding-left: 20px;
}
.ssl-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  padding-top: 14px;
  border-top: 1px solid var(--border);
}
.ssl-actions .remove {
  margin-left: auto;
  color: var(--danger);
}
.ssl-actions .remove:hover {
  background: var(--danger-soft);
  color: var(--danger);
}
.switches {
  display: grid;
  gap: 14px;
}
.switch-note {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.switch-note .icon {
  margin-top: 2px;
}
</style>
