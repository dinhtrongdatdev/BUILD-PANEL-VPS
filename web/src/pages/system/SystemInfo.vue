<script setup lang="ts">
import { computed } from 'vue'
import type { SystemUpdates } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import { useNow } from '../../composables/useNow'
import { dateTime, duration } from '../../utils/format'
import { kernelPending, nameList, needsReboot, rebootReason } from './shared'

// "Thông tin": the operating system, the kernel that runs against the newest
// one installed, how long the VPS has been up and whether Ubuntu installs
// security updates by itself.
const props = defineProps<{
  status: SystemUpdates
  /** unix s of the answer `status` came in, so the uptime keeps counting */
  loadedAt: number
}>()
const emit = defineEmits<{ reboot: [] }>()

const now = useNow(60_000)

const uptime = computed(() => props.status.uptime_sec + Math.max(0, now.value - props.loadedAt))
const bootedAt = computed(() => (props.status.uptime_sec > 0 ? props.loadedAt - props.status.uptime_sec : 0))
const pending = computed(() => kernelPending(props.status))
const reboot = computed(() => needsReboot(props.status))
</script>

<template>
  <BaseCard title="Thông tin" subtitle="Hệ điều hành và kernel của VPS">
    <dl class="facts">
      <div class="fact">
        <dt><AppIcon name="server" :size="14" />Hệ điều hành</dt>
        <dd class="fact-value">{{ status.os || '–' }}</dd>
      </div>
      <div class="fact">
        <dt><AppIcon name="cpu" :size="14" />Kernel đang chạy</dt>
        <dd class="fact-value is-mono">{{ status.kernel_running || '–' }}</dd>
        <dd v-if="pending" class="fact-sub is-warn">
          Đã cài bản mới hơn: <span class="is-mono">{{ status.kernel_latest }}</span>
        </dd>
        <dd v-else-if="status.kernel_latest" class="fact-sub">Là bản mới nhất đã cài</dd>
      </div>
      <div class="fact">
        <dt><AppIcon name="clock" :size="14" />Thời gian chạy</dt>
        <dd class="fact-value">{{ status.uptime_sec > 0 ? duration(uptime) : '–' }}</dd>
        <dd v-if="bootedAt" class="fact-sub">Khởi động lúc {{ dateTime(bootedAt) }}</dd>
      </div>
      <div class="fact">
        <dt><AppIcon name="shield" :size="14" />Tự cài bản vá bảo mật</dt>
        <dd class="fact-value">
          <BaseBadge :tone="status.auto_security ? 'ok' : 'neutral'">{{ status.auto_security ? 'Bật' : 'Tắt' }}</BaseBadge>
        </dd>
        <dd class="fact-sub">
          {{
            status.auto_security
              ? 'Ubuntu tự cài bản vá bảo mật mỗi ngày.'
              : 'Bản vá bảo mật chỉ được cài khi bạn bấm cập nhật.'
          }}
        </dd>
      </div>
    </dl>

    <div v-if="reboot" class="reboot">
      <BaseBadge tone="warn">
        <AppIcon name="alert" :size="12" />
        Cần khởi động lại {{ rebootReason(status) }}
      </BaseBadge>
      <span v-if="status.reboot_packages.length" class="reboot-pkgs">
        Do các gói: <span class="is-mono">{{ nameList(status.reboot_packages) }}</span>
      </span>
      <button type="button" class="link reboot-go" @click="emit('reboot')">Khởi động lại…</button>
    </div>
  </BaseCard>
</template>

<style scoped>
.facts {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 210px), 1fr));
  gap: 14px 24px;
  margin: 0;
}
.fact {
  display: grid;
  align-content: start;
  gap: 3px;
  min-width: 0;
}
.fact dt {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: var(--fs-sm);
  font-weight: 500;
  color: var(--text-2);
}
.fact dd {
  margin: 0;
  min-width: 0;
}
.fact-value {
  font-size: var(--fs-lg);
  font-weight: 600;
  line-height: 1.35;
  overflow-wrap: anywhere;
  font-variant-numeric: tabular-nums;
}
.fact-sub {
  font-size: var(--fs-xs);
  color: var(--text-2);
  overflow-wrap: anywhere;
}
.fact-sub.is-warn {
  color: var(--warn);
  font-weight: 500;
}
.is-mono {
  font-family: var(--font-mono);
}
.fact-value.is-mono {
  font-size: var(--fs-md);
}
.reboot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 12px;
  margin-top: 16px;
  padding-top: 14px;
  border-top: 1px solid var(--border);
  font-size: var(--fs-sm);
}
.reboot .badge {
  white-space: normal;
}
.reboot-pkgs {
  min-width: 0;
  color: var(--text-2);
  overflow-wrap: anywhere;
}
.reboot-pkgs .is-mono {
  font-size: var(--fs-xs);
  color: var(--text);
}
.reboot-go {
  margin-left: auto;
}
</style>
