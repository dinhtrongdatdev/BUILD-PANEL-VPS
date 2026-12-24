<script setup lang="ts">
import ThemeToggle from '../components/ThemeToggle.vue'
import BrandMark from '../components/ui/BrandMark.vue'
import BrandWord from '../components/ui/BrandWord.vue'
</script>

<template>
  <div class="auth">
    <div class="auth-tools"><ThemeToggle /></div>
    <main class="auth-main">
      <div class="auth-brand">
        <BrandMark :size="30" />
        <BrandWord :height="16" />
      </div>
      <RouterView />
      <p class="auth-foot">Bảng điều khiển VPS</p>
    </main>
  </div>
</template>
