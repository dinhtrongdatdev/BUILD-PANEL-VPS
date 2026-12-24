<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../../api'
import type { Site } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import { fromMB } from '../../utils/format'
import type { Tone } from '../database/shared'

// A PHP website's own php-fpm: the release it runs, its account, the memory
// it uses against its limit, and the actions on it (restart, empty the page
// cache, give the folder back to the website's account).
const props = defineProps<{ site: Site }>()
const emit = defineEmits<{ changed: [] }>()

const php = computed(() => props.site.php_state ?? null)
const STATES: Record<string, { label: string; tone: Tone }> = {
  active: { label: 'Đang chạy', tone: 'ok' },
  inactive: { label: 'Đã dừng', tone: 'neutral' },
  failed: { label: 'Lỗi', tone: 'danger' },
  absent: { label: 'Chưa tạo', tone: 'neutral' },
}
const state = computed(() => STATES[php.value?.state ?? 'absent'] ?? { label: php.value?.state ?? '', tone: 'neutral' as Tone })
const busy = ref('')

async function run(what: 'restart' | 'purge' | 'perms'): Promise<void> {
  if (busy.value) return
  if (what === 'perms') {
    const ok = await confirmDialog({
      title: 'Trao lại thư mục cho website?',
      message: `Mọi file trong ${props.site.root} thuộc về user ${php.value?.user} (file tải lên bằng trình quản lý file hay SSH với user root sẽ được PHP ghi lại được). Thư mục chỉ user này và nginx đọc được.`,
      confirmText: 'Trao lại',
    })
    if (!ok) return
  }
  busy.value = what
  try {
    if (what === 'perms') await api.siteFixPerms(props.site.name)
    else await api.sitePhpAction(props.site.name, what)
    toast.success(
      what === 'restart' ? 'Đã khởi động lại PHP của website' : what === 'purge' ? 'Đã xóa cache trang' : 'Đã trao lại thư mục',
    )
    emit('changed')
  } catch (e) {
    toastError(e)
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <BaseCard v-if="php" title="PHP" subtitle="php-fpm riêng của website: chạy bằng user riêng, giới hạn RAM riêng.">
    <dl class="kv">
      <div>
        <dt>Phiên bản</dt>
        <dd>
          PHP {{ php.version || site.php }}
          <BaseBadge v-if="!php.installed" tone="danger">Chưa cài</BaseBadge>
          <RouterLink class="side-link" :to="{ name: 'app-php', query: { tab: 'extensions', v: site.php } }">
            Extension
          </RouterLink>
        </dd>
      </div>
      <div>
        <dt>Trạng thái</dt>
        <dd>
          <BaseBadge :tone="state.tone">{{ state.label }}</BaseBadge>
        </dd>
      </div>
      <div>
        <dt>RAM</dt>
        <dd>{{ fromMB(php.memory_mb) }} / tối đa {{ fromMB(php.memory_max_mb) }}</dd>
      </div>
      <div>
        <dt>Tiến trình</dt>
        <dd>
          tối đa {{ php.children }} ({{ php.pm === 'ondemand' ? 'khởi động khi có truy cập' : 'giữ sẵn vài tiến trình' }}),
          {{ php.memory_limit_mb }} MB mỗi yêu cầu
        </dd>
      </div>
      <div>
        <dt>User</dt>
        <dd><code>{{ php.user }}</code></dd>
      </div>
      <div v-if="site.fastcgi_cache">
        <dt>Cache trang</dt>
        <dd>{{ fromMB(php.cache_mb) }}, giữ {{ site.cache_minutes || 10 }} phút</dd>
      </div>
    </dl>
    <div class="acts">
      <BaseButton size="sm" :loading="busy === 'restart'" :disabled="!!busy" @click="run('restart')">
        <template #icon><AppIcon name="restart" :size="14" /></template>
        Khởi động lại PHP
      </BaseButton>
      <BaseButton v-if="site.fastcgi_cache" size="sm" :loading="busy === 'purge'" :disabled="!!busy" @click="run('purge')">
        <template #icon><AppIcon name="trash" :size="14" /></template>
        Xóa cache trang
      </BaseButton>
      <BaseButton size="sm" variant="ghost" :loading="busy === 'perms'" :disabled="!!busy" @click="run('perms')">
        <template #icon><AppIcon name="permissions" :size="14" /></template>
        Sửa quyền thư mục
      </BaseButton>
    </div>
  </BaseCard>
</template>

<style scoped>
.kv {
  display: grid;
  grid-template-columns: max-content 1fr;
  gap: 8px 16px;
  margin: 0;
}
.kv > div {
  display: contents;
}
.kv dt {
  color: var(--text-2);
}
.kv dd {
  margin: 0;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.side-link {
  font-size: var(--fs-sm);
}
.acts {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 14px;
}
</style>
