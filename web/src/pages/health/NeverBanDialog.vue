<script setup lang="ts">
import { ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { NeverBan, TrafficSuspectsResp } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { toast } from '../../state/toast'

// The addresses that are never banned for what they send, each change saved
// at once.
const props = defineProps<{ open: boolean; items: NeverBan[]; add: string }>()
const emit = defineEmits<{ close: []; saved: [r: TrafficSuspectsResp] }>()

const ip = ref('')
const note = ref('')
const error = ref('')
const busy = ref(false)

watch(
  () => props.open,
  (o) => {
    if (!o) return
    ip.value = props.add
    note.value = ''
    error.value = ''
  },
)

async function save(items: NeverBan[], done: string): Promise<boolean> {
  busy.value = true
  error.value = ''
  try {
    emit('saved', await api.trafficNever(items))
    toast.success(done)
    return true
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
    return false
  } finally {
    busy.value = false
  }
}

async function append(): Promise<void> {
  const v = ip.value.trim()
  if (!v) {
    error.value = 'Nhập địa chỉ IP hoặc dải IP'
    return
  }
  if (await save([{ ip: v, note: note.value.trim() }, ...props.items.filter((x) => x.ip !== v)], `Sẽ không chặn ${v}`)) {
    ip.value = ''
    note.value = ''
  }
}
</script>

<template>
  <BaseModal :open="open" title="Không bao giờ chặn" size="md" :dismissible="!busy" @close="emit('close')">
    <div class="box">
      <p class="muted">
        Dùng cho văn phòng, cổng thanh toán, đối tác gọi API. Các IP này không bị nghi tấn công và không bị chặn, kể cả khi
        đăng nhập SSH sai nhiều lần. IP của bạn, Google và Bing thật đã được loại trừ sẵn.
      </p>
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <form class="form" novalidate @submit.prevent="append">
        <FormField v-slot="f" label="IP hoặc dải IP">
          <input :id="f.id" v-model="ip" class="input is-mono" type="text" autocomplete="off" autocapitalize="none" spellcheck="false" maxlength="64"
            placeholder="203.0.113.5 hoặc 203.0.113.0/24" :disabled="busy" />
        </FormField>
        <FormField v-slot="f" label="Ghi chú">
          <input :id="f.id" v-model="note" class="input" type="text" maxlength="80" placeholder="Cổng thanh toán" :disabled="busy" />
        </FormField>
        <BaseButton type="submit" variant="primary" class="submit" :loading="busy">Thêm</BaseButton>
      </form>
      <ul v-if="items.length" class="list">
        <li v-for="x in items" :key="x.ip">
          <span class="ip">{{ x.ip }}</span>
          <span class="muted note">{{ x.note }}</span>
          <BaseButton size="sm" variant="ghost" :disabled="busy" @click="save(items.filter((y) => y.ip !== x.ip), `Đã bỏ ${x.ip}`)">
            <template #icon><AppIcon name="trash" :size="14" /></template>
            <span class="sr-only">Bỏ {{ x.ip }}</span>
          </BaseButton>
        </li>
      </ul>
      <p v-else class="muted">Chưa có IP nào.</p>
    </div>
    <template #footer><BaseButton :disabled="busy" @click="emit('close')">Đóng</BaseButton></template>
  </BaseModal>
</template>

<style scoped>
.box {
  display: grid;
  gap: 14px;
}
.form {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: 10px;
  align-items: end;
}
.submit {
  justify-self: start;
}
.muted {
  margin: 0;
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.list {
  margin: 0;
  padding: 0;
  list-style: none;
}
.list li {
  display: flex;
  align-items: center;
  gap: 10px;
  min-height: 44px;
  border-top: 1px solid var(--border);
}
.ip {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}
.note {
  flex: 1 1 0;
  min-width: 0;
  overflow-wrap: anywhere;
}
</style>
