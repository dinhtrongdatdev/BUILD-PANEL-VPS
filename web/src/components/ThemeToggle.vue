<script setup lang="ts">
import { theme, toggleTheme } from '../state/theme'
import AppIcon from './ui/AppIcon.vue'
</script>

<template>
  <button
    type="button"
    class="icon-btn"
    :aria-label="theme === 'dark' ? 'Chuyển sang giao diện sáng' : 'Chuyển sang giao diện tối'"
    :title="theme === 'dark' ? 'Giao diện sáng' : 'Giao diện tối'"
    @click="toggleTheme"
  >
    <AppIcon :name="theme === 'dark' ? 'sun' : 'moon'" :size="18" />
  </button>
</template>
