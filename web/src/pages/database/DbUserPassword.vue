<script setup lang="ts">
import { ref } from 'vue'
import { api } from '../../api'
import { isHandled } from '../../api/http'
import AppIcon from '../../components/ui/AppIcon.vue'
import { toast, toastError } from '../../state/toast'
import { copyText } from '../../utils/clipboard'

// The stored password of a MariaDB user: masked, with "Hiện" and "Sao chép".
// The password is fetched from the server only when asked for (each read is
// in the audit log and may ask for the 2FA code), and forgotten when hidden.
const props = defineProps<{ user: string; saved: boolean }>()
const emit = defineEmits<{ change: [] }>()

const password = ref('')
const shown = ref(false)
const busy = ref(false)

async function fetchPassword(): Promise<string | null> {
  if (password.value) return password.value
  busy.value = true
  try {
    password.value = (await api.mariadbPasswordShow(props.user)).password
    return password.value
  } catch (e) {
    if (!isHandled(e)) toastError(e)
    return null
  } finally {
    busy.value = false
  }
}

async function toggle(): Promise<void> {
  if (busy.value) return
  if (shown.value) {
    shown.value = false
    password.value = ''
    return
  }
  if (await fetchPassword()) shown.value = true
}

async function copy(): Promise<void> {
  if (busy.value) return
  const pw = await fetchPassword()
  if (!shown.value) password.value = ''
  if (pw === null) return
  if (await copyText(pw)) toast.success(`Đã sao chép mật khẩu của ${props.user}`)
  else toast.error('Trình duyệt không cho sao chép. Hãy bấm Hiện rồi sao chép thủ công.')
}
</script>

<template>
  <div v-if="saved" class="upw">
    <code class="upw-value" :class="{ 'is-masked': !shown }">{{ shown ? password : '••••••••••••' }}</code>
    <button
      type="button"
      class="icon-btn icon-btn-sm"
      :aria-label="shown ? `Ẩn mật khẩu của ${user}` : `Hiện mật khẩu của ${user}`"
      :title="shown ? 'Ẩn' : 'Hiện'"
      :aria-pressed="shown"
      :disabled="busy"
      @click="toggle"
    >
      <AppIcon :name="shown ? 'eye-off' : 'eye'" :size="15" />
    </button>
    <button
      type="button"
      class="icon-btn icon-btn-sm"
      :aria-label="`Sao chép mật khẩu của ${user}`"
      title="Sao chép"
      :disabled="busy"
      @click="copy"
    >
      <AppIcon name="copy" :size="15" />
    </button>
  </div>
  <p v-else class="upw-none">
    Chưa lưu mật khẩu, hãy
    <button type="button" class="link-btn" @click="emit('change')">đổi mật khẩu</button>
    để panel lưu lại.
  </p>
</template>

<style scoped>
.upw {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
}
.upw-value {
  flex: 1;
  min-width: 0;
  max-width: 300px;
  padding: 3px 8px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--surface-2);
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  color: var(--text);
  overflow-wrap: anywhere;
  user-select: all;
}
.upw-value.is-masked {
  letter-spacing: 0.08em;
  color: var(--text-2);
  user-select: none;
}
.upw-none {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.link-btn {
  padding: 0;
  border: 0;
  background: none;
  color: var(--accent);
  font: inherit;
  text-decoration: underline;
  cursor: pointer;
}
</style>
