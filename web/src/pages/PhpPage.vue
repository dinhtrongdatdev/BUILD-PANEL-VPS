<script setup lang="ts">
import { computed, nextTick, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { errorMessage, isHandled } from '../api/http'
import type { Job, PhpInfo, PhpVersion } from '../api/types'
import LogViewer, { type LogLoader } from '../components/LogViewer.vue'
import AlertBox from '../components/ui/AlertBox.vue'
import AppIcon from '../components/ui/AppIcon.vue'
import BaseBadge from '../components/ui/BaseBadge.vue'
import BaseButton from '../components/ui/BaseButton.vue'
import BaseCard from '../components/ui/BaseCard.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import SkeletonRows from '../components/ui/SkeletonRows.vue'
import { usePolling } from '../composables/usePolling'
import { confirmDialog } from '../state/confirm'
import { toast, toastError } from '../state/toast'
import AppConfig from './apps/AppConfig.vue'
import type { ConfigSource } from './apps/catalog'
import JobDialog from './database/JobDialog.vue'
import PhpExtensions from './php/PhpExtensions.vue'

// Ứng dụng → PHP: the PHP versions PHP websites can use, side by side, each
// with its extensions and php.ini (OPcache, JIT…). Every website runs its
// own php-fpm (as its own account), so nothing here is shared between
// websites except the installed files.
type TabId = 'versions' | 'extensions' | 'config' | 'logs'
const TABS: { id: TabId; label: string }[] = [
  { id: 'versions', label: 'Phiên bản' },
  { id: 'extensions', label: 'Extension' },
  { id: 'config', label: 'Cấu hình php.ini' },
  { id: 'logs', label: 'Nhật ký' },
]

const route = useRoute()
const router = useRouter()
const info = shallowRef<PhpInfo | null>(null)
const error = ref('')
const job = shallowRef<Job | null>(null)
const busy = ref('')
const choice = ref('')
const tab = ref<TabId>(TABS.some((t) => t.id === route.query.tab) ? (route.query.tab as TabId) : 'versions')
const tablist = ref<HTMLElement | null>(null)
/** the version the Extension and php.ini tabs show */
const version = ref(typeof route.query.v === 'string' ? route.query.v : '')

const poll = usePolling(async (signal) => {
  try {
    info.value = await api.php({ signal })
    error.value = ''
    if (!choice.value || !installable.value.includes(choice.value)) choice.value = recommended.value
    const have = info.value.installed.map((v) => v.minor)
    if (!have.includes(version.value)) version.value = have[0] ?? ''
  } catch (e) {
    if (!isHandled(e) && !info.value) error.value = errorMessage(e)
  }
}, 5000)

const running = computed(() => info.value?.job?.state === 'running')
const installable = computed(() => {
  const have = new Set((info.value?.installed ?? []).map((v) => v.minor))
  return (info.value?.available ?? []).filter((v) => !have.has(v))
})
/** the newest version still supported by PHP */
const recommended = computed(() => installable.value.find((v) => !isEol(v)) ?? installable.value[0] ?? '')
const isEol = (v: string): boolean => v === '7.4' || v === '8.0' || v === '8.1'
const installed = computed(() => info.value?.installed ?? [])

watch([tab, version], ([t, v]) => {
  void router.replace({ query: { ...route.query, tab: t === 'versions' ? undefined : t, v: t === 'versions' ? undefined : v || undefined } })
})

async function onKeydown(e: KeyboardEvent): Promise<void> {
  const i = TABS.findIndex((t) => t.id === tab.value)
  let next = i
  if (e.key === 'ArrowRight') next = (i + 1) % TABS.length
  else if (e.key === 'ArrowLeft') next = (i - 1 + TABS.length) % TABS.length
  else if (e.key === 'Home') next = 0
  else if (e.key === 'End') next = TABS.length - 1
  else return
  e.preventDefault()
  tab.value = TABS[next].id
  await nextTick()
  tablist.value?.querySelector<HTMLElement>('[aria-selected="true"]')?.focus()
}

async function start(what: string, fn: () => Promise<{ job: Job }>): Promise<void> {
  if (busy.value) return
  busy.value = what
  try {
    job.value = (await fn()).job
    poll.refresh()
  } catch (e) {
    toastError(e)
  } finally {
    busy.value = ''
  }
}

async function install(): Promise<void> {
  const v = choice.value
  if (!v) return
  if (isEol(v)) {
    const ok = await confirmDialog({
      title: `Cài PHP ${v}?`,
      message: `PHP ${v} đã hết hạn hỗ trợ bảo mật từ nhóm phát triển PHP. Chỉ dùng cho website cũ chưa nâng cấp được, và nên chuyển lên bản mới sớm.`,
      confirmText: 'Vẫn cài',
    })
    if (!ok) return
  }
  void start('install', () => api.installPhp(v))
}

async function uninstall(v: PhpVersion): Promise<void> {
  const ok = await confirmDialog({
    title: `Gỡ PHP ${v.minor}?`,
    message: `Các gói của PHP ${v.version} và cấu hình php.ini panel viết cho nó bị gỡ.`,
    confirmText: 'Gỡ',
    danger: true,
  })
  if (ok) void start(`rm-${v.minor}`, () => api.uninstallPhp(v.minor))
}

function onFinished(j: Job): void {
  if (j.state === 'done') toast.success(`${j.title}: xong`)
  poll.refresh()
}

const configSource = computed<ConfigSource>(() => {
  const v = version.value
  return {
    title: `PHP ${v}`,
    load: () => api.phpConfig(v),
    save: (req) => api.phpConfigSet(v, req),
  }
})

const loadLogs: LogLoader = (p, opts) => api.serviceLogs('php', p, opts)
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div>
        <RouterLink class="crumb" :to="{ name: 'apps' }">
          <AppIcon name="arrow-left" :size="14" />
          Ứng dụng
        </RouterLink>
        <h1 class="page-title">PHP</h1>
        <p class="page-desc">
          Các phiên bản PHP cho website PHP, cài song song. Mỗi website chạy php-fpm riêng bằng user riêng, giới hạn RAM
          theo VPS và không đọc được file của website khác.
        </p>
      </div>
      <BaseButton @click="router.push({ name: 'websites' })">
        <template #icon><AppIcon name="globe" :size="14" /></template>
        Website
      </BaseButton>
    </header>

    <div v-if="error && !info" class="card">
      <EmptyState icon="alert" title="Không tải được thông tin PHP">{{ error }}</EmptyState>
    </div>

    <div v-else class="stack">
      <AlertBox v-if="info?.job && info.job.state !== 'done'" :tone="info.job.state === 'failed' ? 'danger' : 'info'">
        {{ info.job.title }}: {{ info.job.state === 'running' ? 'đang chạy…' : `lỗi: ${info.job.error}` }}
        <button type="button" class="link" @click="job = info.job">Xem log</button>
      </AlertBox>

      <div ref="tablist" class="tabs" role="tablist" aria-label="Quản lý PHP" @keydown="onKeydown">
        <button
          v-for="t in TABS"
          :id="`phptab-${t.id}`"
          :key="t.id"
          type="button"
          class="tab"
          role="tab"
          :aria-selected="tab === t.id"
          :aria-controls="`phppanel-${t.id}`"
          :tabindex="tab === t.id ? 0 : -1"
          @click="tab = t.id"
        >
          {{ t.label }}
        </button>
      </div>

      <div :id="`phppanel-${tab}`" role="tabpanel" :aria-labelledby="`phptab-${tab}`" class="stack">
        <template v-if="tab === 'versions'">
          <BaseCard title="Cài thêm phiên bản" :subtitle="info ? `Nguồn: ${info.source}.` : undefined">
            <div v-if="info" class="add">
              <label class="sr-only" for="php-version">Phiên bản PHP</label>
              <select id="php-version" v-model="choice" class="input" :disabled="!installable.length">
                <option v-for="v in installable" :key="v" :value="v">
                  PHP {{ v }}{{ v === recommended ? ' (khuyên dùng)' : isEol(v) ? ' (hết hỗ trợ bảo mật)' : '' }}
                </option>
              </select>
              <BaseButton
                variant="primary"
                :loading="busy === 'install'"
                :disabled="!choice || running || !!busy"
                @click="install"
              >
                <template #icon><AppIcon name="download" :size="14" /></template>
                Cài
              </BaseButton>
            </div>
            <ul class="points">
              <li>Cài php-fpm, cli và các extension hay dùng: OPcache, mysqli/PDO MySQL, cURL, GD, Intl, mbstring, Zip, XML, BCMath.</li>
              <li>Tối ưu sẵn: OPcache theo RAM, realpath cache, tắt expose_php; JIT tắt (bật được ở tab Cấu hình php.ini).</li>
              <li>
                Bản vá bảo mật tự cài cùng hệ thống; website tự nạp lại PHP sau mỗi lần cập nhật.
                <template v-if="info?.brotli">nginx đang nén brotli và gzip.</template>
              </li>
            </ul>
          </BaseCard>

          <BaseCard title="Đã cài" flush>
            <div class="table-wrap">
              <table role="table" class="table folds">
                <thead role="rowgroup">
                  <tr role="row">
                    <th role="columnheader" scope="col">Phiên bản</th>
                    <th role="columnheader" scope="col">Website đang dùng</th>
                    <th role="columnheader" scope="col">Cập nhật</th>
                    <th role="columnheader" scope="col" class="is-action"><span class="sr-only">Thao tác</span></th>
                  </tr>
                </thead>
                <tbody role="rowgroup">
                  <template v-if="info">
                    <tr role="row" v-for="v in installed" :key="v.minor">
                      <td role="cell">
                        <span class="is-strong">PHP {{ v.version }}</span>
                        <BaseBadge v-if="v.eol" tone="warn" class="eol">Hết hỗ trợ bảo mật</BaseBadge>
                      </td>
                      <td role="cell" data-label="Website đang dùng">
                        <template v-if="v.sites.length">
                          <template v-for="(s, i) in v.sites" :key="s">
                            <RouterLink :to="{ name: 'website-detail', params: { name: s } }">{{ s }}</RouterLink>
                            <span v-if="i < v.sites.length - 1">, </span>
                          </template>
                        </template>
                        <span v-else class="muted">–</span>
                      </td>
                      <td role="cell" data-label="Cập nhật">
                        <BaseButton
                          v-if="v.upgrade"
                          size="sm"
                          :loading="busy === `up-${v.minor}`"
                          :disabled="running || !!busy"
                          @click="start(`up-${v.minor}`, () => api.upgradePhp(v.minor))"
                        >
                          Lên {{ v.upgrade }}
                        </BaseButton>
                        <span v-else class="muted">Mới nhất</span>
                      </td>
                      <td role="cell" class="is-action">
                        <div class="actions">
                          <BaseButton size="sm" @click="(version = v.minor), (tab = 'extensions')">Extension</BaseButton>
                          <BaseButton size="sm" @click="(version = v.minor), (tab = 'config')">php.ini</BaseButton>
                          <BaseButton
                            size="sm"
                            variant="ghost"
                            :disabled="running || !!busy || v.sites.length > 0"
                            :title="v.sites.length ? 'Đang có website dùng bản này' : undefined"
                            @click="uninstall(v)"
                          >
                            Gỡ<span class="sr-only"> PHP {{ v.minor }}</span>
                          </BaseButton>
                        </div>
                      </td>
                    </tr>
                    <tr role="row" v-if="!installed.length">
                      <td role="cell" colspan="4" class="muted">Chưa cài bản nào.</td>
                    </tr>
                  </template>
                  <SkeletonRows v-else :cols="4" :rows="2" />
                </tbody>
              </table>
            </div>
          </BaseCard>
        </template>

        <template v-else-if="tab === 'logs'">
          <LogViewer
            :load="loadLogs"
            label="Nhật ký PHP của các website"
            subtitle="php-fpm của mọi website (systemd). Lỗi PHP và yêu cầu chậm của từng website xem ở trang website đó."
            writer="PHP"
          />
        </template>

        <template v-else>
          <EmptyState v-if="info && !installed.length" icon="code" title="Chưa cài phiên bản PHP nào">
            Cài một phiên bản ở tab Phiên bản trước.
          </EmptyState>
          <template v-else-if="version">
            <div class="pick">
              <label for="php-pick">Phiên bản</label>
              <select id="php-pick" v-model="version" class="input">
                <option v-for="v in installed" :key="v.minor" :value="v.minor">PHP {{ v.minor }}</option>
              </select>
            </div>
            <PhpExtensions
              v-if="tab === 'extensions'"
              :version="version"
              :busy="running"
              @started="(j) => ((job = j), poll.refresh())"
            />
            <AppConfig v-else :key="`php-config-${version}`" :source="configSource" />
          </template>
        </template>
      </div>
    </div>

    <JobDialog :job="job" @close="job = null" @finished="onFinished" />
  </div>
</template>

<style scoped>
.crumb {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.crumb:hover {
  color: var(--accent);
}
.page-desc {
  margin: 4px 0 0;
  color: var(--text-2);
  max-width: 70ch;
}
.add,
.pick {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
}
.add .input,
.pick .input {
  width: auto;
  min-width: 200px;
}
.points {
  margin: 0;
  padding-left: 18px;
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.eol {
  margin-left: 8px;
}
.actions {
  display: flex;
  gap: 6px;
  justify-content: flex-end;
}
.muted {
  color: var(--text-2);
}
</style>
