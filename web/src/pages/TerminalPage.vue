<script setup lang="ts">
import { computed, nextTick, ref, shallowRef } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { TermListResp, TermSession } from '../api/types'
import AlertBox from '../components/ui/AlertBox.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import { useNow } from '../composables/useNow'
import { usePolling } from '../composables/usePolling'
import { confirmDialog } from '../state/confirm'
import { session } from '../state/session'
import { toast, toastError } from '../state/toast'
import { clock, duration, timeAgo } from '../utils/format'
import TermOpenDialog from './terminal/TermOpenDialog.vue'
import TerminalView, { type TermStatus } from './terminal/TerminalView.vue'

// "Terminal": a root shell on the VPS in the browser. The page holds at most
// one terminal; the table lists every open one (other tabs, other devices)
// so a forgotten one can be closed from here.

const list = shallowRef<TermListResp | null>(null)
const error = ref('')
const now = useNow(15_000)
const closing = ref(new Set<string>())

const poll = usePolling(async (signal) => {
  try {
    list.value = await api.terminalSessions({ signal })
    error.value = ''
  } catch (e) {
    if (isHandled(e)) return
    if (!list.value) error.value = errorMessage(e)
  }
}, 5000)

const opening = ref(false)
/** the terminal has been started on this page (the view stays mounted after it closes) */
const started = ref(false)
const status = ref<TermStatus>('idle')
const detail = ref('')
const view = ref<InstanceType<typeof TerminalView> | null>(null)
const maximized = ref(false)

const supported = computed(() => list.value?.supported !== false)
const sessions = computed<TermSession[]>(() => list.value?.sessions ?? [])
const live = computed(() => status.value === 'open' || status.value === 'connecting')

function onStatus(s: TermStatus, d: string): void {
  status.value = s
  detail.value = d
  if (s === 'open' || s === 'closed') poll.refresh()
  if (s === 'closed') maximized.value = false
}

async function start(): Promise<void> {
  opening.value = false
  started.value = true
  await nextTick()
  view.value?.connect()
}

function reopen(): void {
  view.value?.connect()
}

async function closeMine(): Promise<void> {
  view.value?.disconnect()
  status.value = 'closed'
  detail.value = 'Bạn đã đóng phiên'
  maximized.value = false
  poll.refresh()
}

async function closeSession(s: TermSession): Promise<void> {
  const mine = s.id === view.value?.sessionId
  const ok = await confirmDialog({
    title: `Đóng phiên terminal ${s.id}?`,
    message: mine
      ? 'Đây là phiên đang mở trên trang này. Shell và mọi lệnh đang chạy trong nó sẽ bị dừng.'
      : `Phiên mở từ ${s.ip} lúc ${clock(s.started)}. Shell và mọi lệnh đang chạy trong nó sẽ bị dừng; người đang dùng sẽ thấy phiên bị đóng.`,
    confirmText: 'Đóng phiên',
    danger: true,
  })
  if (!ok || closing.value.has(s.id)) return
  closing.value = new Set(closing.value).add(s.id)
  try {
    await api.closeTerminal(s.id)
    toast.success(`Đã đóng phiên ${s.id}`)
  } catch (e) {
    toastError(e)
  } finally {
    const next = new Set(closing.value)
    next.delete(s.id)
    closing.value = next
    poll.refresh()
  }
}

async function toggleMax(): Promise<void> {
  maximized.value = !maximized.value
  await nextTick()
  view.value?.refit()
  view.value?.focus()
}

const statusText = computed(() => {
  switch (status.value) {
    case 'connecting':
      return detail.value || 'Đang kết nối…'
    case 'open':
      return 'Đang mở'
    case 'closed':
      return 'Đã đóng'
    default:
      return ''
  }
})
const statusTone = computed(() => (status.value === 'open' ? 'ok' : status.value === 'connecting' ? 'accent' : 'neutral'))

// Leaving the page closes the terminal: say so first.
onBeforeRouteLeave(async () => {
  if (!live.value) return true
  return confirmDialog({
    title: 'Rời trang sẽ đóng terminal',
    message: 'Shell và các lệnh đang chạy trong phiên này sẽ bị dừng (trừ lệnh chạy bằng nohup, tmux…).',
    confirmText: 'Rời trang',
    danger: true,
  })
})
</script>

