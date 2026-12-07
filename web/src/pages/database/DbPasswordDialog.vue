<script setup lang="ts">
import { ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { MariaDBPasswordResp } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { generatePassword } from './shared'

// "Đổi mật khẩu" of a MariaDB user. Empty = the server generates one.
const props = defineProps<{ user: string | null }>()
const emit = defineEmits<{ close: []; changed: [resp: MariaDBPasswordResp] }>()

const password = ref('')
const show = ref(false)
const busy = ref(false)
const error = ref('')

watch(
  () => props.user,
  (u) => {
    if (!u) return
    password.value = ''
    show.value = false
    busy.value = false
    error.value = ''
  },
)

function generate(): void {
  password.value = generatePassword()
  show.value = true
}

async function submit(): Promise<void> {
  const user = props.user
  if (!user || busy.value) return
  busy.value = true
  error.value = ''
  try {
    emit('changed', await api.mariadbPassword(user, password.value))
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
    :open="!!user"
    :title="`Đổi mật khẩu user ${user ?? ''}`"
    size="md"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="close"
  >
    <form class="pwform" novalidate @submit.prevent="submit">
      <p class="modal-text">
        Mật khẩu cũ hết hiệu lực ngay. Nhớ cập nhật cấu hình của mọi ứng dụng đang dùng user
        <code>{{ user }}</code> rồi khởi động lại chúng.
      </p>
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <FormField v-slot="f" label="Mật khẩu mới" hint="Để trống thì panel tự sinh một mật khẩu mạnh.">
        <div class="pw">
          <input
            :id="f.id"
            v-model="password"
            class="input is-mono"
            :type="show ? 'text' : 'password'"
            placeholder="tự sinh"
            autocomplete="new-password"
            autocapitalize="none"
            spellcheck="false"
            :aria-describedby="f.describedby"
          />
          <button
            type="button"
            class="icon-btn"
            :aria-label="show ? 'Ẩn mật khẩu' : 'Hiện mật khẩu'"
            :title="show ? 'Ẩn' : 'Hiện'"
            :aria-pressed="show"
            @click="show = !show"
          >
            <AppIcon :name="show ? 'eye-off' : 'eye'" />
          </button>
          <BaseButton @click="generate">
            <template #icon><AppIcon name="key" :size="14" /></template>
            Sinh mật khẩu
          </BaseButton>
        </div>
      </FormField>
    </form>
    <template #footer>
      <BaseButton :disabled="busy" @click="close">Huỷ</BaseButton>
      <BaseButton variant="primary" :loading="busy" @click="submit">Đổi mật khẩu</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.pwform {
  display: grid;
  gap: 14px;
}
.modal-text code {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  color: var(--text);
}
.is-mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.pw {
  display: flex;
  align-items: center;
  gap: 6px;
}
.pw .input {
  flex: 1;
  min-width: 0;
}
</style>
