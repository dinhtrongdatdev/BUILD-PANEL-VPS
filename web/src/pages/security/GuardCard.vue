<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { GuardSettingsResp } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonRows from '../../components/ui/SkeletonRows.vue'
import { num } from '../../utils/format'
import GuardDialog from './GuardDialog.vue'
import { GUARD_KINDS, minutesText, repeatText } from './guard'

// "Tự động chặn": the rules in force for banning attackers by themselves,
// one row per rule, and the dialog that changes them.

const data = shallowRef<GuardSettingsResp | null>(null)
const error = ref('')
const editing = ref(false)

async function load(): Promise<void> {
  try {
    data.value = await api.securityGuard()
    error.value = ''
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  }
}

onMounted(load)

const rows = computed(() => {
  const s = data.value?.settings
  if (!s) return []
  return GUARD_KINDS.flatMap((k) =>
    s[k.key].map((r, i) => ({ kind: k, first: i === 0, span: s[k.key].length, rule: r, key: `${k.key}-${i}` })),
  )
})

function onSaved(resp: GuardSettingsResp): void {
  data.value = resp
  editing.value = false
}
</script>

<template>
  <BaseCard
    id="tu-dong-chan"
    title="Tự động chặn"
    subtitle="Ngưỡng để tự chặn địa chỉ dò mật khẩu SSH, đăng nhập panel sai hoặc dò đường dẫn panel"
    flush
  >
    <template #actions>
      <BaseButton size="sm" :disabled="!data" @click="editing = true">
        <template #icon><AppIcon name="edit" :size="14" /></template>
        Chỉnh ngưỡng
      </BaseButton>
    </template>

    <EmptyState v-if="!data && error" icon="alert" title="Không tải được ngưỡng tự động chặn">
      {{ error }}
      <template #actions>
        <BaseButton @click="load">
          <template #icon><AppIcon name="refresh" :size="14" /></template>
          Thử lại
        </BaseButton>
      </template>
    </EmptyState>

    <SkeletonRows v-else-if="!data" :cols="4" :rows="4" />

    <template v-else>
      <div class="table-wrap">
        <table class="table gtable">
          <thead>
            <tr>
              <th scope="col">Loại tấn công</th>
              <th scope="col">Khi đạt</th>
              <th scope="col">Chặn lần đầu</th>
              <th scope="col">Tái phạm</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in rows" :key="r.key">
              <th v-if="r.first" scope="row" :rowspan="r.span" class="kind">
                <span class="kind-title">{{ r.kind.title }}</span>
                <span class="kind-scope">{{ r.kind.scope }}</span>
              </th>
              <td class="rule">{{ num(r.rule.fails) }} {{ r.kind.unit }} trong {{ minutesText(r.rule.window) }}</td>
              <td class="is-nowrap">{{ minutesText(r.rule.ban) }}</td>
              <td class="repeat">{{ repeatText(r.rule.ban) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p class="note">
        <AppIcon name="info" :size="14" />
        <span>
          IP đã đăng nhập SSH hoặc panel thành công trong 30 ngày qua không bao giờ bị chặn tự động. Đếm lại từ đầu sau
          mỗi lần chặn hoặc gỡ chặn.
        </span>
      </p>
    </template>

    <GuardDialog :open="editing" :current="data" @close="editing = false" @saved="onSaved" />
  </BaseCard>
</template>

<style scoped>
.gtable .kind {
  vertical-align: top;
  text-align: left;
  font-weight: normal;
}
.kind-title {
  display: block;
  font-size: var(--fs-sm);
  font-weight: 600;
  color: var(--text);
}
.kind-scope {
  display: block;
  font-size: var(--fs-xs);
  color: var(--text-2);
}
/* a rule below the first of its kind starts its row, but is not the first column */
.gtable td.rule {
  padding-left: 12px;
}
.repeat {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.note {
  display: flex;
  gap: 8px;
  align-items: flex-start;
  margin: 0;
  padding: 12px 16px;
  border-top: 1px solid var(--border);
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.note :deep(svg) {
  flex: none;
  margin-top: 2px;
}
</style>
