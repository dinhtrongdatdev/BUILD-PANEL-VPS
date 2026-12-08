<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import ElevateDialog from './components/ElevateDialog.vue'
import GateClosed from './components/GateClosed.vue'
import ConfirmDialog from './components/ui/ConfirmDialog.vue'
import ToastHost from './components/ui/ToastHost.vue'
import { session } from './state/session'

// Until the first navigation resolves (it waits for /api/auth/me) there is
// nothing to render yet.
const booting = ref(true)
void useRouter()
  .isReady()
  .catch(() => undefined)
  .then(() => {
    booting.value = false
  })
</script>

<template>
  <GateClosed v-if="session.gateClosed" />
  <template v-else>
    <div v-if="booting" class="app-boot" role="status">
      <span class="spinner spinner-lg" aria-hidden="true" />
      <span class="sr-only">Đang tải…</span>
    </div>
    <RouterView />
  </template>
  <ToastHost />
  <ConfirmDialog />
  <ElevateDialog />
</template>
