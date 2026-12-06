<script setup lang="ts">
import { toast } from '../state/toast'
import { copyText, downloadText } from '../utils/clipboard'
import { dateTime, nowSec } from '../utils/format'
import AppIcon from './ui/AppIcon.vue'
import BaseButton from './ui/BaseButton.vue'

const props = defineProps<{ codes: string[]; account?: string }>()

async function copy(): Promise<void> {
  if (await copyText(props.codes.join('\n'))) toast.success('Đã sao chép mã khôi phục')
  else toast.error('Không sao chép được, hãy chép tay các mã này')
}

function download(): void {
  const lines = [
    'Mã khôi phục VPanel',
    props.account ? `Tài khoản: ${props.account}` : '',
    `Máy chủ: ${window.location.host}`,
    `Tạo lúc: ${dateTime(nowSec())}`,
    '',
    'Mỗi mã chỉ dùng được một lần. Hãy cất ở nơi an toàn.',
    '',
    ...props.codes,
    '',
  ].filter((line, i) => line !== '' || i > 1)
  downloadText('vpanel-ma-khoi-phuc.txt', lines.join('\r\n'))
}
</script>

<template>
  <div class="codes">
    <ol class="codes-list" aria-label="Mã khôi phục">
      <li v-for="c in codes" :key="c" class="codes-item">{{ c }}</li>
    </ol>
    <div class="codes-actions">
      <BaseButton size="sm" @click="copy">
        <template #icon><AppIcon name="copy" :size="14" /></template>
        Sao chép
      </BaseButton>
      <BaseButton size="sm" @click="download">
        <template #icon><AppIcon name="download" :size="14" /></template>
        Tải về .txt
      </BaseButton>
    </div>
  </div>
</template>

<style scoped>
.codes-list {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 6px 16px;
  margin: 0;
  padding: 12px 14px;
  list-style: none;
  background: var(--surface-2);
  border: 1px solid var(--border);
  border-radius: var(--radius);
}
.codes-item {
  font-family: var(--font-mono);
  font-size: var(--fs-md);
  letter-spacing: 0.02em;
  font-variant-numeric: tabular-nums;
  user-select: all;
}
.codes-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 10px;
}
@media (max-width: 360px) {
  .codes-list {
    grid-template-columns: 1fr;
  }
}
</style>
