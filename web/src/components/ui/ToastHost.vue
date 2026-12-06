<script setup lang="ts">
import { dismissToast, toasts } from '../../state/toast'
import AppIcon from './AppIcon.vue'
import type { IconName } from './icons'

const ICON: Record<string, IconName> = { success: 'check-circle', error: 'x-circle', info: 'info' }
</script>

<template>
  <Teleport to="body">
    <div class="toast-host" role="region" aria-label="Thông báo" aria-live="polite" aria-relevant="additions">
      <TransitionGroup name="toast">
        <div
          v-for="t in toasts"
          :key="t.id"
          class="toast"
          :class="`toast-${t.kind}`"
          :role="t.kind === 'error' ? 'alert' : 'status'"
        >
          <AppIcon :name="ICON[t.kind]" :size="18" />
          <p class="toast-text">{{ t.message }}</p>
          <button type="button" class="icon-btn icon-btn-sm" aria-label="Đóng thông báo" @click="dismissToast(t.id)">
            <AppIcon name="close" :size="14" />
          </button>
        </div>
      </TransitionGroup>
    </div>
  </Teleport>
</template>
