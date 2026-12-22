<script setup lang="ts">
import { computed } from 'vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import { bytes, pct } from '../../utils/format'
import { shownPath } from './paths'
import UploadConflictDialog from './UploadConflictDialog.vue'
import { clearFinished, dismiss, keepBoth, overwrite, overwriteAll, retry, skip, uploads, type UploadItem } from './uploads'

// The upload queue: one line per file with its progress, and the question
// "replace?" for names that are already taken.
const active = computed(() => uploads.filter((u) => u.status === 'queued' || u.status === 'uploading').length)
const waitingOverwrite = computed(() => uploads.filter((u) => u.status === 'exists').length)
const finished = computed(() => uploads.length - active.value)

function percent(u: UploadItem): number {
  return u.total > 0 ? Math.min(100, (u.sent / u.total) * 100) : u.status === 'done' ? 100 : 0
}

function note(u: UploadItem): string {
  switch (u.status) {
    case 'queued':
      return 'Đang chờ'
    case 'uploading':
      return u.sent >= u.total && u.total > 0 ? 'Đang ghi trên máy chủ…' : `${bytes(u.sent)} / ${bytes(u.total)} · ${pct(percent(u))}`
    case 'done':
      return `Xong · ${bytes(u.total)}`
    case 'exists':
      return 'Đã có tệp cùng tên trong thư mục này'
    case 'cancelled':
      return 'Đã huỷ'
    default:
      return u.error || 'Lỗi'
  }
}
</script>

<template>
  <section v-if="uploads.length" class="card queue" aria-label="Hàng chờ tải lên">
    <header class="queue-head">
      <h2 class="queue-title">
        <AppIcon name="upload" :size="14" />
        {{ active ? `Đang tải lên ${active} tệp` : 'Tải lên' }}
      </h2>
      <div class="queue-tools">
        <BaseButton v-if="waitingOverwrite > 1" size="sm" @click="overwriteAll">Ghi đè tất cả</BaseButton>
        <BaseButton v-if="finished" size="sm" variant="ghost" @click="clearFinished">Dọn danh sách</BaseButton>
      </div>
    </header>
    <ul class="queue-list">
      <li v-for="u in uploads" :key="u.id" class="queue-item" :class="`is-${u.status}`">
        <div class="queue-line">
          <span class="queue-name">{{ u.name }}</span>
          <span class="queue-dir">→ {{ shownPath(u.dir) }}</span>
        </div>
        <div
          v-if="u.status === 'uploading'"
          class="queue-bar"
          role="progressbar"
          :aria-label="`Tải lên ${u.name}`"
          aria-valuemin="0"
          aria-valuemax="100"
          :aria-valuenow="Math.round(percent(u))"
        >
          <div class="queue-fill" :style="{ width: `${percent(u)}%` }" />
        </div>
        <div class="queue-line">
          <span class="queue-note" :role="u.status === 'error' || u.status === 'exists' ? 'alert' : undefined">
            {{ note(u) }}
          </span>
          <span class="queue-actions">
            <template v-if="u.status === 'exists'">
              <BaseButton size="sm" @click="overwrite(u.id)">Ghi đè</BaseButton>
              <BaseButton size="sm" @click="keepBoth(u.id)">Giữ cả hai</BaseButton>
              <BaseButton size="sm" variant="ghost" @click="skip(u.id)">Bỏ qua</BaseButton>
            </template>
            <BaseButton v-else-if="u.status === 'error' || u.status === 'cancelled'" size="sm" @click="retry(u.id)">
              Thử lại
            </BaseButton>
            <button
              v-if="u.status !== 'exists'"
              type="button"
              class="icon-btn icon-btn-sm"
              :aria-label="u.status === 'uploading' ? `Huỷ tải lên ${u.name}` : `Bỏ ${u.name} khỏi danh sách`"
              :title="u.status === 'uploading' ? 'Huỷ' : 'Bỏ khỏi danh sách'"
              @click="dismiss(u.id)"
            >
              <AppIcon name="close" :size="14" />
            </button>
          </span>
        </div>
      </li>
    </ul>
    <UploadConflictDialog />
  </section>
</template>

<style scoped>
.queue {
  margin-bottom: 16px;
}
.queue-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 8px 12px 8px 16px;
  border-bottom: 1px solid var(--border);
}
.queue-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: var(--fs-sm);
  font-weight: 600;
}
.queue-tools {
  display: flex;
  gap: 6px;
}
.queue-list {
  max-height: 232px;
  margin: 0;
  padding: 0;
  overflow-y: auto;
  list-style: none;
}
.queue-item {
  display: grid;
  gap: 4px;
  padding: 8px 12px 8px 16px;
  border-bottom: 1px solid var(--border);
}
.queue-item:last-child {
  border-bottom: 0;
}
.queue-line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 2px 12px;
  min-width: 0;
}
.queue-name {
  min-width: 0;
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  font-weight: 600;
  overflow-wrap: anywhere;
}
.queue-dir,
.queue-note {
  font-size: var(--fs-xs);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}
.is-error .queue-note {
  color: var(--danger);
}
.is-exists .queue-note {
  color: var(--warn);
}
.is-done .queue-note {
  color: var(--ok);
}
.queue-actions {
  display: flex;
  align-items: center;
  gap: 4px;
  margin-left: auto;
}
.queue-bar {
  height: 6px;
  border-radius: 3px;
  background: color-mix(in srgb, var(--meter-ok) 17%, var(--surface));
  overflow: hidden;
}
.queue-fill {
  height: 100%;
  border-radius: 3px;
  background: var(--meter-ok);
  transition: width 0.2s ease;
}
</style>
