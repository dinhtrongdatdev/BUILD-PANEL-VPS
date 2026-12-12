<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Job, PmaStatus } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'

// Installing phpMyAdmin (mode "install": answers with a job) or changing how
// it is served (mode "settings": applied at once). Both ask for the PHP
// version, the port and, optionally, the addresses allowed in.
const props = defineProps<{ mode: 'install' | 'settings' | null; status: PmaStatus | null }>()
const emit = defineEmits<{ close: []; started: [job: Job]; saved: [status: PmaStatus] }>()

const php = ref('')
const port = ref('')
const allow = ref('')
const newPath = ref(false)
const busy = ref(false)
const error = ref('')
const portError = ref('')

const versions = computed(() => props.status?.php_versions ?? [])
const phpMax = computed(() => props.status?.php_max ?? '')

function newer(a: string, b: string): boolean {
  const [a1, a2] = a.split('.').map(Number)
  const [b1, b2] = b.split('.').map(Number)
  return a1 !== b1 ? a1 > b1 : a2 > b2
}

/** the newest installed version it supports officially, else the newest */
const suggested = computed(() => versions.value.find((v) => !phpMax.value || !newer(v, phpMax.value)) ?? versions.value[0] ?? '')
const beyond = computed(() => !!php.value && !!phpMax.value && newer(php.value, phpMax.value))

watch(
  () => props.mode,
  (m) => {
    if (!m) return
    const s = props.status
    if (m === 'settings' && s) {
      php.value = versions.value.includes(s.php) ? s.php : suggested.value
      port.value = String(s.port)
      allow.value = s.allow.join('\n')
    } else {
      php.value = suggested.value
      port.value = String(s?.default_port || 8090)
      allow.value = ''
    }
    newPath.value = false
    busy.value = false
    error.value = ''
    portError.value = ''
  },
)

const missing = computed(() => {
  const s = props.status
  const out: string[] = []
  if (s && !s.nginx) out.push('nginx')
  if (s && !s.mariadb) out.push('MariaDB')
  if (versions.value.length === 0) out.push('PHP')
  return out
})

async function submit(): Promise<void> {
  if (busy.value || !props.mode) return
  const p = Number(port.value)
  if (!Number.isInteger(p) || p < 1024 || p > 65535) {
    portError.value = 'Cổng phải là số từ 1024 đến 65535'
    return
  }
  const list = allow.value
    .split(/[\s,]+/)
    .map((x) => x.trim())
    .filter(Boolean)
  busy.value = true
  error.value = ''
  try {
    if (props.mode === 'install') {
      emit('started', (await api.pmaInstall({ php: php.value, port: p, allow: list })).job)
    } else {
      emit('saved', await api.pmaSettings({ php: php.value, port: p, allow: list, new_path: newPath.value }))
    }
  } catch (e) {
    if (isHandled(e)) return
    error.value = errorMessage(e)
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
    :open="!!mode"
    :title="mode === 'install' ? 'Cài phpMyAdmin' : 'Cài đặt phpMyAdmin'"
    size="md"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="close"
  >
    <form class="pform" novalidate @submit.prevent="submit">
      <template v-if="mode === 'install'">
        <p class="modal-text">Panel sẽ:</p>
        <ul class="will">
          <li>
            tải phpMyAdmin {{ status?.latest }} bản chính thức từ files.phpmyadmin.net, kiểm tra SHA-256 rồi đặt vào
            <code>/opt/vpanel-pma</code>;
          </li>
          <li>chạy một php-fpm riêng cho nó bằng bản PHP bạn chọn, trong sandbox như một website PHP;</li>
          <li>thêm một server nginx trên cổng riêng, HTTPS bằng chứng chỉ của panel, chỉ trả lời dưới một đường dẫn bí mật ngẫu nhiên.</li>
        </ul>
      </template>

      <AlertBox v-if="missing.length" tone="warn">
        Cần cài {{ missing.join(', ') }} trước.
        <RouterLink v-if="missing.includes('PHP')" :to="{ name: 'app-php' }">Cài PHP</RouterLink>
        <RouterLink v-else-if="missing.includes('nginx')" :to="{ name: 'apps' }">Mở Ứng dụng</RouterLink>
      </AlertBox>
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>

      <FormField
        v-slot="f"
        label="Phiên bản PHP"
        :hint="`phpMyAdmin ${status?.latest ?? ''} hỗ trợ chính thức tới PHP ${phpMax}. Panel tự bật mysqli và mbstring nếu còn tắt.`"
      >
        <select :id="f.id" v-model="php" class="input" :disabled="versions.length === 0" :aria-describedby="f.describedby">
          <option v-if="versions.length === 0" value="">Chưa cài PHP</option>
          <option v-for="v in versions" :key="v" :value="v">PHP {{ v }}</option>
        </select>
      </FormField>
      <AlertBox v-if="beyond" tone="warn">
        PHP {{ php }} mới hơn bản phpMyAdmin hỗ trợ chính thức ({{ phpMax }}): vẫn chạy được nhưng có thể gặp cảnh báo. Nên chọn
        PHP {{ phpMax }} hoặc cũ hơn nếu đã cài.
      </AlertBox>

      <FormField v-slot="f" label="Cổng" :error="portError" hint="Cổng riêng cho phpMyAdmin, khác cổng của panel và website.">
        <input
          :id="f.id"
          v-model="port"
          class="input is-mono port"
          inputmode="numeric"
          autocomplete="off"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @input="portError = ''"
        />
      </FormField>

      <FormField
        v-slot="f"
        label="Chỉ cho các IP này vào (không bắt buộc)"
        hint="Mỗi dòng một IP hoặc dải mạng (203.0.113.7, 198.51.100.0/24). Để trống thì mọi IP đều tới được trang đăng nhập."
      >
        <textarea
          :id="f.id"
          v-model="allow"
          class="input is-mono"
          rows="3"
          placeholder="203.0.113.7"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          :aria-describedby="f.describedby"
        />
      </FormField>

      <label v-if="mode === 'settings'" class="check">
        <input v-model="newPath" type="checkbox" :disabled="busy" />
        <span>Đổi đường dẫn bí mật (link cũ thôi dùng được)</span>
      </label>

      <p v-if="status?.firewall" class="modal-text note">{{ status.firewall }}</p>
      <p class="modal-text note">
        Đăng nhập phpMyAdmin bằng user của database (tạo ở bảng Database). User <code>root</code> của MariaDB không đăng
        nhập được qua phpMyAdmin.
      </p>
    </form>
    <template #footer>
      <BaseButton :disabled="busy" @click="close">Huỷ</BaseButton>
      <BaseButton variant="primary" :loading="busy" :disabled="missing.length > 0" @click="submit">
        {{ mode === 'install' ? 'Cài phpMyAdmin' : 'Lưu' }}
      </BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.pform {
  display: grid;
  gap: 14px;
}
.will {
  margin: -6px 0 0;
  padding-left: 20px;
  display: grid;
  gap: 4px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.pform code {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  color: var(--text);
}
.is-mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.port {
  max-width: 10em;
}
.note {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
</style>
