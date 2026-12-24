<script setup lang="ts">
import { computed } from 'vue'
import { duration } from '../../utils/format'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'

// What opening a terminal means, before it is opened: a root shell, the
// limits it lives under and what is written to the audit log.
const props = defineProps<{
  open: boolean
  /** terminals open at once / closed after this many idle seconds */
  max: number
  idleSec: number
  /** terminals already open (all sessions) */
  openCount: number
  stepUp: boolean
}>()
const emit = defineEmits<{ close: []; confirm: [] }>()

const full = computed(() => props.openCount >= props.max)
</script>

<template>
  <BaseModal :open="open" title="Mở terminal root" size="md" @close="emit('close')">
    <p class="modal-text">
      Terminal chạy <strong>bash với quyền root</strong> trên VPS, giống như đăng nhập SSH bằng root: mọi lệnh đều có
      toàn quyền với máy chủ.
    </p>
    <ul class="points">
      <li>
        <strong>Tự đóng</strong> khi rời trang, khi đăng xuất panel, hoặc sau
        {{ duration(idleSec) }} không gõ phím và không có dữ liệu in ra.
      </li>
      <li>
        <strong>Tối đa {{ max }} phiên</strong> mở cùng lúc trên toàn panel. Lệnh muốn chạy tiếp sau khi đóng phiên
        hãy dùng <code>nohup</code>, <code>tmux</code> hoặc một tác vụ định kỳ.
      </li>
      <li>
        <strong>Ghi nhật ký</strong>: lúc mở và lúc đóng phiên (tài khoản, địa chỉ IP, lý do đóng) được ghi vào Nhật
        ký → Thao tác. Nội dung gõ vào không được lưu.
      </li>
      <li v-if="stepUp"><strong>Cần nhập lại mã 2FA</strong> nếu lần xác nhận gần nhất đã quá 15 phút.</li>
      <li>
        Sao chép: bôi đen rồi bấm <kbd>Ctrl</kbd>+<kbd>C</kbd> (hoặc <kbd>Ctrl</kbd>+<kbd>Shift</kbd>+<kbd>C</kbd>).
        Dán: <kbd>Ctrl</kbd>+<kbd>V</kbd>.
      </li>
    </ul>
    <AlertBox v-if="full" tone="warn">
      Đã có {{ openCount }}/{{ max }} phiên đang mở. Đóng bớt một phiên trong danh sách bên dưới rồi mở lại.
    </AlertBox>
    <template #footer>
      <BaseButton @click="emit('close')">Hủy</BaseButton>
      <BaseButton variant="primary" :disabled="full" @click="emit('confirm')">Mở terminal</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.points {
  display: grid;
  gap: 8px;
  margin: 12px 0;
  padding-left: 18px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.points strong {
  color: var(--text);
}
code,
kbd {
  padding: 0 4px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--surface-2);
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  color: var(--text);
}
</style>
