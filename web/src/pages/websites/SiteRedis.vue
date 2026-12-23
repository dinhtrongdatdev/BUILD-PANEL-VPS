<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import { api } from '../../api'
import { ApiError, errorMessage, isHandled } from '../../api/http'
import type { RedisGroup, Site } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import FormField from '../../components/ui/FormField.vue'
import { toast } from '../../state/toast'
import { bytes, num } from '../../utils/format'
import RedisKeys from '../redis/RedisKeys.vue'

// Tab "Redis" of a website: which keys are its own (told once), then those
// keys with "Xóa cache".
const props = defineProps<{ site: Site }>()
const emit = defineEmits<{ changed: [] }>()

const groups = shallowRef<RedisGroup[] | null>(null)
const missing = ref(false)
const error = ref('')
const prefix = ref(props.site.redis_prefix)
const problem = ref('')
const saving = ref(false)
const editing = ref(false)

const open = computed(() => editing.value || !props.site.redis_prefix)
/** prefixes in Redis that are nobody's yet */
const free = computed(() => (groups.value ?? []).filter((g) => g.prefix && !g.project && (!g.site || g.site === props.site.name)).slice(0, 8))

onMounted(async () => {
  try {
    groups.value = (await api.redisOverview()).groups
  } catch (e) {
    if (e instanceof ApiError && e.code === 'not_installed') missing.value = true
    else if (!isHandled(e)) error.value = errorMessage(e)
  }
})

async function save(to: string): Promise<void> {
  problem.value = ''
  if (to && !/^[A-Za-z0-9:_.-]{1,64}$/.test(to)) {
    problem.value = 'Chỉ gồm chữ, số và : _ . - (tối đa 64 ký tự)'
    return
  }
  saving.value = true
  try {
    await api.siteRedisPrefix(props.site.name, to)
    toast.success(to ? 'Đã lưu tiền tố' : 'Đã bỏ tiền tố')
    prefix.value = to
    editing.value = false
    emit('changed')
  } catch (e) {
    if (!isHandled(e)) problem.value = errorMessage(e)
  } finally {
    saving.value = false
  }
}

function edit(): void {
  prefix.value = props.site.redis_prefix
  problem.value = ''
  editing.value = true
}
</script>

<template>
  <div class="stack">
    <AlertBox v-if="missing" tone="info">
      VPS chưa cài Redis.
      <RouterLink :to="{ name: 'app-detail', params: { name: 'redis' } }">Cài trong Ứng dụng → Redis</RouterLink>
    </AlertBox>
    <template v-else>
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <BaseCard v-if="open" title="Khóa Redis của website này"
        subtitle="Cho panel biết khóa nào là của website, để xóa cache mà không đụng tới website khác">
        <form class="form" novalidate @submit.prevent="save(prefix.trim())">
          <div v-if="free.length" class="free">
            <span class="muted">Đang có trong Redis:</span>
            <button v-for="g in free" :key="g.prefix" type="button" class="pick" :aria-pressed="prefix === g.prefix" @click="prefix = g.prefix">
              <span class="mono">{{ g.prefix }}</span> {{ num(g.keys) }} khóa, {{ bytes(g.bytes) }}
            </button>
          </div>
          <FormField v-slot="f" label="Tiền tố khóa" :error="problem"
            hint="Phải giống trong app. WordPress: WP_REDIS_PREFIX trong wp-config.php. Laravel: REDIS_PREFIX trong .env. App chưa đặt thì nên đặt riêng cho từng website.">
            <input :id="f.id" v-model="prefix" class="input is-mono prefix" type="text" autocomplete="off" autocapitalize="none" spellcheck="false"
              maxlength="64" placeholder="shop:" :disabled="saving" :aria-invalid="f.invalid || undefined" :aria-describedby="f.describedby" />
          </FormField>
          <div class="actions">
            <BaseButton type="submit" variant="primary" :loading="saving" :disabled="!prefix.trim()">Lưu</BaseButton>
            <BaseButton v-if="editing" :disabled="saving" @click="editing = false">Hủy</BaseButton>
            <BaseButton v-if="editing" :disabled="saving" @click="save('')">Bỏ tiền tố</BaseButton>
          </div>
        </form>
      </BaseCard>
      <template v-else>
        <RedisKeys :key="site.redis_prefix" :scope="{ site: site.name }" :prefix="site.redis_prefix" />
        <p class="muted">
          Tiền tố của website: <span class="mono">{{ site.redis_prefix }}</span> ·
          <button type="button" class="link" @click="edit">Đổi tiền tố</button>
        </p>
      </template>
    </template>
  </div>
</template>

<style scoped>
.form {
  display: grid;
  gap: 14px;
}
.free,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.pick {
  min-height: 34px;
  padding: 4px 12px;
  border: 1px solid var(--border);
  border-radius: 999px;
  background: none;
  color: var(--text-2);
  font: inherit;
  font-size: var(--fs-sm);
  cursor: pointer;
}
.pick .mono {
  color: var(--text);
}
.pick[aria-pressed='true'] {
  border-color: var(--accent);
  background: var(--accent-soft);
}
.prefix {
  max-width: 320px;
}
.mono {
  font-family: var(--font-mono);
}
.muted {
  margin: 0;
  color: var(--text-2);
  font-size: var(--fs-sm);
}
</style>
