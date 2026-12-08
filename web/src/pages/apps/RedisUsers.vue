<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { RedisUser } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { usePolling } from '../../composables/usePolling'
import { confirmDialog } from '../../state/confirm'
import { toast, toastError } from '../../state/toast'
import { dateOnly, dateTime } from '../../utils/format'

// "User theo project" on the Redis app's overview: every Go project's own
// Redis user in one place, with delete. They are created (and their password
// rotated) from the Redis card of each project's page.
const props = defineProps<{
  /** the default user needs a password; null = not known */
  passwordEnabled: boolean | null
}>()

const users = shallowRef<RedisUser[] | null>(null)
const error = ref('')
const deleting = ref('')

// Bumped when a delete answers, so that a poll already on its way is dropped.
let epoch = 0

const poll = usePolling(async (signal) => {
  const mine = epoch
  try {
    const list = await api.redisUsers({ signal })
    if (mine !== epoch) return
    users.value = list
    error.value = ''
  } catch (e) {
    if (isHandled(e) || mine !== epoch) return
    if (!users.value) error.value = errorMessage(e)
  }
}, 15_000)

const sorted = computed(() => [...(users.value ?? [])].sort((a, b) => a.name.localeCompare(b.name)))

async function remove(u: RedisUser): Promise<void> {
  if (deleting.value) return
  const ok = await confirmDialog({
    title: `Xóa user Redis ${u.name}?`,
    message:
      (u.project
        ? `Project ${u.name} sẽ mất quyền truy cập Redis, trừ khi nó dùng mật khẩu mặc định của Redis. `
        : `Không còn Go project nào tên ${u.name}. `) +
      `Dữ liệu (các khóa bắt đầu bằng ${u.prefix}) vẫn còn trong Redis.`,
    confirmText: 'Xóa user',
    danger: true,
  })
  if (!ok) return
  deleting.value = u.name
  try {
    await api.redisUserDelete(u.name)
    epoch++
    users.value = (users.value ?? []).filter((x) => x.name !== u.name)
    toast.success(`Đã xóa user Redis ${u.name}`)
  } catch (e) {
    toastError(e)
  } finally {
    deleting.value = ''
    poll.refresh()
  }
}
</script>

<template>
  <BaseCard title="User theo project" subtitle="Mỗi Go project một user riêng, chỉ thấy các khóa có tiền tố của nó">
    <div class="ru">
      <div v-if="!users && error" class="ru-error">
        <p>Không tải được danh sách: {{ error }}</p>
        <BaseButton size="sm" @click="poll.refresh()">Thử lại</BaseButton>
      </div>

      <div v-else-if="!users" class="skeleton-stack" aria-hidden="true">
        <SkeletonBlock width="55%" />
        <SkeletonBlock width="40%" />
      </div>

      <p v-else-if="sorted.length === 0" class="ru-empty">
        Chưa project nào có user Redis riêng. Tạo ở thẻ “Redis” trong trang của từng
        <RouterLink :to="{ name: 'projects' }">Go project</RouterLink>.
      </p>

      <ul v-else class="ru-list">
        <li v-for="u in sorted" :key="u.name" class="ru-row">
          <div class="ru-main">
            <RouterLink
              v-if="u.project"
              class="ru-name is-link"
              :to="{ name: 'project-detail', params: { name: u.name } }"
            >
              {{ u.name }}
            </RouterLink>
            <span v-else class="ru-name">{{ u.name }}</span>
            <span class="ru-sub">
              tiền tố <code>{{ u.prefix }}</code>
              · <span :title="dateTime(u.created)">tạo {{ dateOnly(u.created) }}</span>
              <template v-if="!u.project"> · không còn project này</template>
            </span>
          </div>
          <button
            type="button"
            class="icon-btn icon-btn-sm is-danger"
            :title="`Xóa user Redis ${u.name}`"
            :aria-label="`Xóa user Redis ${u.name}`"
            :disabled="!!deleting"
            @click="remove(u)"
          >
            <span v-if="deleting === u.name" class="spinner" aria-hidden="true" />
            <AppIcon v-else name="trash" :size="15" />
          </button>
        </li>
      </ul>

      <p v-if="props.passwordEnabled === false && sorted.length > 0" class="ru-warn">
        <AppIcon name="alert" :size="14" />
        <span>
          Redis đang không yêu cầu mật khẩu: ai cũng vào được bằng user mặc định, nên các user riêng chưa bảo vệ được gì.
        </span>
      </p>
    </div>
  </BaseCard>
</template>

<style scoped>
.ru {
  display: grid;
  gap: 12px;
}
.ru-error {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 14px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.ru-error p {
  flex: 1 1 200px;
}
.ru-empty {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.ru-list {
  display: grid;
  margin: 0;
  padding: 0;
  list-style: none;
}
.ru-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 0;
  border-top: 1px solid var(--border);
}
.ru-row:first-child {
  padding-top: 0;
  border-top: 0;
}
.ru-row:last-child {
  padding-bottom: 0;
}
.ru-main {
  flex: 1;
  display: grid;
  min-width: 0;
}
.ru-name {
  width: fit-content;
  max-width: 100%;
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  font-weight: 600;
  color: var(--text);
  overflow-wrap: anywhere;
}
.ru-name.is-link {
  text-decoration: none;
  border-radius: 2px;
}
.ru-name.is-link:hover {
  color: var(--accent);
  text-decoration: underline;
  text-underline-offset: 2px;
}
.ru-sub {
  font-size: var(--fs-xs);
  color: var(--text-2);
  overflow-wrap: anywhere;
}
.ru-sub code {
  font-family: var(--font-mono);
  color: var(--text);
}
.icon-btn.is-danger:hover:not(:disabled) {
  background: var(--danger-soft);
  color: var(--danger);
}
.ru-warn {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  padding-top: 10px;
  border-top: 1px solid var(--border);
  font-size: var(--fs-sm);
  color: var(--warn);
}
.ru-warn .icon {
  flex: none;
  margin-top: 3px;
}
</style>
