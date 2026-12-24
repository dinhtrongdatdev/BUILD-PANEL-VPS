<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api } from '../../api'
import type { AuditEntry, AuditVerifyResp } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { usePagedList } from '../../composables/usePagedList'
import { toastError } from '../../state/toast'
import { actionLabel } from '../../utils/actions'
import { dateTime, num } from '../../utils/format'

const PAGE_SIZE = 50
const DEBOUNCE_MS = 300

const query = ref('')
/** the query the rows on screen were fetched with */
const applied = ref('')

const { items, nextBefore, loaded, loading, loadingMore, error, reload, more } = usePagedList<AuditEntry>((before) =>
  api.audit({ before, limit: PAGE_SIZE, q: applied.value }),
)

let debounce: number | undefined

function search(): void {
  window.clearTimeout(debounce)
  applied.value = query.value.trim()
  void reload()
}

watch(query, () => {
  window.clearTimeout(debounce)
  debounce = window.setTimeout(search, DEBOUNCE_MS)
})

onMounted(reload)
onBeforeUnmount(() => window.clearTimeout(debounce))

// ---- hash-chain verification ----

const verifying = ref(false)
const verdict = ref<AuditVerifyResp | null>(null)

async function verify(): Promise<void> {
  if (verifying.value) return
  verifying.value = true
  verdict.value = null
  try {
    verdict.value = await api.auditVerify()
  } catch (e) {
    toastError(e)
  } finally {
    verifying.value = false
  }
}
</script>

<template>
  <section class="card" aria-label="Nhật ký thao tác">
    <div class="toolbar">
      <form class="search" role="search" @submit.prevent="search">
        <AppIcon name="search" />
        <label class="sr-only" for="audit-q">Tìm trong nhật ký thao tác</label>
        <input
          id="audit-q"
          v-model="query"
          class="input"
          type="search"
          placeholder="Tìm theo người, đối tượng, IP hoặc mã (site.update)…"
          autocomplete="off"
          spellcheck="false"
        />
      </form>
      <BaseButton :loading="verifying" @click="verify">
        <template #icon><AppIcon name="shield" :size="14" /></template>
        Kiểm tra nhật ký có bị sửa
      </BaseButton>
    </div>

    <div v-if="verdict" class="toolbar-note">
      <AlertBox v-if="verdict.ok" tone="ok">Chuỗi nhật ký nguyên vẹn ({{ num(verdict.count) }} dòng)</AlertBox>
      <AlertBox v-else tone="danger">
        <strong>Chuỗi nhật ký không còn nguyên vẹn.</strong>
        Dòng #{{ verdict.broken_at }} không khớp mã băm: nhật ký từ dòng này trở đi có thể đã bị sửa hoặc xóa
        (đã kiểm tra {{ num(verdict.count) }} dòng).
      </AlertBox>
    </div>

    <EmptyState v-if="error && !loaded" icon="alert" title="Không tải được nhật ký">
      {{ error }}
      <template #actions><BaseButton @click="reload">Thử lại</BaseButton></template>
    </EmptyState>

    <EmptyState v-else-if="loaded && items.length === 0" icon="logs" :title="applied ? 'Không có dòng nào khớp' : 'Chưa có thao tác nào'">
      {{ applied ? `Không tìm thấy kết quả cho “${applied}”.` : 'Các thao tác trên panel sẽ được ghi lại ở đây.' }}
    </EmptyState>

    <template v-else>
      <AlertBox v-if="error" tone="danger" class="toolbar-note">{{ error }}</AlertBox>
      <div class="table-wrap" :class="{ 'is-refreshing': loading && loaded }" :aria-busy="loading">
        <table class="table">
          <thead>
            <tr>
              <th scope="col">Thời gian</th>
              <th scope="col">Người thực hiện</th>
              <th scope="col">IP</th>
              <th scope="col">Hành động</th>
              <th scope="col">Đối tượng</th>
              <th scope="col">Chi tiết</th>
              <th scope="col">Kết quả</th>
            </tr>
          </thead>
          <tbody>
            <template v-if="loaded">
              <tr v-for="row in items" :key="row.id">
                <td class="is-nowrap is-num-left">{{ dateTime(row.time) }}</td>
                <td class="is-strong">{{ row.actor || '–' }}</td>
                <td class="is-mono">{{ row.ip || '–' }}</td>
                <td class="is-nowrap" :title="row.action">{{ actionLabel(row.action) }}</td>
                <td class="is-wrap">{{ row.target || '–' }}</td>
                <td class="is-wrap is-muted">{{ row.detail || '–' }}</td>
                <td>
                  <BaseBadge :tone="row.ok ? 'ok' : 'danger'">
                    <AppIcon :name="row.ok ? 'check' : 'close'" :size="14" />
                    {{ row.ok ? 'Thành công' : 'Thất bại' }}
                  </BaseBadge>
                </td>
              </tr>
            </template>
            <SkeletonRows v-else :cols="7" :rows="8" />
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
