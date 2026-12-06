<script setup lang="ts">
import { confirmState, settleConfirm } from '../../state/confirm'
import BaseButton from './BaseButton.vue'
import BaseModal from './BaseModal.vue'
</script>

<!-- Single shared instance, mounted in App.vue; opened with confirmDialog(). -->
<template>
  <BaseModal :open="confirmState.open" :title="confirmState.options.title" @close="settleConfirm(false)">
    <p class="modal-text">{{ confirmState.options.message }}</p>
    <template #footer>
      <!-- A destructive confirm starts on "cancel" so Enter cannot trigger it by accident. -->
      <BaseButton :data-autofocus="confirmState.options.danger ? '' : undefined" @click="settleConfirm(false)">
        {{ confirmState.options.cancelText ?? 'Huỷ' }}
      </BaseButton>
      <BaseButton
        :variant="confirmState.options.danger ? 'danger' : 'primary'"
        :data-autofocus="confirmState.options.danger ? undefined : ''"
        @click="settleConfirm(true)"
      >
        {{ confirmState.options.confirmText ?? 'Xác nhận' }}
      </BaseButton>
    </template>
  </BaseModal>
</template>
