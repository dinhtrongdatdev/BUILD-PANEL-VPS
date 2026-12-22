<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import { bytes } from '../../utils/format'
import { shownPath } from './paths'
import { keepBoth, numbered, overwrite, skip, uploads } from './uploads'

// Asks what to do with files whose name is already taken where they are
// uploaded: replace the existing file, keep both (the new one gets a number),
// or leave the existing one alone. It opens by itself when such a file comes
// up; closed, the same choices stay on the upload queue's lines.
const conflicts = computed(() => uploads.filter((u) => u.status === 'exists'))
const open = ref(false)
let seen = 0

watch(
  () => conflicts.value.length,
  (n) => {
    if (n > seen) open.value = true // a new one: ask again
    if (n === 0) open.value = false
    seen = n
  },
)

function all(fn: (id: number) => void): void {
  for (const u of [...conflicts.value]) fn(u.id)
}
</script>

<template>
  <BaseModal :open="open && conflicts.length > 0" title="Tệp đã có sẵn" size="lg" @close="open = false">
    <p class="lead">
      {{ conflicts.length === 1 ? 'Thư mục đã có một tệp cùng tên.' : `Có ${conflicts.length} tệp trùng tên với tệp đã có.` }}
      Tệp cũ chưa bị thay đổi; chọn cách xử lý:
    </p>
    <ul class="list">
      <li v-for="u in conflicts" :key="u.id" class="row">
        <div class="what">
          <span class="name">{{ u.name }}</span>
          <span class="sub">{{ shownPath(u.dir) }} · tệp mới {{ bytes(u.total) }}</span>
        </div>
        <div class="acts">
          <BaseButton size="sm" variant="danger" @click="overwrite(u.id)">Ghi đè</BaseButton>
          <BaseButton size="sm" :title="`Lưu tệp mới thành ${numbered(u.base ?? u.name, (u.copy ?? 0) + 1)}`" @click="keepBoth(u.id)">
            Giữ cả hai
          </BaseButton>
          <BaseButton size="sm" variant="ghost" @click="skip(u.id)">Bỏ qua</BaseButton>
        </div>
      </li>
    </ul>
    <p class="muted">“Giữ cả hai” lưu tệp mới với số thứ tự, ví dụ <code>{{ numbered('index.php', 1) }}</code>.</p>
    <template v-if="conflicts.length > 1" #footer>
      <BaseButton variant="ghost" @click="all(skip)">Bỏ qua tất cả</BaseButton>
      <BaseButton @click="all(keepBoth)">Giữ cả hai tất cả</BaseButton>
      <BaseButton variant="danger" @click="all(overwrite)">Ghi đè tất cả</BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.lead {
  margin: 0 0 10px;
}
.list {
  display: grid;
  gap: 0;
  max-height: 50vh;
  overflow: auto;
  margin: 0;
  padding: 0;
  list-style: none;
  border: 1px solid var(--border);
  border-radius: var(--radius);
}
.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 8px 10px;
}
.row + .row {
  border-top: 1px solid var(--border);
}
.what {
  display: grid;
  min-width: 0;
}
.name {
  font-weight: 600;
  overflow-wrap: anywhere;
}
.sub,
.muted {
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.muted {
  margin: 10px 0 0;
}
.acts {
  display: flex;
  gap: 6px;
}
</style>
