<script setup lang="ts">
import { onMounted } from 'vue'
import { api } from '../../api'
import type { LoginAttempt } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { usePagedList } from '../../composables/usePagedList'
import { dateTime, num, userAgentShort } from '../../utils/format'

const PAGE_SIZE = 50

const { items, nextBefore, loaded, loading, loadingMore, error, reload, more } = usePagedList<LoginAttempt>((before) =>
  api.logins({ before, limit: PAGE_SIZE }),
)

onMounted(reload)
</script>

<template>
  <section class="card" aria-label="Nhật ký đăng nhập">
    <div class="toolbar">
      <p class="toolbar-text">Các lần đăng nhập vào panel, kể cả những lần thất bại.</p>
      <BaseButton :loading="loading && loaded" @click="reload">
        <template #icon><AppIcon name="refresh" :size="14" /></template>
        Làm mới
      </BaseButton>
    </div>

    <EmptyState v-if="error && !loaded" icon="alert" title="Không tải được nhật ký đăng nhập">
      {{ error }}
      <template #actions><BaseButton @click="reload">Thử lại</BaseButton></template>
    </EmptyState>

    <EmptyState v-else-if="loaded && items.length === 0" icon="logs" title="Chưa có lần đăng nhập nào" />

    <template v-else>
      <AlertBox v-if="error" tone="danger" class="toolbar-note">{{ error }}</AlertBox>
      <div class="table-wrap" :class="{ 'is-refreshing': loading && loaded }" :aria-busy="loading">
        <table class="table">
          <thead>
            <tr>
              <th scope="col">Thời gian</th>
              <th scope="col">IP</th>
              <th scope="col">Tài khoản</th>
              <th scope="col">Kết quả</th>
              <th scope="col">Lý do</th>
              <th scope="col">Trình duyệt</th>
            </tr>
          </thead>
          <tbody>
            <template v-if="loaded">
              <tr v-for="row in items" :key="row.id">
                <td class="is-nowrap is-num-left">{{ dateTime(row.time) }}</td>
                <td class="is-mono">{{ row.ip || '–' }}</td>
                <td class="is-strong">{{ row.username || '–' }}</td>
                <td>
                  <BaseBadge :tone="row.ok ? 'ok' : 'danger'">
                    <AppIcon :name="row.ok ? 'check' : 'close'" :size="14" />
                    {{ row.ok ? 'Thành công' : 'Thất bại' }}
                  </BaseBadge>
                </td>
                <td class="is-wrap is-muted">{{ row.reason || '–' }}</td>
                <td class="is-nowrap" :title="row.user_agent || undefined">{{ userAgentShort(row.user_agent) }}</td>
              </tr>
            </template>
            <SkeletonRows v-else :cols="6" :rows="8" />
          </tbody>
        </table>
      </div>
      <div v-if="loaded" class="table-foot">
        <span class="table-count">Đang hiển thị {{ num(items.length) }} dòng</span>
        <BaseButton v-if="nextBefore" :loading="loadingMore" @click="more">Tải thêm</BaseButton>
        <span v-else class="table-end">Đã hết nhật ký</span>
      </div>
    </template>
  </section>
</template>
