<script setup lang="ts">
import { reactive, ref, useId, watch } from 'vue'
import type { FirewallProto, FirewallRule } from '../../api/types'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { canonicalPrefix, prefixError } from './net'
import { COMMENT_MAX, parsePortSpec, portLabel, sameRule } from './rules'

// "Mở thêm port": adds or edits one extra allow rule. The parent applies it
// at once and closes the dialog when that worked.
const props = defineProps<{
  open: boolean
  /** the rule being edited; null = a new one */
  rule: FirewallRule | null
  /** the other rules, to refuse an exact duplicate */
  others: FirewallRule[]
  /** the rule is being applied */
  saving?: boolean
}>()
const emit = defineEmits<{ close: []; save: [rule: FirewallRule] }>()

const form = reactive({ proto: 'tcp' as FirewallProto, ports: '', source: '', comment: '' })
const errs = reactive({ ports: '', source: '', form: '' })
const formEl = ref<HTMLFormElement | null>(null)
const protoId = useId()

watch(
  () => props.open,
  (open) => {
    if (!open) return
    const r = props.rule
    form.proto = r?.proto === 'udp' ? 'udp' : 'tcp'
    form.ports = r ? portLabel(r) : ''
    form.source = r?.source ?? ''
    form.comment = r?.comment ?? ''
    errs.ports = errs.source = errs.form = ''
  },
)

function submit(): void {
  if (props.saving) return
  const spec = parsePortSpec(form.ports)
  errs.ports = 'error' in spec ? spec.error : ''
  const src = form.source.trim()
  errs.source = src ? prefixError(src) : ''
  errs.form = ''
  if ('error' in spec || errs.source) {
    formEl.value?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
    return
  }
  const rule: FirewallRule = {
    proto: form.proto,
    port: spec.port,
    port_end: spec.port_end,
    source: src ? (canonicalPrefix(src) ?? src) : '',
    comment: form.comment.trim().slice(0, COMMENT_MAX),
  }
  if (props.others.some((o) => sameRule(o, rule))) {
    errs.form = 'Đã có một luật giống hệt (cùng giao thức, port và nguồn).'
    return
  }
  emit('save', rule)
}
</script>

<template>
  <BaseModal :open="open" :title="rule ? 'Sửa luật mở port' : 'Mở thêm port'" size="md" @close="emit('close')">
    <form ref="formEl" class="form" novalidate @submit.prevent="submit">
      <div class="field">
        <span :id="protoId" class="field-label">Giao thức</span>
        <div class="seg" role="group" :aria-labelledby="protoId">
          <button type="button" class="seg-btn" :aria-pressed="form.proto === 'tcp'" @click="form.proto = 'tcp'">
            TCP
          </button>
          <button type="button" class="seg-btn" :aria-pressed="form.proto === 'udp'" @click="form.proto = 'udp'">
            UDP
          </button>
        </div>
      </div>
      <FormField v-slot="f" label="Port" :error="errs.ports" hint="Một port (8080) hoặc một dải port (3000-3010), từ 1 đến 65535.">
        <input
          :id="f.id"
          v-model="form.ports"
          class="input mono"
          type="text"
          inputmode="numeric"
          autocomplete="off"
          placeholder="8080"
          data-autofocus
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @keydown.enter.prevent="submit"
        />
      </FormField>
      <FormField
        v-slot="f"
        label="Chỉ cho phép từ (không bắt buộc)"
        :error="errs.source"
        hint="Một IP hoặc dải CIDR. Để trống: mọi IP đều kết nối được tới port này."
      >
        <input
          :id="f.id"
          v-model="form.source"
          class="input mono"
          type="text"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          placeholder="Mọi IP"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @keydown.enter.prevent="submit"
        />
      </FormField>
      <FormField v-slot="f" label="Ghi chú (không bắt buộc)" :hint="`Chỉ để bạn nhớ port này dùng cho việc gì, tối đa ${COMMENT_MAX} ký tự.`">
        <input
          :id="f.id"
          v-model="form.comment"
          class="input"
          type="text"
          autocomplete="off"
          :maxlength="COMMENT_MAX"
          placeholder="Ví dụ: API nội bộ"
          :aria-describedby="f.describedby"
          @keydown.enter.prevent="submit"
        />
      </FormField>
      <p v-if="errs.form" class="field-error" role="alert">{{ errs.form }}</p>
    </form>
    <template #footer>
      <BaseButton :disabled="saving" @click="emit('close')">Hủy</BaseButton>
      <BaseButton variant="primary" :loading="saving" @click="submit">{{ rule ? 'Lưu và áp dụng' : 'Mở port' }}</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.seg {
  justify-self: start;
}
</style>
