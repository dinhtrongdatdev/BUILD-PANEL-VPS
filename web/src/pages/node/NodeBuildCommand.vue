<script setup lang="ts">
import { computed } from 'vue'
import type { Project } from '../../api/types'
import CopyValue from '../database/CopyValue.vue'
import { buildCommand } from './shared'

// The command that installs a project's packages and builds it on the
// server, for the administrator to paste into the panel's Terminal.
const props = defineProps<{ project: Project }>()
const command = computed(() => buildCommand(props.project))
</script>

<template>
  <div class="build">
    <CopyValue label="Lệnh build" :value="command" />
    <ul class="notes">
      <li>
        Dán vào <RouterLink :to="{ name: 'terminal' }">Terminal</RouterLink> của panel và giữ tab mở tới khi xong. Lệnh chạy
        bằng user <code>{{ project.user }}</code>, không phải root.
      </li>
      <li>Báo <code>Killed</code> hoặc <code>heap out of memory</code> là VPS thiếu RAM: hãy build ở máy khác.</li>
      <li v-if="!project.node">
        Công cụ build phải cài chung cho máy, ví dụ <code>apt-get install -y cargo</code>; bản cài trong <code>/root</code>
        thì user của project không dùng được.
      </li>
    </ul>
  </div>
</template>

<style scoped>
.build {
  display: grid;
  gap: 8px;
  margin-top: 8px;
}
.notes {
  margin: 0;
  padding-left: 18px;
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.notes code {
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
</style>
