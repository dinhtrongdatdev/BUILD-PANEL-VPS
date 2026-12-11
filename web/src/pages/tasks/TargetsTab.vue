<script setup lang="ts">
import { onMounted, ref, shallowRef } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { BackupTarget, BackupTargetTest } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import CopyValue from '../database/CopyValue.vue'
import TargetDialog from './TargetDialog.vue'

// "Nơi lưu trữ": S3-compatible buckets and SFTP servers backups are copied to.
const targets = shallowRef<BackupTarget[] | null>(null)
const error = ref('')
const editing = shallowRef<BackupTarget | 'new' | null>(null)
const testing = ref(0)
const deleting = ref(0)
/** the result of the last test, shown in a dialog */
const result = shallowRef<{ target: BackupTarget; res: BackupTargetTest } | null>(null)

async function load(): Promise<void> {
  try {
    targets.value = await api.backupTargets()
    error.value = ''
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  }
}
onMounted(load)

function where(t: BackupTarget): string {
  if (t.kind === 's3') return `${t.endpoint.replace(/^https?:\/\//, '')} · ${t.bucket}${t.prefix ? '/' + t.prefix : ''}`
  return `${t.user}@${t.host}${t.port && t.port !== 22 ? ':' + t.port : ''} · ${t.dir}`
}

async function test(t: BackupTarget): Promise<void> {
  testing.value = t.id
  try {
    const res = await api.testBackupTarget(t.id)
    if (res.ok && !res.pinned) toast.success(`Kết nối tới ${t.name} tốt: ghi, đọc và xóa thử được`)
    else result.value = { target: t, res }
    void load()
  } catch (e) {
    toastError(e)
  } finally {
    testing.value = 0
  }
}

async function remove(t: BackupTarget): Promise<void> {
  const ok = await confirmDialog({
    title: `Xóa nơi lưu trữ ${t.name}?`,
    message: 'Panel thôi chép bản sao lưu lên đây. Các file đã chép lên vẫn còn đó, panel chỉ không quản lý chúng nữa.',
    confirmText: 'Xóa',
    danger: true,
  })
  if (!ok) return
  deleting.value = t.id
  try {
    await api.deleteBackupTarget(t.id)
    toast.success(`Đã xóa ${t.name}`)
    void load()
  } catch (e) {
    toastError(e)
  } finally {
    deleting.value = 0
  }
}

function onSaved(t: BackupTarget, isNew: boolean): void {
  editing.value = null
  toast.success(isNew ? `Đã thêm ${t.name}: hãy bấm Kiểm tra` : `Đã lưu ${t.name}`)
  void load()
}
</script>