<template>
  <div class="page">
    <PageHeader
      title="Terminal"
      description="Dòng lệnh root của VPS ngay trên trình duyệt, không cần SSH. Mỗi lần mở và đóng phiên được ghi vào nhật ký thao tác."
    >
      <BaseButton v-if="!started && supported" variant="primary" @click="opening = true">
        <template #icon><AppIcon name="terminal" :size="14" /></template>
        Mở terminal
      </BaseButton>
    </PageHeader>

    <AlertBox v-if="!supported" tone="warn" class="page-alert">
      Panel đang chạy ở chế độ phát triển hoặc trên hệ điều hành không phải Linux nên không mở được terminal.
    </AlertBox>

    <!-- the terminal -->
    <section v-if="started" class="card term-card" :class="{ 'is-max': maximized }" aria-label="Terminal">
      <header class="term-bar">
        <div class="term-title">
          <AppIcon name="terminal" :size="16" />
          <span class="is-mono">root@{{ session.user?.hostname || 'vps' }}</span>
          <BaseBadge :tone="statusTone">{{ statusText }}</BaseBadge>
          <span v-if="status === 'closed' && detail" class="term-why">{{ detail }}</span>
        </div>
        <div class="term-actions">
          <template v-if="live">
            <BaseButton size="sm" variant="ghost" title="Sao chép đoạn đã bôi đen" @click="view?.copy()">
              <template #icon><AppIcon name="copy" :size="14" /></template>
              <span class="btn-label">Sao chép</span>
            </BaseButton>
            <BaseButton size="sm" variant="ghost" title="Dán từ clipboard" @click="view?.paste()">
              <template #icon><AppIcon name="paste" :size="14" /></template>
              <span class="btn-label">Dán</span>
            </BaseButton>
            <BaseButton size="sm" variant="ghost" :title="maximized ? 'Thu nhỏ' : 'Phóng to'" @click="toggleMax">
              <template #icon><AppIcon :name="maximized ? 'minimize' : 'maximize'" :size="14" /></template>
              <span class="btn-label">{{ maximized ? 'Thu nhỏ' : 'Phóng to' }}</span>
            </BaseButton>
            <BaseButton size="sm" variant="danger" @click="closeMine">
              <template #icon><AppIcon name="close" :size="14" /></template>
              <span class="btn-label">Đóng phiên</span>
            </BaseButton>
          </template>
          <BaseButton v-else-if="status === 'closed'" size="sm" variant="primary" @click="reopen">
            <template #icon><AppIcon name="refresh" :size="14" /></template>
            Mở phiên mới
          </BaseButton>
        </div>
      </header>
      <div class="term-body">
        <TerminalView ref="view" @status="onStatus" />
      </div>
    </section>

    <section v-else-if="supported" class="card intro" aria-labelledby="intro-title">
      <AppIcon name="terminal" :size="28" />
      <h2 id="intro-title" class="empty-title">Chạy lệnh trên VPS từ trình duyệt</h2>
      <p class="empty-desc">
        Mở một shell root để cài gói, xem log, khởi động lại dịch vụ… như khi SSH vào máy chủ. Phiên tự đóng khi rời
        trang hoặc để yên {{ duration(list?.idle_sec ?? 1800) }}.
      </p>
      <div class="empty-actions">
        <BaseButton variant="primary" @click="opening = true">
          <template #icon><AppIcon name="terminal" :size="14" /></template>
          Mở terminal
        </BaseButton>
      </div>
    </section>

    <!-- every open terminal -->
    <section class="card" aria-labelledby="sess-title">
      <header class="card-head">
        <div>
          <h2 id="sess-title" class="card-title">Phiên đang mở</h2>
          <p class="card-sub">
            Tối đa {{ list?.max ?? 3 }} phiên cùng lúc. Phiên mở ở thẻ hoặc máy khác cũng hiện ở đây và có thể đóng
            từ xa.
          </p>
        </div>
      </header>
      <EmptyState v-if="!list && error" icon="alert" title="Không tải được danh sách phiên">
        {{ error }}
        <template #actions>
          <BaseButton @click="poll.refresh()">Thử lại</BaseButton>
        </template>
      </EmptyState>
      <p v-else-if="list && sessions.length === 0" class="none">Không có phiên terminal nào đang mở.</p>
      <div v-else-if="list" class="table-wrap">
        <table class="table ttable" role="table">
          <thead role="rowgroup">
            <tr role="row">
              <th role="columnheader" scope="col">Phiên</th>
              <th role="columnheader" scope="col">Người mở</th>
              <th role="columnheader" scope="col">Địa chỉ IP</th>
              <th role="columnheader" scope="col">Bắt đầu</th>
              <th role="columnheader" scope="col">Hoạt động gần nhất</th>
              <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
            </tr>
          </thead>
          <tbody role="rowgroup">
            <tr v-for="s in sessions" :key="s.id" role="row">
              <td role="cell" class="is-name">
                <span class="is-mono">{{ s.id }}</span>
                <BaseBadge v-if="s.id === view?.sessionId" tone="accent">trang này</BaseBadge>
                <BaseBadge v-else-if="s.mine" tone="neutral">phiên đăng nhập này</BaseBadge>
                <span class="cell-sub">shell: {{ s.shell }}</span>
              </td>
              <td role="cell" data-label="Người mở">{{ s.user }}</td>
              <td role="cell" class="is-mono" data-label="Địa chỉ IP">{{ s.ip }}</td>
              <td role="cell" class="is-nowrap" data-label="Bắt đầu">
                {{ clock(s.started) }}
                <span class="cell-sub">{{ timeAgo(s.started, now) }}</span>
              </td>
              <td role="cell" class="is-nowrap" data-label="Hoạt động gần nhất">{{ timeAgo(s.last_active, now) }}</td>
              <td role="cell" class="is-action">
                <BaseButton size="sm" variant="danger" :loading="closing.has(s.id)" @click="closeSession(s)">
                  <template #icon><AppIcon name="close" :size="14" /></template>
                  <span class="btn-label">Đóng</span>
                </BaseButton>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <TermOpenDialog
      :open="opening"
      :max="list?.max ?? 3"
      :idle-sec="list?.idle_sec ?? 1800"
      :open-count="sessions.length"
      :step-up="!!session.user?.step_up"
      @close="opening = false"
      @confirm="start"
    />
  </div>
