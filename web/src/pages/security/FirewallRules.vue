<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, shallowRef, useId, watch } from 'vue'
import { api } from '../../api'
import { ApiError, errorMessage, isHandled } from '../../api/http'
import type { FirewallRule, FirewallRules, FirewallRulesSet } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { useNow } from '../../composables/useNow'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import AddressList from './AddressList.vue'
import ExtraRuleDialog from './ExtraRuleDialog.vue'
import { coveringEntry, displayPrefix } from './net'
import { cautions, lockouts, portLabel, sameRule, setKey, toSet, validPort } from './rules'

// The firewall tab: the editable policy, a card per question. Edits stay local until "Áp dụng"
// sends the whole set. A change is live at once but rolls back by itself
// unless it is confirmed before `pending_until`: the banner above the card
// counts down and offers Xác nhận / Hoàn tác (also when the page is opened
// while a change is pending). When the time is up the rules are read again.

const emit = defineEmits<{
  /** the applied rules changed (applied, confirmed, rolled back): the open ports may differ */
  changed: []
  loaded: [rules: FirewallRules]
}>()

/** how long a check waits once the countdown is over, then between checks while still pending */
const EXPIRED_FIRST_MS = 1500
const EXPIRED_AGAIN_MS = 5000
/** after a lost connection on apply: how often to look whether the panel is reachable again */
const LOST_RETRY_MS = 15000

const rules = shallowRef<FirewallRules | null>(null)
const loadError = ref('')
const draft = reactive<FirewallRulesSet>({ web_ports: [], ssh_rate_limit: true, panel_allow: [], deny: [], extra: [] })
const busy = ref<'' | 'apply' | 'confirm' | 'rollback'>('')
const applyError = ref('')
const now = useNow(1000)
const banner = ref<HTMLElement | null>(null)
const bannerTitle = useId()
const rateHint = useId()

/** what this page applied and is waiting to see confirmed ("" = nothing) */
let appliedKey = ''
let checkTimer: number | undefined

const dirty = computed(() => !!rules.value && setKey(draft) !== setKey(toSet(rules.value)))
const yourIp = computed(() => rules.value?.your_ip ?? '')
const blocking = computed(() => (dirty.value ? lockouts(draft, yourIp.value) : []))
const warnings = computed(() =>
  dirty.value && rules.value ? cautions(draft, rules.value.ssh_ports, rules.value.panel_port) : [],
)

function take(r: FirewallRules, resetDraft: boolean): void {
  const wasPending = !!rules.value?.pending
  rules.value = r
  if (resetDraft) Object.assign(draft, toSet(r))
  emit('loaded', r)
  if (wasPending && !r.pending) emit('changed')
}

async function load(): Promise<boolean> {
  try {
    const r = await api.firewallRules()
    // local edits survive a refresh; an untouched copy follows the server
    take(r, !rules.value || !dirty.value)
    loadError.value = ''
    return true
  } catch (e) {
    if (!isHandled(e) && !rules.value) loadError.value = errorMessage(e)
    return false
  }
}

onMounted(load)
defineExpose({ reload: load })
onBeforeUnmount(() => window.clearTimeout(checkTimer))

function discard(): void {
  if (rules.value) Object.assign(draft, toSet(rules.value))
  applyError.value = ''
}

// ---- web ports ----

const webPortText = ref('')
const webPortError = ref('')
const webPortId = useId()
const webPortErrorId = useId()

function addWebPort(): void {
  const s = webPortText.value.trim()
  const n = Number(s)
  if (!/^\d{1,5}$/.test(s) || !validPort(n)) {
    webPortError.value = 'Port phải là số từ 1 đến 65535.'
    return
  }
  const r = rules.value
  if (draft.web_ports.includes(n)) {
    webPortError.value = `Port ${n} đã có trong danh sách.`
    return
  }
  if (r && (r.ssh_ports.includes(n) || r.panel_port === n)) {
    webPortError.value = `Port ${n} là port ${r.panel_port === n ? 'panel' : 'SSH'}, đã được xử lý riêng.`
    return
  }
  draft.web_ports = [...draft.web_ports, n].sort((a, b) => a - b)
  webPortText.value = ''
  webPortError.value = ''
}

