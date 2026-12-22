<script setup lang="ts">
// The parts of "Giám sát", each a page of its own (/health, /health/traffic,
// /health/attacks, /health/incidents): drawn as the same tab bar as the other modules' tabs,
// but every tab is a link, so a part can be opened, bookmarked or shared by URL.
const TABS = [
  { name: 'health', label: 'Tình trạng' },
  { name: 'health-traffic', label: 'Lưu lượng' },
  { name: 'health-attacks', label: 'Tấn công 24h' },
  { name: 'health-incidents', label: 'Nhật ký sự cố' },
] as const
</script>

<template>
  <nav class="tabs" aria-label="Các phần của Giám sát">
    <RouterLink
      v-for="t in TABS"
      :key="t.name"
      v-slot="{ href, navigate, isExactActive }"
      :to="{ name: t.name }"
      custom
    >
      <a :href="href" class="tab" :aria-current="isExactActive ? 'page' : undefined" @click="navigate">
        {{ t.label }}
      </a>
    </RouterLink>
  </nav>
</template>

<style scoped>
.tab {
  display: inline-flex;
  align-items: center;
  text-decoration: none;
}
.tab[aria-current='page'] {
  color: var(--accent);
  border-bottom-color: var(--accent);
}
</style>
