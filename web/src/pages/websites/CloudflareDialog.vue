<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { CloudflareProblem, Site } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import { num } from '../../utils/format'
import { CLOUDFLARE_FIX, problemReason } from './cloudflare'

// "Chỉ nhận từ Cloudflare" for every website at once: the server switches it
// on where all the domains go through Cloudflare and says which do not.
const props = defineProps<{ open: boolean; sites: Site[] }>()
const emit = defineEmits<{ close: []; done: [] }>()

const busy = ref<'' | 'on' | 'off'>('')
const error = ref('')
const result = ref('')
const problems = ref<CloudflareProblem[]>([])

watch(
  () => props.open,
  (o) => {
    if (!o) return
    error.value = ''
    result.value = ''
    problems.value = []
  },
)

const active = computed(() => props.sites.filter((s) => s.cloudflare_only).map((s) => s.name))
const rest = computed(() => props.sites.filter((s) => !s.cloudflare_only).map((s) => s.name))
const left = computed(() => new Set(problems.value.map((p) => p.site)).size)

async function run(on: boolean): Promise<void> {
  busy.value = on ? 'on' : 'off'
  error.value = ''
  result.value = ''
  problems.value = []
  try {
    const r = await api.sitesCloudflare(on ? rest.value : active.value, on)
    problems.value = r.problems
    result.value = on ? `Đã bật cho ${num(r.done)} website.` : `Đã tắt cho ${num(r.done)} website.`
    if (r.skipped) result.value += ` ${num(r.skipped)} website dùng file nginx tự viết nên bỏ qua.`
    emit('done')
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <BaseModal :open="open" title="Chỉ nhận truy cập từ Cloudflare" :dismissible="!busy" @close="emit('close')">
    <div class="body">
      <p class="text">
        Kẻ tấn công biết IP của VPS có thể đi vòng qua Cloudflare. Bật mục này thì website chỉ trả lời khách đến từ
        Cloudflare, còn truy cập thẳng vào IP bị ngắt.
      </p>
      <p class="text">
        Panel kiểm tra DNS và <strong>chỉ bật cho website có mọi tên miền đang đi qua Cloudflare</strong>. Các website
        khác giữ nguyên.
      </p>
      <p class="count">Đang bật: {{ num(active.length) }}/{{ num(sites.length) }} website</p>
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <AlertBox v-if="result" tone="info">{{ result }}</AlertBox>
      <AlertBox v-if="problems.length" tone="warn">
        {{ num(left) }} website chưa bật được:
        <ul class="bad">
          <li v-for="p in problems" :key="`${p.site} ${p.domain}`"><strong>{{ p.domain }}</strong>: {{ problemReason(p) }}</li>
        </ul>
        {{ CLOUDFLARE_FIX }}
      </AlertBox>
    </div>
    <template #footer>
      <BaseButton v-if="active.length" :disabled="!!busy" :loading="busy === 'off'" @click="run(false)">Tắt tất cả</BaseButton>
      <BaseButton variant="primary" :disabled="!!busy || !rest.length" :loading="busy === 'on'" @click="run(true)">
        Kiểm tra và bật
      </BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.body {
  display: grid;
  gap: 10px;
}
.text,
.count {
  margin: 0;
}
.count {
  font-weight: 600;
}
.bad {
  max-height: 200px;
  margin: 4px 0;
  padding-left: 18px;
  overflow: auto;
  overflow-wrap: anywhere;
}
</style>
