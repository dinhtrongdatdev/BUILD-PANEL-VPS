<script setup lang="ts">
import { ref } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { CloudflareProblem, Site } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import { toast } from '../../state/toast'
import { CLOUDFLARE_FIX, problemReason } from './cloudflare'

// "Chỉ nhận từ Cloudflare" of a website: one button. The server looks at the
// domains' DNS first, and leaves the website as it is when one of them does
// not go through Cloudflare (its visitors would be shut out).
const props = defineProps<{ site: Site }>()
const emit = defineEmits<{ changed: [] }>()

const saving = ref(false)
const error = ref('')
const problems = ref<CloudflareProblem[]>([])

async function toggle(): Promise<void> {
  const on = !props.site.cloudflare_only
  saving.value = true
  error.value = ''
  problems.value = []
  try {
    const r = await api.sitesCloudflare([props.site.name], on)
    problems.value = r.problems
    if (r.done) {
      toast.success(on ? 'Đã bật: website chỉ nhận khách qua Cloudflare' : 'Đã tắt: website nhận khách từ mọi nơi')
      emit('changed')
    } else if (r.skipped) {
      error.value = 'Website đang dùng file nginx tự viết nên panel không thêm phần chặn này được.'
    }
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <BaseCard title="Chỉ nhận từ Cloudflare" subtitle="Chặn kẻ tấn công đi vòng qua Cloudflare, vào thẳng IP của VPS">
    <template #actions>
      <BaseButton size="sm" :loading="saving" @click="toggle">{{ site.cloudflare_only ? 'Tắt' : 'Bật' }}</BaseButton>
    </template>
    <AlertBox v-if="error" tone="danger" class="note">{{ error }}</AlertBox>
    <AlertBox v-if="problems.length" tone="warn" class="note">
      Chưa bật, vì các tên miền này chưa đi qua Cloudflare và khách sẽ bị chặn:
      <ul class="bad">
        <li v-for="p in problems.slice(0, 5)" :key="p.domain"><strong>{{ p.domain }}</strong>: {{ problemReason(p) }}</li>
        <li v-if="problems.length > 5">và {{ problems.length - 5 }} tên miền khác</li>
      </ul>
      {{ CLOUDFLARE_FIX }}
    </AlertBox>
    <p class="now" :class="{ off: !site.cloudflare_only }">
      {{ site.cloudflare_only ? 'Đang bật' : 'Đang tắt: ai biết IP của VPS cũng vào thẳng được' }}
    </p>
    <p class="muted">
      Dùng khi tên miền đã bật đám mây màu cam trên Cloudflare. Panel tự kiểm tra trước khi bật; việc cấp SSL vẫn hoạt động.
    </p>
  </BaseCard>
</template>

<style scoped>
.note {
  margin-bottom: 10px;
}
.bad {
  margin: 4px 0;
  padding-left: 18px;
  overflow-wrap: anywhere;
}
.now {
  margin: 0 0 6px;
  font-weight: 600;
}
.now.off {
  color: var(--text-2);
  font-weight: 400;
}
.muted {
  margin: 0;
  color: var(--text-2);
  font-size: var(--fs-sm);
}
</style>