function removeWebPort(p: number): void {
  draft.web_ports = draft.web_ports.filter((x) => x !== p)
}

// ---- extra rules ----

const ruleDialog = reactive({ open: false, index: -1 })
const editing = computed<FirewallRule | null>(() =>
  ruleDialog.index >= 0 ? (draft.extra[ruleDialog.index] ?? null) : null,
)
const otherRules = computed(() => draft.extra.filter((_, i) => i !== ruleDialog.index))

function openRule(index: number): void {
  ruleDialog.index = index
  ruleDialog.open = true
}

// A port rule takes effect at once: adding, editing or removing one sends the
// applied policy with only the port rules changed, then confirms it straight
// away. Such a change cannot cut anyone off (the SSH and panel ports stay
// open whatever the extra rules say), so it needs no 2-minute safety window.
// Other edits in the working copy are left as they are, still to be applied.
const ruleBusy = ref(false)

async function applyExtra(extra: FirewallRule[], done: string): Promise<boolean> {
  const cur = rules.value
  if (!cur || busy.value || ruleBusy.value) return false
  if (cur.pending) {
    toast.error('Đang có thay đổi tường lửa chờ xác nhận: hãy Xác nhận hoặc Hoàn tác trước.')
    return false
  }
  ruleBusy.value = true
  let applied = false
  try {
    const sent = plain({ ...toSet(cur), extra })
    take(await api.firewallApply(sent), false)
    applied = true
    const r = await api.firewallConfirm()
    take(r, false)
    draft.extra = r.extra.map((x) => ({ ...x }))
    toast.success(done)
    emit('changed')
    return true
  } catch (e) {
    toastError(e)
    if (applied && !isHandled(e)) void load()
    return false
  } finally {
    ruleBusy.value = false
  }
}

async function saveRule(r: FirewallRule): Promise<void> {
  const cur = rules.value
  if (!cur) return
  const extra = cur.extra.map((x) => ({ ...x }))
  const old = ruleDialog.index >= 0 ? draft.extra[ruleDialog.index] : undefined
  const at = old ? extra.findIndex((x) => sameRule(x, old)) : -1
  if (at >= 0) extra.splice(at, 1, r)
  else extra.push(r)
  const label = `${String(r.proto).toUpperCase()} ${portLabel(r)}`
  if (await applyExtra(extra, old ? `Đã cập nhật luật port ${label}` : `Đã mở port ${label}`)) ruleDialog.open = false
}

async function removeRule(index: number): Promise<void> {
  const cur = rules.value
  const r = draft.extra[index]
  if (!cur || !r) return
  const label = `${String(r.proto).toUpperCase()} ${portLabel(r)}`
  const ok = await confirmDialog({
    title: `Đóng port ${label}?`,
    message: 'Luật bị xóa và port đóng lại ngay: dịch vụ đang dùng port này sẽ không nhận được kết nối từ bên ngoài nữa.',
    confirmText: 'Đóng port',
    danger: true,
  })
  if (!ok) return
  const applied = cur.extra.filter((x) => !sameRule(x, r))
  if (applied.length === cur.extra.length) {
    // only in the working copy (never applied): nothing to send
    draft.extra.splice(index, 1)
    return
  }
  await applyExtra(applied, `Đã đóng port ${label}`)
}

// ---- the IP lists ----

const allowList = ref<InstanceType<typeof AddressList> | null>(null)
const yourIpAllowed = computed(() => !!yourIp.value && !!coveringEntry(draft.panel_allow, yourIp.value))

function allowMine(): void {
  if (yourIp.value) allowList.value?.add(yourIp.value)
}

// ---- the countdown (seconds left before an unconfirmed change rolls back) ----

const left = computed(() => (rules.value?.pending ? Math.max(0, rules.value.pending_until - now.value) : 0))