</template>

<style scoped>
.page-alert {
  margin-bottom: 16px;
}
.page > .card + .card {
  margin-top: 16px;
}
.intro {
  display: grid;
  justify-items: center;
  gap: 6px;
  padding: 32px 20px;
  color: var(--text-3);
  text-align: center;
}
.intro .empty-desc {
  max-width: 62ch;
}

.term-card {
  display: flex;
  flex-direction: column;
  overflow: hidden;
}
.term-card.is-max {
  position: fixed;
  inset: 0;
  z-index: 60;
  margin: 0 !important;
  border-radius: 0;
}
.term-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
  padding: 8px 12px;
  border-bottom: 1px solid var(--border);
}
.term-title {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  min-width: 0;
  font-size: var(--fs-sm);
}
.term-why {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.term-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.term-body {
  height: max(360px, 62vh);
  min-height: 0;
}
.term-card.is-max .term-body {
  flex: 1;
  height: auto;
}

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
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.none {
  padding: 16px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.ttable .is-name {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 8px;
}
.ttable .is-name .cell-sub {
  flex-basis: 100%;
}
.cell-sub {
  display: block;
  font-size: var(--fs-xs);
  color: var(--text-2);
}

@container page (max-width: 760px) {
  .ttable,
  .ttable tbody,
  .ttable td {
    display: block;
  }
  .ttable thead {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
  }
  .ttable tbody tr {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 10px 12px;
    padding: 14px 16px;
    border-bottom: 1px solid var(--border);
  }
  .ttable tbody tr:last-child {
    border-bottom: 0;
  }
  .ttable td,
  .ttable td:first-child,
  .ttable td:last-child {
    width: auto;
    padding: 0;
    border: 0;
    text-align: left;
  }
  .ttable td[data-label]::before {
    content: attr(data-label);
    display: block;
    font-family: var(--font-sans);
    font-size: var(--fs-xs);
    color: var(--text-2);
  }
  .ttable .is-name,
  .ttable .is-action {
    grid-column: 1 / -1;
  }
  .term-body {
    height: max(320px, 55vh);
  }
}
</style>
