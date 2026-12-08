<script setup lang="ts">
import { computed, useId } from 'vue'
import type { Job, ServiceInfo } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import { fromMB } from '../../utils/format'
import ServiceControls from '../database/ServiceControls.vue'
import ServiceInstall from '../database/ServiceInstall.vue'
import AppJobStrip from './AppJobStrip.vue'
import { appInfo, appTitle, isServiceUp, serviceState, versionText } from './catalog'
import ServiceBootSwitch from './ServiceBootSwitch.vue'

// One app on the "Ứng dụng" list: what it is, its state, and the everyday
// controls. `job` is the job running on it (install, upgrade, uninstall).
const props = defineProps<{ service: ServiceInfo; job: Job | null }>()
const emit = defineEmits<{
  /** an action answered: the list should be asked again */
  changed: []
  enabled: [enabled: boolean]
  /** an install was started from the card */
  started: [job: Job]
  /** show the log of the running job */
  open: [job: Job]
}>()

const titleId = useId()
const info = computed(() => appInfo(props.service.name))
const title = computed(() => appTitle(props.service))
const state = computed(() => serviceState(props.service))
const up = computed(() => props.service.installed && isServiceUp(props.service.state))
const version = computed(() => versionText(props.service))
const detail = computed(() => ({ name: 'app-detail', params: { name: props.service.name } }))
</script>

<template>
  <article class="card app" :aria-labelledby="titleId">
    <header class="app-head">
      <span class="app-icon" aria-hidden="true"><AppIcon :name="info.icon" :size="22" /></span>
      <div class="app-heading">
        <h2 :id="titleId" class="app-title">
          <RouterLink class="app-link" :to="detail">{{ title }}</RouterLink>
        </h2>
        <p v-if="info.description" class="app-desc">{{ info.description }}</p>
      </div>
      <BaseBadge class="app-state" :tone="state.tone">
        <span class="state-dot" aria-hidden="true" />
        {{ state.label }}
      </BaseBadge>
    </header>

    <dl v-if="service.installed" class="app-facts">
      <div>
        <dt>Phiên bản</dt>
        <dd>{{ version || '–' }}</dd>
      </div>
      <div>
        <dt>RAM đang dùng</dt>
        <dd>{{ up ? fromMB(service.memory_mb) : '–' }}</dd>
      </div>
    </dl>
    <p v-if="service.source" class="app-source">Nguồn: {{ service.source }}</p>

    <AppJobStrip v-if="job" :job="job" @open="emit('open', job)" />

    <ServiceBootSwitch
      v-if="service.installed"
      class="app-boot"
      :name="service.name"
      :title="title"
      :enabled="service.enabled"
      :disabled="!!job"
      @changed="emit('enabled', $event)"
    />

    <footer class="app-foot">
      <ServiceControls
        v-if="service.installed"
        :name="service.name"
        :title="title"
        :running="up"
        :disabled="!!job"
        @done="emit('changed')"
      />
      <ServiceInstall
        v-else-if="!job"
        compact
        :name="service.name"
        :title="title"
        :service="service"
        @started="emit('started', $event)"
      />
      <RouterLink
        class="btn btn-secondary btn-sm app-manage"
        :to="detail"
        :aria-label="`Quản lý ${title}`"
        title="Quản lý"
      >
        <AppIcon name="settings" :size="14" />
        <span class="btn-label">Quản lý</span>
      </RouterLink>
    </footer>
  </article>
</template>

<style scoped>
.app {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 16px;
  min-width: 0;
  /* the footer fits its buttons on one row by how wide the card is */
  container-type: inline-size;
}
.app-head {
  display: flex;
  align-items: flex-start;
  gap: 12px;
}
.app-icon {
  flex: none;
  display: grid;
  place-items: center;
  width: 40px;
  height: 40px;
  border-radius: var(--radius);
  background: var(--accent-soft);
  color: var(--accent);
}
.app-heading {
  flex: 1;
  min-width: 0;
}
.app-title {
  font-size: var(--fs-lg);
  font-weight: 600;
  line-height: 1.3;
}
.app-link {
  color: var(--text);
  text-decoration: none;
  border-radius: 2px;
}
.app-link:hover {
  color: var(--accent);
  text-decoration: underline;
  text-underline-offset: 2px;
}
.app-desc {
  margin-top: 2px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.app-state {
  flex: none;
}
.state-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}
.app-facts {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 24px;
  margin: 0;
}
.app-facts dt {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.app-facts dd {
  margin: 1px 0 0;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.app-source {
  margin-top: -6px;
  font-size: var(--fs-xs);
  color: var(--text-3);
  overflow-wrap: anywhere;
}
.app-foot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  margin-top: auto;
  padding-top: 12px;
  border-top: 1px solid var(--border);
}
.app-foot :deep(.svc-actions) {
  flex-wrap: nowrap;
}
.app-manage {
  flex: none;
  margin-left: auto;
}
/* Narrower cards: tighter buttons, then the controls without their icons,
   then "Quản lý" as its icon alone, so all of them stay on one row. */
@container (max-width: 412px) {
  .app-foot :deep(.btn-sm) {
    padding: 0 8px;
  }
}
@container (max-width: 396px) {
  .app-foot :deep(.svc-actions .btn > .icon) {
    display: none;
  }
}
@container (max-width: 336px) {
  .app-manage .btn-label {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
    white-space: nowrap;
  }
}
</style>
