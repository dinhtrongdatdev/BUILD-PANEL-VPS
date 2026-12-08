<script setup lang="ts">
import { computed, useId } from 'vue'
import type { ServiceInfo } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import type { IconName } from '../../components/ui/icons'
import { appInfo } from './catalog'

// What installing an app does and which release to install: the part the
// install dialog (Ứng dụng) and the install card (an app's page, Cơ sở dữ
// liệu, Website) have in common. The parent owns the chosen release
// (v-model:version) and everything that happens after the button.
const props = withDefaults(
  defineProps<{
    name: string
    title: string
    service: ServiceInfo | null
    /** instead of the app's name, e.g. "MariaDB chưa được cài đặt" */
    heading?: string
    /** heading level: 2 on a card of the page, 3 inside a dialog */
    level?: 2 | 3
    /** an install is starting or running: the release can no longer be changed */
    disabled?: boolean
    /** instead of the catalog's */
    points?: string[]
    icon?: IconName
  }>(),
  { heading: '', level: 3 },
)
const version = defineModel<string>('version', { required: true })

const uid = useId()
const info = computed(() => appInfo(props.name))
const list = computed(() => (props.points?.length ? props.points : info.value.points))
/** release series to pick from (MariaDB); the first is the default */
const versions = computed(() => props.service?.versions ?? [])
</script>

<template>
  <div class="plan">
    <div class="plan-head">
      <span class="plan-icon" aria-hidden="true"><AppIcon :name="icon ?? info.icon" :size="22" /></span>
      <div class="plan-heading">
        <component :is="`h${level}`" class="plan-title">{{ heading || title }}</component>
        <p v-if="info.description" class="plan-desc">{{ info.description }}</p>
        <p v-if="service?.source" class="plan-source">Nguồn: {{ service.source }}</p>
      </div>
    </div>

    <div v-if="list.length" class="plan-block">
      <p class="field-label">Khi cài đặt, panel sẽ:</p>
      <ul class="plan-points">
        <li v-for="p in list" :key="p">
          <AppIcon name="check" :size="14" />
          <span>{{ p }}</span>
        </li>
      </ul>
    </div>

    <div v-if="versions.length" class="field plan-versions">
      <span :id="`${uid}-label`" class="field-label">Phiên bản</span>
      <div class="vers" role="radiogroup" :aria-labelledby="`${uid}-label`" :aria-describedby="`${uid}-hint`">
        <label
          v-for="(v, i) in versions"
          :key="v"
          class="ver"
          :class="{ 'is-on': version === v, 'is-locked': disabled }"
        >
          <input v-model="version" type="radio" :name="uid" :value="v" :disabled="disabled" />
          <span class="ver-text">
            <span class="ver-name">{{ title }} {{ v }}</span>
            <span class="ver-note">{{ i === 0 ? 'Mới nhất, khuyên dùng' : 'Dòng LTS cũ hơn' }}</span>
          </span>
          <AppIcon v-if="version === v" class="ver-mark" name="check-circle" :size="18" />
        </label>
      </div>
      <p :id="`${uid}-hint`" class="field-hint">
        Các bản LTS được hỗ trợ dài hạn; bản vá bảo mật trong cùng dòng được tự động cài.
      </p>
    </div>
  </div>
</template>

<style scoped>
/* its own container, so the release cards fold the same way in a card and in a dialog */
.plan {
  display: grid;
  gap: 14px;
  min-width: 0;
  container-type: inline-size;
}
.plan-head {
  display: flex;
  align-items: flex-start;
  gap: 12px;
}
.plan-icon {
  flex: none;
  display: grid;
  place-items: center;
  width: 40px;
  height: 40px;
  border-radius: var(--radius);
  background: var(--accent-soft);
  color: var(--accent);
}
.plan-heading {
  min-width: 0;
}
.plan-title {
  font-size: var(--fs-lg);
  font-weight: 600;
  line-height: 1.3;
  overflow-wrap: anywhere;
}
.plan-desc {
  margin-top: 2px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.plan-source {
  margin-top: 2px;
  font-size: var(--fs-xs);
  color: var(--text-3);
  overflow-wrap: anywhere;
}
.plan-block {
  display: grid;
  gap: 8px;
  padding: 12px 14px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--surface-2);
}
.plan-points {
  display: grid;
  gap: 6px;
  margin: 0;
  padding: 0;
  list-style: none;
  font-size: var(--fs-sm);
}
.plan-points li {
  display: flex;
  align-items: flex-start;
  gap: 8px;
}
.plan-points .icon {
  flex: none;
  margin-top: 3px;
  color: var(--ok);
}

/* the release: radio options drawn as cards, as the kind of a website */
.plan-versions {
  max-width: 560px;
}
.vers {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
  min-width: 0;
}
.ver {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  padding: 9px 12px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius);
  background: var(--surface);
  cursor: pointer;
  transition:
    border-color 0.12s ease,
    background-color 0.12s ease;
}
.ver:hover {
  border-color: var(--text-3);
}
.ver.is-on {
  border-color: var(--accent);
  background: var(--accent-soft);
  box-shadow: inset 0 0 0 1px var(--accent);
}
.ver.is-locked {
  cursor: not-allowed;
}
.ver.is-locked:not(.is-on) {
  opacity: 0.55;
}
.ver.is-locked:hover:not(.is-on) {
  border-color: var(--border-strong);
}
.ver input {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  margin: 0;
  opacity: 0;
  cursor: inherit;
}
.ver:has(input:focus-visible) {
  outline: 2px solid var(--focus);
  outline-offset: 2px;
}
.ver-text {
  flex: 1;
  display: grid;
  gap: 1px;
  min-width: 0;
}
.ver-name {
  font-size: var(--fs-sm);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.ver.is-on .ver-name {
  color: var(--accent);
}
.ver-note {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.ver-mark {
  flex: none;
  color: var(--accent);
}

@container (max-width: 340px) {
  .vers {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
