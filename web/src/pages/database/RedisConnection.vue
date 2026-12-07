<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../../api'
import type { RedisStatus } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import CopyValue from './CopyValue.vue'

// "Kết nối từ ứng dụng": the address and password apps connect to Redis with,
// and the password rotation. Shared by the Redis tab of "Cơ sở dữ liệu" and
// the overview of the Redis app.
const props = withDefaults(defineProps<{ status: RedisStatus; title?: string }>(), { title: 'Kết nối từ ứng dụng' })
const emit = defineEmits<{ updated: [status: RedisStatus] }>()

const addr = computed(() => props.status.listen || '127.0.0.1:6379')
const rotating = ref(false)

async function rotate(): Promise<void> {
  if (rotating.value) return
  const ok = await confirmDialog({
    title: 'Đổi mật khẩu Redis?',
    message:
      'Panel sinh mật khẩu mới và Redis dùng nó ngay. Các ứng dụng đang dùng mật khẩu cũ sẽ không kết nối được cho tới khi bạn cập nhật cấu hình của chúng.',
    confirmText: 'Đổi mật khẩu',
  })
  if (!ok) return
  const s = props.status
  rotating.value = true
  try {
    // A rotation keeps the saved memory settings as they are.
    emit(
      'updated',
      await api.redisSettings({
        password_enabled: true,
        new_password: true,
        maxmemory_mb: s.maxmemory_mb,
        policy: s.policy,
      }),
    )
    toast.success('Đã đổi mật khẩu Redis')
  } catch (e) {
    toastError(e)
  } finally {
    rotating.value = false
  }
}
</script>

<template>
  <BaseCard :title="title">
    <template #actions>
      <BaseButton size="sm" :loading="rotating" :disabled="!status.password_enabled" @click="rotate">
        <template #icon><AppIcon name="key" :size="14" /></template>
        Đổi mật khẩu
      </BaseButton>
    </template>
    <div class="conn">
      <CopyValue v-if="status.password_enabled" label="Mật khẩu" :value="status.password" secret />
      <AlertBox v-else tone="warn">
        Redis đang không yêu cầu mật khẩu: mọi chương trình trên VPS này đều đọc và ghi được dữ liệu.
      </AlertBox>
      <p class="conn-hint">Đặt trong cấu hình (ví dụ tệp <code>.env</code>) của ứng dụng:</p>
      <CopyValue label="REDIS_ADDR" :value="`REDIS_ADDR=${addr}`" />
      <CopyValue
        v-if="status.password_enabled"
        label="REDIS_PASSWORD"
        :value="`REDIS_PASSWORD=${status.password}`"
        display="REDIS_PASSWORD=••••••••••••"
        secret
      />
    </div>
  </BaseCard>
</template>

<style scoped>
.conn {
  display: grid;
  gap: 10px;
}
.conn-hint {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.conn-hint code {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
</style>
