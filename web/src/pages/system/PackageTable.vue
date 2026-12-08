<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import type { PackageUpdate } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import { num } from '../../utils/format'
import { originShort } from './shared'

// The packages that have a newer version: security fixes first, then by name.
// "Tất cả" / "Bảo mật" and a search by name narrow the list; it shows 50 rows
// at a time.
const props = defineProps<{ packages: PackageUpdate[] }>()

const PAGE = 50

const filter = ref<'all' | 'security'>('all')
const query = ref('')
const limit = ref(PAGE)
const searchId = useId()

watch([filter, query], () => {
  limit.value = PAGE
})

const sorted = computed(() =>
  [...props.packages].sort((a, b) => Number(b.security) - Number(a.security) || a.name.localeCompare(b.name)),
)
const securityCount = computed(() => props.packages.filter((p) => p.security).length)
const needle = computed(() => query.value.trim().toLowerCase())
const matched = computed(() =>
  sorted.value.filter(
    (p) => (filter.value === 'all' || p.security) && (!needle.value || p.name.toLowerCase().includes(needle.value)),
  ),
)
const shown = computed(() => matched.value.slice(0, limit.value))
const rest = computed(() => matched.value.length - shown.value.length)
</script>

<template>
  <div class="pkgs">
    <div class="toolbar">
      <div class="seg" role="group" aria-label="Lọc gói">
        <button type="button" class="seg-btn" :aria-pressed="filter === 'all'" @click="filter = 'all'">
          Tất cả ({{ num(packages.length) }})
        </button>
        <button type="button" class="seg-btn" :aria-pressed="filter === 'security'" @click="filter = 'security'">
          Bảo mật ({{ num(securityCount) }})
        </button>
      </div>
      <div class="search" role="search">
        <AppIcon name="search" />
        <label class="sr-only" :for="searchId">Tìm gói theo tên</label>
        <input
          :id="searchId"
          v-model="query"
          class="input"
          type="search"
          placeholder="Tìm theo tên gói…"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
        />
      </div>
    </div>

    <div class="table-wrap">
      <table class="table ptable">
        <thead>
          <tr>
            <th scope="col">Gói</th>
            <th scope="col">Phiên bản hiện tại → mới</th>
            <th scope="col">Nguồn</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="p in shown" :key="p.name">
            <td class="col-name">
              <span class="pname">{{ p.name }}</span>
              <BaseBadge v-if="p.security" tone="warn" class="psec">
                <AppIcon name="shield" :size="12" />
                Bảo mật
              </BaseBadge>
            </td>
            <td class="col-ver">
              <span v-if="p.current" class="pver is-old">{{ p.current }}</span>
              <BaseBadge v-else tone="accent" title="Gói mới, chưa được cài (thường là kernel mới)">mới</BaseBadge>
              <span class="parrow" aria-hidden="true">→</span>
              <span class="sr-only">lên</span>
              <span class="pver">{{ p.candidate || '–' }}</span>
            </td>
            <td class="col-origin" :title="p.origin || undefined">{{ originShort(p.origin) }}</td>
          </tr>
          <tr v-if="!shown.length">
            <td colspan="3" class="pnone">
              {{
                needle
                  ? `Không có gói nào khớp “${query.trim()}”.`
                  : 'Không có bản vá bảo mật nào trong danh sách.'
              }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div class="table-foot">
      <span role="status">
        {{
          matched.length === packages.length
            ? `${num(shown.length)} / ${num(packages.length)} gói`
            : `${num(shown.length)} / ${num(matched.length)} gói khớp`
        }}
      </span>
      <BaseButton v-if="rest > 0" size="sm" @click="limit += PAGE">
        Xem thêm {{ num(Math.min(PAGE, rest)) }} gói
        <AppIcon name="chevron-down" :size="14" />
      </BaseButton>
    </div>
  </div>
</template>

<style scoped>
.pkgs {
  border-top: 1px solid var(--border);
}
.col-name {
  min-width: 160px;
}
.pname {
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  font-weight: 600;
  overflow-wrap: anywhere;
}
.psec {
  margin-left: 8px;
  vertical-align: 1px;
}
.col-ver {
  min-width: 200px;
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
}
.pver {
  overflow-wrap: anywhere;
}
.pver.is-old {
  color: var(--text-2);
}
.parrow {
  margin: 0 6px;
  color: var(--text-3);
  font-family: var(--font-sans);
}
.col-origin {
  white-space: nowrap;
  color: var(--text-2);
}
.pnone {
  padding: 20px 16px;
  text-align: center;
  color: var(--text-2);
}
.ptable tbody tr:has(.pnone):hover td {
  background: none;
}
</style>