watch(
  () => !!rules.value?.pending && left.value === 0,
  (expired) => {
    if (expired) scheduleCheck(EXPIRED_FIRST_MS)
  },
)

const leftLabel = computed(() => {
  const s = left.value
  return s >= 60 ? `${Math.floor(s / 60)} phút ${String(s % 60).padStart(2, '0')} giây` : `${s} giây`
})

// ---- apply, confirm, roll back ----

function plain(s: FirewallRulesSet): FirewallRulesSet {
  return {
    web_ports: [...s.web_ports],
    ssh_rate_limit: s.ssh_rate_limit,
    panel_allow: [...s.panel_allow],
    deny: [...s.deny],
    extra: s.extra.map((x) => ({ ...x })),
  }
}

function scheduleCheck(ms: number): void {
  window.clearTimeout(checkTimer)
  checkTimer = window.setTimeout(() => void check(), ms)
}

/** Reads the rules again once the confirmation time is over (or the connection came back). */
async function check(): Promise<void> {
  const ok = await load()
  const r = rules.value
  if (!ok || !r) {
    scheduleCheck(appliedKey ? LOST_RETRY_MS : EXPIRED_AGAIN_MS)
    return
  }
  if (r.pending) {
    if (left.value === 0) scheduleCheck(EXPIRED_AGAIN_MS)
    return
  }
  if (appliedKey) {
    if (setKey(toSet(r)) === appliedKey) toast.success('Luật tường lửa mới đã được xác nhận.')
    else toast.info('Hết thời gian xác nhận: tường lửa đã tự quay lại luật trước đó.')
    appliedKey = ''
  }
  applyError.value = ''
}

async function apply(): Promise<void> {
  if (busy.value || !rules.value || !dirty.value || blocking.value.length || rules.value.pending) return
  applyError.value = ''
  busy.value = 'apply'
  const sent = plain(draft)
  try {
    const r = await api.firewallApply(sent)
    appliedKey = setKey(toSet(r))
    take(r, true)
    emit('changed')
    await nextTick()
    banner.value?.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
    banner.value?.focus({ preventScroll: true })
  } catch (e) {
    if (isHandled(e)) return
    if (e instanceof ApiError && e.status === 0) {
      // The answer never came back: the new rules may have cut this browser off.
      appliedKey = setKey(sent)
      applyError.value =
        'Mất kết nối tới panel ngay sau khi áp dụng: có thể luật mới đã chặn bạn. Nếu vậy, tường lửa sẽ tự quay lại luật cũ sau khoảng 2 phút; trang này sẽ tự kiểm tra lại.'
      scheduleCheck(LOST_RETRY_MS)
    } else {
      applyError.value = errorMessage(e)
    }
  } finally {
    busy.value = ''
  }
}

async function confirm(): Promise<void> {
  if (busy.value) return
  busy.value = 'confirm'
  try {
    const r = await api.firewallConfirm()
    appliedKey = ''
    take(r, !dirty.value)
    toast.success('Đã xác nhận luật tường lửa mới')
    emit('changed')
  } catch (e) {
    toastError(e)
    if (!isHandled(e)) void load()
  } finally {
    busy.value = ''
  }
}

