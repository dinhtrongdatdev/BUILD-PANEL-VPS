<script setup lang="ts">
import { computed } from 'vue'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import CopyValue from './CopyValue.vue'
import { goDsn, MARIADB_HOST, type Credentials } from './shared'

// The connection details right after a database was created or a password was
// changed. The server keeps no copy of the password, so this is the only time
// it can be read.
const props = defineProps<{ creds: Credentials | null }>()
const emit = defineEmits<{ close: [] }>()

const dsn = computed(() => {
  const c = props.creds
  return c && c.user && c.database ? goDsn(c.user, c.password, c.database, c.port) : ''
})
</script>

<template>
  <BaseModal :open="!!creds" :title="creds?.title ?? ''" size="md" :close-on-backdrop="false" @close="emit('close')">
    <template v-if="creds">
      <AlertBox v-if="creds.user" tone="warn">
        <strong>Mật khẩu chỉ hiển thị một lần.</strong> Panel không lưu lại nó: hãy sao chép vào cấu hình ứng dụng ngay
        bây giờ. Nếu quên, bạn chỉ có thể đặt mật khẩu mới.
      </AlertBox>
      <AlertBox v-else tone="info">
        Database được tạo không kèm user. Hãy cấp quyền cho một user có sẵn hoặc tạo lại kèm user.
      </AlertBox>

      <div class="creds">
        <CopyValue v-if="creds.database" label="Database" :value="creds.database" />
        <CopyValue v-if="creds.user" label="User" :value="creds.user" />
        <CopyValue v-if="creds.user" label="Mật khẩu" :value="creds.password" />
        <div class="creds-pair">
          <CopyValue label="Host" :value="MARIADB_HOST" />
          <CopyValue label="Port" :value="String(creds.port)" />
        </div>
        <CopyValue v-if="dsn" label="DSN cho Go (go-sql-driver/mysql)" :value="dsn" />
      </div>
    </template>
    <template #footer>
      <BaseButton variant="primary" data-autofocus @click="emit('close')">Tôi đã lưu lại</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.creds {
  display: grid;
  gap: 10px;
}
.creds-pair {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}
</style>
