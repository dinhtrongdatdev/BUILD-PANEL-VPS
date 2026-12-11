<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { GuardRule, GuardSettings, GuardSettingsResp } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import { toast } from '../../state/toast'
import {
  GUARD_KINDS,
  MAX_RULES,
  TIME_UNITS,
  repeatText,
  ruleError,
  splitMinutes,
  type GuardKind,
  type GuardKindInfo,
  type TimeUnit,
} from './guard'

// "Chỉnh ngưỡng tự động chặn": for each kind of attack, 1-3 rules
// "X failures within Y → ban for Z". The server asks for the 2FA code again
// before saving, and checks every rule as well.
const props = defineProps<{ open: boolean; current: GuardSettingsResp | null }>()
const emit = defineEmits<{ close: []; saved: [resp: GuardSettingsResp] }>()

interface Row {
  fails: number
  windowN: number
  windowU: TimeUnit
  banN: number
  banU: TimeUnit
}

type Form = Record<GuardKind, Row[]>

const form = reactive<Form>({ ssh: [], panel: [], probe: [] })
const busy = ref(false)
const error = ref('')
const tried = ref(false)

function toRows(rules: GuardRule[]): Row[] {
  return rules.map((r) => {
    const w = splitMinutes(r.window)
    const b = splitMinutes(r.ban)
    return { fails: r.fails, windowN: w.n, windowU: w.unit, banN: b.n, banU: b.unit }
  })
}

function fill(s: GuardSettings): void {
  for (const k of GUARD_KINDS) form[k.key] = toRows(s[k.key])
}

watch(
  () => props.open,
  (open) => {
    if (!open || !props.current) return
    fill(props.current.settings)
    error.value = ''
    tried.value = false
    busy.value = false
  },
)

function toRules(rows: Row[]): GuardRule[] {
  return rows.map((r) => ({ fails: r.fails, window: r.windowN * r.windowU, ban: r.banN * r.banU }))
}

const rules = computed<GuardSettings>(() => ({
  ssh: toRules(form.ssh),
  panel: toRules(form.panel),
  probe: toRules(form.probe),
}))

function rowError(kind: GuardKindInfo, i: number): string {
  return ruleError(kind, rules.value[kind.key], i)
}

const valid = computed(() =>
  GUARD_KINDS.every((k) => rules.value[k.key].length > 0 && rules.value[k.key].every((_, i) => !rowError(k, i))),
)

function add(kind: GuardKind): void {
  if (form[kind].length >= MAX_RULES) return
  form[kind].push({ fails: 5, windowN: 1, windowU: 1440, banN: 1, banU: 1440 })
}

function remove(kind: GuardKind, i: number): void {
  if (form[kind].length > 1) form[kind].splice(i, 1)
}

function resetDefaults(): void {
  if (props.current) fill(props.current.defaults)
}

