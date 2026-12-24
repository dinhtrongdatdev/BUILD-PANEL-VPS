<script setup lang="ts">
import { computed, reactive, ref, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { FirewallBulkResp, FirewallBulkResult, SuspectsFilter } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { duration, num } from '../../utils/format'
import { toast } from '../../state/toast'
import { BAN_HOURS_MAX, BAN_PRESETS, BAN_REASON_MAX, DEFAULT_BAN_REASON, bulkToast } from './attackers'

// Bans the chosen addresses (one or many) on every port for a while. The
// server refuses some (the caller's own address, an administrator's): when
// none could be banned the dialog stays open and says why; otherwise it
// emits `done` with the per-address results. `all`: every suspected address a
// filter finds, instead of `ips`.
const props = defineProps<{ open: boolean; ips: string[]; all?: { count: number; filter: SuspectsFilter } | null }>()
const emit = defineEmits<{ close: []; done: [resp: FirewallBulkResp] }>()

const form = reactive({ hours: 24, reason: DEFAULT_BAN_REASON })
const hoursError = ref('')
const busy = ref(false)
const error = ref('')
const refused = ref<FirewallBulkResult[]>([])
const presetsId = useId()
const listId = useId()

watch(
  () => props.open,
  (open) => {
    if (!open) return
    Object.assign(form, { hours: 24, reason: props.all ? 'tấn công website' : DEFAULT_BAN_REASON })
    hoursError.value = ''
    error.value = ''
    refused.value = []
    busy.value = false
  },
)

const one = computed(() => (!props.all && props.ips.length === 1 ? props.ips[0] : ''))
const count = computed(() => num(props.all?.count ?? props.ips.length))
const title = computed(() => (one.value ? 'Chặn IP' : `Chặn ${count.value} IP`))
const validHours = computed(() => Number.isInteger(form.hours) && form.hours >= 1 && form.hours <= BAN_HOURS_MAX)
const span = computed(() => (validHours.value ? duration(form.hours * 3600) : ''))

async function submit(): Promise<void> {
  if (busy.value || (!props.ips.length && !props.all)) return
  error.value = ''
  refused.value = []
  hoursError.value = validHours.value ? '' : `Thời gian chặn từ 1 đến ${BAN_HOURS_MAX} giờ (1 năm).`
  if (hoursError.value) return
  busy.value = true
  try {
    const hours = form.hours
    if (props.all) {
      const a = await api.trafficBanAll(props.all.filter, hours, form.reason.trim())
      if (a.done === 0) {
        refused.value = a.refused
        return
      }
      toast.success(`Đã chặn ${num(a.done)} IP${a.failed ? `; ${num(a.failed)} IP không chặn được` : ''}`)
      emit('done', { done: a.done, results: a.refused })
      return
    }
    const r = await api.firewallBanMany({ ips: props.ips, hours, reason: form.reason.trim() })
    if (r.done === 0) {
      refused.value = r.results.filter((x) => !x.ok)
      if (!refused.value.length) error.value = 'Không chặn được IP nào.'
      return
    }
    bulkToast('ban', r, hours)
    emit('done', r)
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
  <BaseModal :open="open" :title="title" size="md" :dismissible="!busy" :close-on-backdrop="false" @close="close">
    <p class="modal-text">
      Địa chỉ bị chặn không kết nối được tới bất kỳ port nào của máy chủ (website, SSH, panel), kể cả khi vào website qua Cloudflare, cho tới khi hết hạn hoặc
      được gỡ chặn.
    </p>
    <form class="form" novalidate @submit.prevent="submit">
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <AlertBox v-if="refused.length" tone="danger">
        <template v-if="one">Không chặn được {{ refused[0].ip }}: {{ refused[0].error || 'lỗi không rõ' }}</template>
        <template v-else>
          Không chặn được IP nào:
          <ul class="refused">
            <li v-for="x in refused" :key="x.ip">
              <span class="mono">{{ x.ip }}</span>: {{ x.error || 'lỗi không rõ' }}
            </li>
          </ul>
        </template>
      </AlertBox>

      <p v-if="all" class="modal-text">
        Chặn mọi IP mà bộ lọc đang tìm thấy, kể cả ở các trang khác. IP của bạn, của quản trị viên và trong danh sách không bao
        giờ chặn được bỏ qua.
      </p>
      <div v-else class="field">
        <span :id="listId" class="field-label">{{ one ? 'Địa chỉ IP' : `${ips.length} địa chỉ IP` }}</span>
        <ul class="ip-list" :aria-labelledby="listId">
          <li v-for="ip in ips" :key="ip" class="chip mono">{{ ip }}</li>
        </ul>
      </div>

      <div class="field">
        <span :id="presetsId" class="field-label">Chặn trong</span>
        <div class="ban-time">
          <div class="seg" role="group" :aria-labelledby="presetsId">
            <button
              v-for="p in BAN_PRESETS"
              :key="p.hours"
              type="button"
              class="seg-btn"
              :aria-pressed="form.hours === p.hours"
              @click="form.hours = p.hours"
            >
              {{ p.label }}
            </button>
          </div>
        </div>
      </div>
      <FormField
        v-slot="f"
        label="Số giờ (tùy chọn)"
        :error="hoursError"
        :hint="span ? `Hết hạn sau ${span}. Tối đa ${BAN_HOURS_MAX} giờ (1 năm).` : `Từ 1 đến ${BAN_HOURS_MAX} giờ.`"
      >
        <input
          :id="f.id"
          v-model.number="form.hours"
          class="input hours"
          type="number"
          min="1"
          :max="BAN_HOURS_MAX"
          step="1"
          inputmode="numeric"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @keydown.enter.prevent="submit"
        />
      </FormField>
      <FormField v-slot="f" label="Lý do">
        <input
          :id="f.id"
          v-model="form.reason"
          class="input"
          type="text"
          autocomplete="off"
          :maxlength="BAN_REASON_MAX"
          placeholder="Ví dụ: dò mật khẩu, spam"
          :aria-describedby="f.describedby"
          @keydown.enter.prevent="submit"
        />
      </FormField>
    </form>
    <template #footer>
      <BaseButton :disabled="busy" @click="close">Hủy</BaseButton>
      <BaseButton variant="danger" :loading="busy" :disabled="!ips.length && !all" @click="submit">
        {{ one ? 'Chặn IP' : `Chặn ${count} IP` }}
      </BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.mono {
  font-family: var(--font-mono);
}
.ip-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  max-height: 136px;
  margin: 0;
  padding: 0;
  overflow-y: auto;
  list-style: none;
}
.ip-list .chip {
  font-size: var(--fs-xs);
  color: var(--text);
}
.ban-time {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.hours {
  max-width: 160px;
}
.refused {
  margin: 4px 0 0;
  padding-left: 18px;
}
.refused li {
  overflow-wrap: anywhere;
}
</style>
