<script setup lang="ts">
import { computed } from 'vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import { theme } from '../../state/theme'
import { fileIconUrl } from './fileIcons'

// The icon of a file or folder, by its name (Next.js, Docker, .php, src/…).
// Decorative: what the entry is gets said in words beside it.
const props = withDefaults(defineProps<{ name: string; type: string; executable?: boolean; size?: number }>(), { size: 18 })
const url = computed(() => fileIconUrl(props, theme.value))
</script>

<template>
  <AppIcon v-if="type === 'link'" name="link" :size="size - 2" />
  <img v-else class="file-icon" :src="url" :width="size" :height="size" alt="" draggable="false" />
</template>

<style scoped>
.file-icon {
  flex: none;
  display: inline-block;
  vertical-align: middle;
}
</style>