<template>
  <section class="card" aria-labelledby="tg-title">
    <header class="card-head">
      <div>
        <h2 id="tg-title" class="card-title">Nơi lưu trữ</h2>
        <p class="card-sub">
          Bản sao lưu được chép thêm ra khỏi VPS: S3 và dịch vụ tương thích (AWS, Cloudflare R2, Backblaze B2, Wasabi,
          MinIO…) hoặc một máy chủ khác qua SFTP. Thêm và sửa cần nhập lại mã 2FA.
        </p>
      </div>
      <BaseButton variant="primary" size="sm" @click="editing = 'new'">
        <template #icon><AppIcon name="plus" :size="14" /></template>
        Thêm nơi lưu trữ
      </BaseButton>
    </header>

    <EmptyState v-if="!targets && error" icon="alert" title="Không tải được danh sách">{{ error }}</EmptyState>
    <EmptyState v-else-if="targets && targets.length === 0" icon="archive" title="Chưa có nơi lưu trữ nào">
      Một bản sao lưu chỉ nằm trên chính VPS sẽ mất cùng VPS. Thêm một bucket S3 hoặc máy chủ SFTP để giữ bản sao ở nơi
      khác.
    </EmptyState>
    <div v-else class="table-wrap">
      <table class="table" role="table" aria-label="Danh sách nơi lưu trữ">
        <thead role="rowgroup">
          <tr role="row">
            <th role="columnheader" scope="col">Tên</th>
            <th role="columnheader" scope="col">Loại</th>
            <th role="columnheader" scope="col">Ở đâu</th>
            <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
          </tr>
        </thead>
        <tbody role="rowgroup">
          <template v-if="targets">
            <tr v-for="t in targets" :key="t.id" role="row">
              <td role="cell" class="is-name">
                <strong>{{ t.name }}</strong>
                <span v-if="t.kind === 'sftp' && !t.host_fingerprint" class="cell-sub warn">Chưa kiểm tra kết nối</span>
              </td>
              <td role="cell"><BaseBadge :tone="t.kind === 's3' ? 'accent' : 'neutral'">{{ t.kind === 's3' ? 'S3' : 'SFTP' }}</BaseBadge></td>
              <td role="cell" class="is-mono where">{{ where(t) }}</td>
              <td role="cell" class="is-action">
                <div class="actions">
                  <BaseButton size="sm" :loading="testing === t.id" @click="test(t)">Kiểm tra</BaseButton>
                  <BaseButton size="sm" variant="ghost" :aria-label="`Sửa ${t.name}`" title="Sửa" @click="editing = t">
                    <template #icon><AppIcon name="edit" :size="14" /></template>
                  </BaseButton>
                  <BaseButton
                    size="sm"
                    variant="ghost"
                    :loading="deleting === t.id"
                    :aria-label="`Xóa ${t.name}`"
                    title="Xóa"
                    @click="remove(t)"
                  >
                    <template #icon><AppIcon name="trash" :size="14" /></template>
                  </BaseButton>
                </div>
              </td>
            </tr>
          </template>
          <SkeletonRows v-else :cols="4" :rows="2" />
        </tbody>
      </table>
    </div>

    <TargetDialog
      :open="editing !== null"
      :target="editing === 'new' ? null : editing"
      @close="editing = null"
      @saved="onSaved($event, editing === 'new')"
    />

    <BaseModal :open="!!result" :title="`Kiểm tra ${result?.target.name ?? ''}`" size="md" @close="result = null">
      <div v-if="result" class="res">
        <AlertBox v-if="result.res.ok" tone="ok">Ghi, đọc danh sách và xóa thử đều được.</AlertBox>
        <AlertBox v-else tone="danger">{{ result.res.error }}</AlertBox>
        <template v-if="result.res.pinned">
          <p class="modal-text">
            Lần đầu kết nối, panel đã ghi nhớ khóa của máy chủ SFTP. Hãy so vân tay dưới đây với máy chủ (lệnh
            <code>ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub</code> trên đó). Từ nay, khóa khác đi sẽ bị từ chối.
          </p>
          <CopyValue label="Vân tay khóa máy chủ" :value="result.res.host_fingerprint" />
        </template>
        <template v-if="!result.res.ok && result.target.auth === 'key' && result.target.public_key">
          <p class="modal-text">Nếu chưa làm, hãy thêm khóa công khai này vào <code>~/.ssh/authorized_keys</code> của user trên máy chủ SFTP:</p>
          <CopyValue label="Khóa công khai" :value="result.target.public_key" />
        </template>
      </div>
      <template #footer>
        <BaseButton variant="primary" @click="result = null">Đóng</BaseButton>
      </template>
    </BaseModal>
  </section>
</template>

<style scoped>
.card-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 16px;
  border-bottom: 1px solid var(--border);
}
.card-title {
  font-size: var(--fs-md);
  font-weight: 600;
}
.card-sub {
  margin-top: 2px;
  max-width: 70ch;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.is-mono {
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
}
.where {
  overflow-wrap: anywhere;
}
.warn {
  display: block;
  color: var(--warn);
}
.actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 6px;
}
.res {
  display: grid;
  gap: 12px;
}
code {
  font-size: var(--fs-xs);
}
</style>