async function submit(): Promise<void> {
  if (busy.value) return
  error.value = ''
  tried.value = true
  if (!valid.value) return
  busy.value = true
  try {
    const resp = await api.securityGuardSet(rules.value)
    toast.success('Đã lưu ngưỡng tự động chặn')
    emit('saved', resp)
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

function close(): void {
  if (!busy.value) emit('close')
}
</script>

<template>
  <BaseModal
    :open="open"
    title="Chỉnh ngưỡng tự động chặn"
    size="lg"
    :dismissible="!busy"
    :close-on-backdrop="false"
    @close="close"
  >
    <p class="modal-text">
      Một địa chỉ đạt bất kỳ quy tắc nào sẽ bị chặn; nếu đạt nhiều quy tắc cùng lúc thì lấy thời gian chặn dài nhất. Mỗi
      lần tái phạm bị chặn lâu hơn (gấp 4, gấp 24, rồi gấp 96 lần đầu, tối đa 30 ngày). IP đã đăng nhập SSH hoặc panel
      thành công trong 30 ngày qua không bao giờ bị chặn tự động.
    </p>
    <form class="form" novalidate @submit.prevent="submit">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>

      <fieldset v-for="k in GUARD_KINDS" :key="k.key" class="kind">
        <legend class="kind-title">{{ k.title }}</legend>
        <p class="kind-scope">{{ k.scope }}</p>
        <div v-for="(r, i) in form[k.key]" :key="i" class="rule">
          <div class="rule-line" role="group" :aria-label="`${k.title}, quy tắc ${i + 1}`">
            <input
              v-model.number="r.fails"
              class="input n"
              type="number"
              :min="k.minFails"
              :max="k.maxFails"
              step="1"
              inputmode="numeric"
              :aria-label="`Số ${k.unit}`"
              :aria-invalid="(tried && !!rowError(k, i)) || undefined"
            />
            <span class="word">{{ k.unit }} trong</span>
            <input
              v-model.number="r.windowN"
              class="input n"
              type="number"
              min="1"
              step="1"
              inputmode="numeric"
              aria-label="Khoảng thời gian"
              :aria-invalid="(tried && !!rowError(k, i)) || undefined"
            />
            <select v-model.number="r.windowU" class="input u" aria-label="Đơn vị khoảng thời gian">
              <option v-for="u in TIME_UNITS" :key="u.value" :value="u.value">{{ u.label }}</option>
            </select>
            <span class="word">→ chặn</span>
            <input
              v-model.number="r.banN"
              class="input n"
              type="number"
              min="1"
              step="1"
              inputmode="numeric"
              aria-label="Thời gian chặn lần đầu"
              :aria-invalid="(tried && !!rowError(k, i)) || undefined"
            />
            <select v-model.number="r.banU" class="input u" aria-label="Đơn vị thời gian chặn">
              <option v-for="u in TIME_UNITS" :key="u.value" :value="u.value">{{ u.label }}</option>
            </select>
            <BaseButton
              size="sm"
              variant="ghost"
              :disabled="form[k.key].length <= 1"
              :title="form[k.key].length <= 1 ? 'Cần ít nhất một quy tắc' : 'Bỏ quy tắc này'"
              :aria-label="`Bỏ quy tắc ${i + 1}`"
              @click="remove(k.key, i)"
            >
              <AppIcon name="trash" :size="14" />
            </BaseButton>
          </div>
          <p v-if="tried && rowError(k, i)" class="field-error" role="alert">
            <AppIcon name="alert" :size="14" />
            <span>{{ rowError(k, i) }}</span>
          </p>
          <p v-else-if="!rowError(k, i)" class="field-hint">
            Tái phạm: {{ repeatText(rules[k.key][i].ban) }}
          </p>
        </div>
        <BaseButton v-if="form[k.key].length < MAX_RULES" size="sm" variant="ghost" @click="add(k.key)">
          <template #icon><AppIcon name="plus" :size="14" /></template>
          Thêm quy tắc
        </BaseButton>
      </fieldset>
    </form>
    <template #footer>
      <BaseButton variant="ghost" class="reset" :disabled="busy || !current" @click="resetDefaults">
        Khôi phục mặc định
      </BaseButton>
      <BaseButton :disabled="busy" @click="close">Huỷ</BaseButton>
      <BaseButton variant="primary" :loading="busy" @click="submit">Lưu</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.kind {
  margin: 0;
  padding: 12px 14px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  display: grid;
  gap: 8px;
  justify-items: start;
}
.kind-title {
  padding: 0 4px;
  font-weight: 600;
}
.kind-scope {
  margin: -4px 0 0;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.rule {
  display: grid;
  gap: 4px;
  width: 100%;
}
.rule-line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 8px;
}
.n {
  width: 84px;
}
.u {
  width: 88px;
}
.word {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.rule .field-hint,
.rule .field-error {
  margin: 0;
}
.reset {
  margin-right: auto;
}
</style>
