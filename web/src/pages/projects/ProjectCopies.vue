<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Project } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { toast } from '../../state/toast'
import { fromMB, num } from '../../utils/format'
import ProjectStateBadge from './ProjectStateBadge.vue'

// "Chạy nhiều bản": the same app several times, the website's visitors
// shared among them.
const props = defineProps<{ project: Project; cores: number }>()
const emit = defineEmits<{ saved: [project: Project] }>()

const MAX = 16

const count = computed(() => 1 + (props.project.copy_ports?.length ?? 0))
const copies = computed(() => props.project.status.copies ?? [])
const running = computed(() => props.project.status.state === 'running' && props.project.status.listening)

const open = ref(false)
const text = ref('')
const sticky = ref(false)
const problem = ref('')
const error = ref('')
const saving = ref(false)

function show(): void {
  text.value = String(count.value > 1 ? count.value : Math.min(MAX, Math.max(2, props.cores)))
  sticky.value = !!props.project.sticky
  problem.value = error.value = ''
  open.value = true
}

const wanted = computed(() => (/^\d+$/.test(text.value.trim()) ? Number(text.value.trim()) : 0))
const memory = computed(() => {
  const p = props.project
  if (wanted.value < 2 || wanted.value > MAX) return ''
  const now = p.status.memory_mb / count.value
  const parts: string[] = []
  if (now > 0) parts.push(`${wanted.value} bản cần khoảng ${fromMB(now * wanted.value)} RAM (mỗi bản đang dùng ${fromMB(now)}).`)
  if (p.memory_max_mb > 0 || p.cpu_quota_pct > 0) parts.push('Giới hạn RAM và CPU trong cài đặt áp dụng cho từng bản.')
  return parts.join(' ')
})

async function save(): Promise<void> {
  problem.value = ''
  if (wanted.value < 1 || wanted.value > MAX) {
    problem.value = `Nhập số từ 1 đến ${MAX}`
    return
  }
  saving.value = true
  error.value = ''
  try {
    const p = await api.projectCopies(props.project.name, wanted.value, sticky.value)
    open.value = false
    toast.success(wanted.value > 1 ? `${p.name} đang chạy ${num(wanted.value)} bản` : `${p.name} về lại 1 bản`)
    emit('saved', p)
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <BaseCard title="Chạy nhiều bản"
    :subtitle="count > 1 ? `Khách của website được chia cho ${count} bản${project.sticky ? ', mỗi khách luôn vào một bản' : ''}` : undefined">
    <template #actions>
      <BaseButton size="sm" :disabled="count === 1 && !running" @click="show">{{ count > 1 ? 'Đổi số bản' : 'Bật' }}</BaseButton>
    </template>
    <div v-if="count > 1" class="table-wrap">
      <table class="table">
        <thead>
          <tr><th scope="col">Bản</th><th scope="col">Port</th><th scope="col">Trạng thái</th><th scope="col" class="is-num">RAM</th></tr>
        </thead>
        <tbody>
          <tr v-for="(c, i) in copies" :key="c.port">
            <td>{{ i + 1 }}</td>
            <td class="mono">{{ c.port }}</td>
            <td>
              <ProjectStateBadge :state="c.state" />
              <span v-if="c.state === 'running' && !c.listening" class="cell-sub">chưa nhận kết nối</span>
            </td>
            <td class="is-num">{{ c.memory_mb > 0 ? fromMB(c.memory_mb) : '–' }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <p class="muted">
      <template v-if="count > 1">Khởi động lại sẽ làm lần lượt từng bản nên website không bị ngắt.</template>
      <template v-else>
        Chạy cùng lúc nhiều bản của app để dùng hết CPU và chịu được nhiều khách hơn. Panel tự cấp port, tự chia khách, và khi
        khởi động lại thì làm lần lượt từng bản nên website không bị ngắt.
        <template v-if="!running">Khởi động project trước rồi mới bật được.</template>
      </template>
    </p>

    <BaseModal :open="open" title="Chạy nhiều bản" size="md" :dismissible="!saving" @close="open = false">
      <form id="project-copies" class="form" novalidate @submit.prevent="save">
        <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
        <FormField v-slot="{ id, describedby, invalid }" label="Số bản (kể cả bản đang chạy)" :error="problem"
          :hint="`${cores ? `VPS có ${cores} nhân CPU: thường chạy bằng số nhân là vừa. ` : ''}Nhập 1 để tắt.`">
          <input :id="id" v-model="text" class="input count" inputmode="numeric" :disabled="saving" :aria-describedby="describedby" :aria-invalid="invalid" />
        </FormField>
        <p v-if="memory" class="muted">{{ memory }}</p>
        <label class="check">
          <input v-model="sticky" type="checkbox" :disabled="saving || wanted < 2" />
          <span>
            Mỗi khách luôn vào cùng một bản
            <small>Bật nếu app dùng WebSocket, socket.io, hoặc giữ đăng nhập trong bộ nhớ. Khách được nhận ra theo IP.</small>
          </span>
        </label>
        <AlertBox v-if="wanted > 1" tone="warn">
          Mỗi bản là một chương trình riêng. App có việc chạy theo giờ, bot hoặc hàng đợi bên trong thì việc đó sẽ chạy
          {{ wanted <= MAX ? wanted : 'nhiều' }} lần. App lưu bằng SQLite hoặc giữ dữ liệu trong bộ nhớ cũng không nên bật.
        </AlertBox>
      </form>
      <template #footer>
        <BaseButton :disabled="saving" @click="open = false">Hủy</BaseButton>
        <BaseButton type="submit" form="project-copies" variant="primary" :loading="saving">Lưu</BaseButton>
      </template>
    </BaseModal>
  </BaseCard>
</template>

<style scoped>
.form {
  display: grid;
  gap: 12px;
}
.count {
  max-width: 120px;
}
.muted {
  margin: 0;
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.table-wrap + .muted {
  margin-top: 10px;
}
.mono {
  font-family: var(--font-mono);
}
.check {
  display: flex;
  align-items: flex-start;
  gap: 8px;
}
.check small {
  display: block;
  font-weight: 400;
  color: var(--text-2);
  font-size: var(--fs-sm);
}
</style>
