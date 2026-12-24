<script setup lang="ts">
// The parts of a module when each is a page of its own: drawn as the tab bar
// of the other modules, but every tab is a link, so a part can be opened,
// bookmarked or shared by URL. A part with something to see carries a count.
defineProps<{ label: string; tabs: { name: string; label: string; count?: number }[] }>()
</script>

<template>
  <nav class="tabs" :aria-label="label">
    <RouterLink v-for="t in tabs" :key="t.name" v-slot="{ href, navigate, isExactActive }" :to="{ name: t.name }" custom>
      <a :href="href" class="tab" :aria-current="isExactActive ? 'page' : undefined" @click="navigate">
        {{ t.label }}
        <span v-if="t.count" class="n">{{ t.count }}</span>
      </a>
    </RouterLink>
  </nav>
</template>

<style scoped>
.tab {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  text-decoration: none;
}
.tab[aria-current='page'] {
  color: var(--accent);
  border-bottom-color: var(--accent);
}
.n {
  min-width: 20px;
  padding: 0 6px;
  border-radius: var(--radius-full);
  background: var(--surface-3);
  color: var(--text);
  font-size: var(--fs-xs);
  line-height: 1.6;
  text-align: center;
  font-variant-numeric: tabular-nums;
}
</style>