async function rollback(): Promise<void> {
  if (busy.value) return
  busy.value = 'rollback'
  try {
    const r = await api.firewallRollback()
    appliedKey = ''
    take(r, true)
    applyError.value = ''
    toast.success('Đã hoàn tác: tường lửa quay lại luật trước đó')
    emit('changed')
  } catch (e) {
    toastError(e)
    if (!isHandled(e)) void load()
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <div class="fw">
    <section
      v-if="rules?.pending"
      ref="banner"
      class="fw-pending"
      tabindex="-1"
      :aria-labelledby="bannerTitle"
    >
      <AppIcon name="clock" :size="22" />
      <div class="fw-pending-body">
        <h2 :id="bannerTitle" class="fw-pending-title">Thay đổi tường lửa đang chờ xác nhận</h2>
        <p v-if="left > 0">
          Thay đổi đã có hiệu lực. Nếu bạn vẫn dùng được panel, bấm <strong>Xác nhận</strong>; nếu không, tường lửa tự
          quay lại sau <strong class="fw-count">{{ leftLabel }}</strong>.
        </p>
        <p v-else>Hết thời gian xác nhận: đang chờ tường lửa quay lại luật trước đó…</p>
      </div>
      <div class="fw-pending-actions">
        <BaseButton
          variant="primary"
          :loading="busy === 'confirm'"
          :disabled="!!busy && busy !== 'confirm'"
          @click="confirm"
        >
          <template #icon><AppIcon name="check" :size="14" /></template>
          Xác nhận
        </BaseButton>
        <BaseButton :loading="busy === 'rollback'" :disabled="!!busy && busy !== 'rollback'" @click="rollback">
          <template #icon><AppIcon name="restore" :size="14" /></template>
          Hoàn tác
        </BaseButton>
      </div>
    </section>

    <BaseCard v-if="!rules" title="Tường lửa">
      <EmptyState v-if="loadError" icon="alert" title="Không tải được luật tường lửa">
        {{ loadError }}
        <template #actions><BaseButton @click="load">Thử lại</BaseButton></template>
      </EmptyState>

      <div v-else class="skeleton-stack">
        <SkeletonBlock width="40%" />
        <SkeletonBlock width="320px" height="44px" />
        <SkeletonBlock width="70%" />
        <SkeletonBlock width="55%" />
      </div>
    </BaseCard>

    <template v-else>
      <BaseCard title="Cổng đang mở" subtitle="Từ Internet chỉ vào được các cổng này, mọi kết nối khác bị từ chối">
        <template #actions>
          <BaseBadge v-if="dirty" tone="warn">Chưa áp dụng</BaseBadge>
          <BaseBadge v-else-if="rules.pending" tone="accent">Chờ xác nhận</BaseBadge>
          <BaseBadge :tone="rules.active ? 'ok' : 'danger'">
            <AppIcon :name="rules.active ? 'check-circle' : 'alert'" :size="14" />
            {{ rules.active ? 'Tường lửa đang bật' : 'Tường lửa chưa bật' }}
          </BaseBadge>
        </template>
        <AlertBox v-if="!rules.active" tone="danger" class="fw-off">
          Tường lửa chưa hoạt động: máy chủ không được lọc kết nối. Các luật dưới đây chỉ có tác dụng khi tường lửa được bật.
        </AlertBox>

        <!-- fixed ports -->
        <section class="fw-sec">
          <h3 class="fw-h">Luôn mở</h3>
          <ul class="fw-fixed" aria-label="Port luôn mở">
            <li v-for="p in rules.ssh_ports" :key="`ssh-${p}`" class="fw-port">
              <span class="fw-port-num">{{ p }}</span>
              <span class="fw-port-text">
                <span class="fw-port-label">SSH</span>
                <span class="fw-port-hint">Đổi port SSH trong cấu hình SSH</span>
              </span>
            </li>
            <li v-if="rules.panel_port" class="fw-port">
              <span class="fw-port-num">{{ rules.panel_port }}</span>
              <span class="fw-port-text">
                <span class="fw-port-label">Panel</span>
                <span class="fw-port-hint">Đổi bằng lệnh <code>vpanel set-port</code></span>
              </span>
            </li>
          </ul>
        </section>

        <!-- web ports -->
        <section class="fw-sec">
          <h3 class="fw-h">Cho website</h3>
          <p class="fw-hint">Mở cho mọi IP. Mặc định 80 (HTTP) và 443 (HTTPS).</p>
          <div class="fw-row">
            <ul v-if="draft.web_ports.length" class="fw-chips" aria-label="Port web đang mở">
              <li v-for="p in draft.web_ports" :key="p" class="fw-chip">
                <span class="fw-mono">{{ p }}</span>
                <button
                  type="button"
                  class="icon-btn icon-btn-sm"
                  :aria-label="`Đóng port web ${p}`"
                  title="Bỏ port này"
                  @click="removeWebPort(p)"
                >
                  <AppIcon name="close" :size="13" />
                </button>
              </li>
            </ul>
            <span v-else class="fw-hint">Không mở port web nào.</span>
            <div class="fw-add">
              <label class="sr-only" :for="webPortId">Thêm port web</label>
              <input
                :id="webPortId"
                v-model="webPortText"
                class="input fw-port-input"
                type="text"
                inputmode="numeric"
                autocomplete="off"
                placeholder="Port"
                :aria-invalid="!!webPortError || undefined"
                :aria-describedby="webPortError ? webPortErrorId : undefined"
                @input="webPortError = ''"
                @keydown.enter.prevent="addWebPort"
              />
              <BaseButton :disabled="!webPortText.trim()" @click="addWebPort">
                <template #icon><AppIcon name="plus" :size="14" /></template>
                Thêm
              </BaseButton>
            </div>
          </div>
          <p v-if="webPortError" :id="webPortErrorId" class="field-error" role="alert">
            <AppIcon name="alert" :size="14" />
            <span>{{ webPortError }}</span>
          </p>
        </section>

        <!-- extra rules -->
        <section class="fw-sec">
          <div class="fw-sec-head">
            <h3 class="fw-h">Cho dịch vụ khác</h3>
            <BaseButton size="sm" @click="openRule(-1)">
              <template #icon><AppIcon name="plus" :size="14" /></template>
              Mở thêm port
            </BaseButton>
          </div>
          <p class="fw-hint">
            Cho các dịch vụ khác cần nhận kết nối từ bên ngoài (một API, game server, VPN…). Thêm, sửa hay xóa luật có
            hiệu lực ngay.
          </p>
          <div v-if="draft.extra.length" class="table-wrap fw-table">
            <table role="table" class="table folds">
              <thead role="rowgroup">
                <tr role="row">
                  <th role="columnheader" scope="col">Giao thức</th>
                  <th role="columnheader" scope="col">Port</th>
                  <th role="columnheader" scope="col">Cho phép từ</th>
                  <th role="columnheader" scope="col">Ghi chú</th>
                  <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
                </tr>
              </thead>
              <tbody role="rowgroup">
                <tr role="row" v-for="(r, i) in draft.extra" :key="`${i}-${r.proto}-${r.port}`">
                  <td role="cell" class="is-mono">{{ String(r.proto).toUpperCase() }}</td>
                  <td role="cell" class="is-mono is-strong is-nowrap" data-label="Port">{{ portLabel(r) }}</td>
                  <td role="cell" class="is-mono is-nowrap" data-label="Cho phép từ">{{ r.source ? displayPrefix(r.source) : 'Mọi IP' }}</td>
                  <td role="cell" class="is-wrap is-muted is-note" data-label="Ghi chú">{{ r.comment || '–' }}</td>
                  <td role="cell" class="is-action">
                    <BaseButton size="sm" variant="ghost" :aria-label="`Sửa luật ${String(r.proto).toUpperCase()} ${portLabel(r)}`" @click="openRule(i)">
                      <template #icon><AppIcon name="edit" :size="14" /></template>
                      Sửa
                    </BaseButton>
                    <BaseButton size="sm" variant="ghost" :aria-label="`Đóng port ${String(r.proto).toUpperCase()} ${portLabel(r)}`" @click="removeRule(i)">
                      <template #icon><AppIcon name="trash" :size="14" /></template>
                      Đóng port
                    </BaseButton>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
          <p v-else class="fw-empty">Chưa mở thêm port nào.</p>
        </section>
      </BaseCard>

      <!-- who may reach the panel -->
      <BaseCard title="Ai được mở trang panel" subtitle="Chỉ giới hạn cổng của panel; website và SSH không bị ảnh hưởng">
        <section class="fw-sec">
          <p class="fw-hint">
            Để trống: mọi IP đều mở được trang đăng nhập panel (vẫn cần mật khẩu và mã 2FA).
            <template v-if="yourIp">IP của bạn lúc này: <code>{{ yourIp }}</code>.</template>
          </p>
          <AlertBox tone="warn">
            <strong>Cẩn thận:</strong> khi danh sách có địa chỉ, chỉ các IP đó vào được panel. Nếu IP của bạn thay đổi
            (mạng di động, wifi khác, nhà mạng cấp IP động), bạn sẽ không vào được panel nữa và phải đăng nhập SSH vào
            máy chủ để sửa. Nên dùng dải IP của nhà mạng hoặc IP tĩnh (VPN, văn phòng).
          </AlertBox>
          <AddressList
            ref="allowList"
            v-model="draft.panel_allow"
            label="Thêm IP hoặc dải được vào panel"
            empty-text="Danh sách trống: mọi IP đều vào được panel."
            :mark="yourIp ? { ip: yourIp, tone: 'ok', label: 'IP của bạn' } : undefined"
          >
            <template v-if="yourIp && !yourIpAllowed" #actions>
              <BaseButton variant="ghost" @click="allowMine">
                <template #icon><AppIcon name="user" :size="14" /></template>
                Thêm IP của tôi ({{ yourIp }})
              </BaseButton>
            </template>
          </AddressList>
        </section>
      </BaseCard>

      <!-- permanent deny -->
      <BaseCard title="Chặn vĩnh viễn" subtitle="IP hoặc dải IP không bao giờ vào được, ở mọi cổng">
        <section class="fw-sec">
          <p class="fw-hint">
            Không tự hết hạn. Để chặn có thời hạn, dùng nút “Chặn IP” ở đầu trang.
          </p>
          <AddressList
            v-model="draft.deny"
            label="Thêm IP hoặc dải cần chặn vĩnh viễn"
            empty-text="Chưa chặn vĩnh viễn địa chỉ nào."
            :mark="yourIp ? { ip: yourIp, tone: 'danger', label: 'IP của bạn!' } : undefined"
          />
        </section>
      </BaseCard>

      <!-- SSH rate limit -->
      <BaseCard title="Đăng nhập SSH" subtitle="Làm chậm các bot dò mật khẩu">
        <section class="fw-sec">
          <label class="switch">
            <input v-model="draft.ssh_rate_limit" type="checkbox" role="switch" :aria-describedby="rateHint" />
            <span class="switch-track" aria-hidden="true"><span class="switch-thumb" /></span>
            <span class="switch-text">
              <span class="switch-label">Giới hạn tốc độ kết nối SSH</span>
              <span :id="rateHint" class="switch-hint">
                Giới hạn 12 kết nối SSH mới/phút mỗi IP, làm chậm các bot dò mật khẩu. Kết nối đang mở không bị ảnh
                hưởng.
              </span>
            </span>
          </label>
        </section>
      </BaseCard>

      <!-- apply -->
        <section class="card card-pad fw-apply" :class="{ 'is-dirty': dirty }">
          <AlertBox v-for="b in blocking" :key="b" tone="danger">{{ b }}</AlertBox>
          <AlertBox v-for="w in warnings" :key="w" tone="warn">{{ w }}</AlertBox>
          <AlertBox v-if="applyError" tone="danger">{{ applyError }}</AlertBox>
          <p class="fw-hint">
            <template v-if="rules.pending">
              Đang có thay đổi chờ xác nhận: hãy Xác nhận hoặc Hoàn tác trước khi áp dụng thay đổi mới.
            </template>
            <template v-else-if="dirty">
              <strong>Có thay đổi chưa áp dụng.</strong> Port mới chỉ mở sau khi bấm Áp dụng. Nếu không được xác nhận
              trong khoảng 2 phút, tường lửa tự quay lại luật cũ, để một luật sai không khóa bạn ở ngoài.
            </template>
            <template v-else>
              Thay đổi có hiệu lực ngay khi áp dụng. Nếu không được xác nhận trong khoảng 2 phút, tường lửa tự quay lại
              luật cũ, để một luật sai không khóa bạn ở ngoài.
            </template>
          </p>
          <div class="form-actions">
            <BaseButton
              variant="primary"
              :loading="busy === 'apply'"
              :disabled="!dirty || blocking.length > 0 || rules.pending || (!!busy && busy !== 'apply')"
              @click="apply"
            >
              <template #icon><AppIcon name="shield" :size="14" /></template>
              Áp dụng
            </BaseButton>
            <BaseButton v-if="dirty" :disabled="!!busy" @click="discard">Bỏ thay đổi</BaseButton>
          </div>
        </section>
    </template>

    <ExtraRuleDialog
      :open="ruleDialog.open"
      :rule="editing"
      :others="otherRules"
      :saving="ruleBusy"
      @close="ruleDialog.open = false"
      @save="saveRule"
    />
  </div>
</template>

<style scoped>
.fw {
  display: grid;
  gap: 16px;
  min-width: 0;
}

/* the pending change: louder than an alert, it needs an answer */
.fw-pending {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  gap: 12px 14px;
  padding: 14px 16px;
  border: 1px solid var(--warn-border);
  border-left: 4px solid var(--meter-warn);
  border-radius: var(--radius-lg);
  background: var(--warn-soft);
  scroll-margin: 80px;
}
.fw-pending:focus {
  outline: none;
}
.fw-pending:focus-visible {
  outline: 2px solid var(--focus);
  outline-offset: 2px;
}
.fw-pending > .icon {
  margin-top: 1px;
  color: var(--warn);
}
.fw-pending-body {
  flex: 1 1 280px;
  min-width: 0;
  display: grid;
  gap: 4px;
}
.fw-pending-title {
  font-size: var(--fs-md);
  font-weight: 650;
}
.fw-count {
  font-variant-numeric: tabular-nums;
}
.fw-pending-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.fw-sec {
  display: grid;
  gap: 8px;
  min-width: 0;
  padding: 16px 0;
  border-top: 1px solid var(--border);
}
.fw-sec:first-child,
.fw-off + .fw-sec {
  padding-top: 0;
  border-top: 0;
}
.fw-sec:last-child {
  padding-bottom: 0;
}
.fw-sec-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.fw-h {
  font-size: var(--fs-md);
  font-weight: 600;
}
.fw-hint,
.fw-empty {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.fw-hint code {
  font-size: var(--fs-xs);
  color: var(--text);
}

.fw-fixed {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.fw-port {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  padding: 7px 12px 7px 8px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--surface-2);
}
.fw-port-num {
  min-width: 52px;
  padding: 3px 8px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--surface);
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  font-weight: 600;
  text-align: center;
  font-variant-numeric: tabular-nums;
}
.fw-port-text {
  display: grid;
  min-width: 0;
  line-height: 1.3;
}
.fw-port-label {
  font-size: var(--fs-sm);
  font-weight: 600;
}
.fw-port-hint {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.fw-port-hint code {
  color: var(--text);
}

.fw-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 16px;
}
.fw-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.fw-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 2px 2px 10px;
  border: 1px solid var(--border);
  border-radius: 999px;
  background: var(--surface-2);
}
.fw-mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.fw-add {
  display: flex;
  align-items: center;
  gap: 8px;
}
.fw-port-input {
  width: 96px;
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.fw-table {
  border: 1px solid var(--border);
  border-radius: var(--radius);
}
.fw-table .table th:first-child,
.fw-table .table td:first-child {
  padding-left: 12px;
}
.fw-table .table th:last-child,
.fw-table .table td:last-child {
  padding-right: 8px;
}
.fw-off {
  margin-bottom: 14px;
}
.fw-apply {
  display: grid;
  gap: 10px;
}
/* With unapplied edits the apply bar stays in view, so a rule added near the
   top of the card is not left waiting for a button far below it. */
.fw-apply.is-dirty {
  position: sticky;
  bottom: 0;
  z-index: 2;
  border-color: var(--warn-border);
  box-shadow: 0 -6px 12px -8px rgba(0, 0, 0, 0.35);
}
</style>
