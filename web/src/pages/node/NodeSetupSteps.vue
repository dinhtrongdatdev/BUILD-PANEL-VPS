<script setup lang="ts">
import { computed } from 'vue'
import type { Project } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import type { IconName } from '../../components/ui/icons'
import { runLine, setupSteps, type StepState } from './shared'

// The way from a new project to a running app, each step checked on the
// server: the folder (made with the project), the built code uploaded into
// it, its packages installed, and the app started.
const props = defineProps<{
  project: Project
  installing?: boolean
  starting?: boolean
}>()
const emit = defineEmits<{ install: []; start: []; showJob: []; settings: [] }>()

const steps = computed(() => setupSteps(props.project))
const code = computed(() => props.project.node_code)
const lockHint = computed(() =>
  code.value?.lock
    ? `${code.value.lock}: cài đúng phiên bản đã khóa.`
    : 'Không có file lock (package-lock.json…): bản cài có thể khác bản ở máy bạn, nên tải kèm file lock.',
)

const ICON: Record<StepState, IconName | ''> = { done: 'check-circle', failed: 'x-circle', running: 'refresh', current: '', todo: '' }
const STATE_TEXT: Record<StepState, string> = {
  done: 'đã xong',
  current: 'việc cần làm',
  todo: 'chưa tới',
  running: 'đang chạy',
  failed: 'bị lỗi',
}
</script>

<template>
  <BaseCard title="Các bước để chạy project" subtitle="Panel tự kiểm tra thư mục code; làm lần lượt từng bước.">
    <ol class="steps">
      <!-- 1. folder -->
      <li class="step" data-state="done">
        <span class="mark" aria-hidden="true"><AppIcon name="check-circle" :size="18" /></span>
        <div class="body">
          <p class="title">Thư mục project <span class="sr-only">(đã xong)</span></p>
          <p class="text">
            Panel đã tạo thư mục
            <RouterLink class="mono" :to="{ name: 'files', query: { path: project.dir } }">{{ project.dir }}</RouterLink>
            khi tạo project.
          </p>
        </div>
      </li>

      <!-- 2. code -->
      <li class="step" :data-state="steps.code">
        <span class="mark" aria-hidden="true">
          <AppIcon v-if="ICON[steps.code]" :name="ICON[steps.code] as IconName" :size="18" />
          <template v-else>2</template>
        </span>
        <div class="body">
          <p class="title">Đưa code đã build vào thư mục <span class="sr-only">({{ STATE_TEXT[steps.code] }})</span></p>
          <p v-if="!code?.files" class="text">
            Chạy <code>npm run build</code> ở máy bạn, nén thư mục project (kết quả build như <code>.next</code> hay
            <code>dist</code>, <code>package.json</code>, file lock) rồi tải .zip lên và giải nén ở đây. Không cần
            <code>node_modules</code>: bản cài trên Windows/macOS thường không chạy được trên Linux, panel cài lại ở bước 3.
          </p>
          <ul v-else class="checks">
            <li>Có {{ code.files }}{{ code.files >= 1000 ? '+' : '' }} file/thư mục.</li>
            <li v-if="project.start === 'command'" :class="{ warn: !!code.entry && !code.entry_found }">
              <template v-if="!code.entry">Chạy <code>{{ runLine(project) }}</code>.</template>
              <template v-else-if="code.entry_found">File chạy <code>{{ code.entry }}</code> đã có.</template>
              <template v-else>
                Chưa thấy <code>{{ code.entry }}</code>. Đưa nó vào, hoặc sửa “File chạy” ở
                <button type="button" class="link" @click="emit('settings')">Cài đặt</button>.
              </template>
            </li>
            <li v-else-if="!code.manifest" class="warn">
              Chưa thấy <code>package.json</code> hợp lệ ngay trong thư mục này. Nếu giải nén ra một thư mục con, hãy chuyển
              các file ra ngoài hoặc đổi “Thư mục code” ở
              <button type="button" class="link" @click="emit('settings')">Cài đặt</button>.
            </li>
            <li v-else-if="!code.scripts.includes(project.app ?? '')" class="warn">
              package.json không có script <code>{{ project.app }}</code>{{ code.scripts.length ? ` (có: ${code.scripts.slice(0, 8).join(', ')})` : '' }}.
              Chọn script khác ở <button type="button" class="link" @click="emit('settings')">Cài đặt</button>.
            </li>
            <li v-else>Có package.json với script <code>{{ project.app }}</code>.</li>
            <li v-if="code.engines">
              Project yêu cầu Node.js <code>{{ code.engines }}</code>; đang chọn {{ project.node_version || project.node }}.
            </li>
          </ul>
          <div class="acts">
            <RouterLink class="btn btn-sm" :class="steps.code === 'done' ? 'btn-secondary' : 'btn-primary'"
              :to="{ name: 'files', query: { path: project.dir } }">
              <AppIcon name="upload" :size="14" />
              {{ steps.code === 'done' ? 'Mở thư mục code' : 'Mở thư mục để tải code lên' }}
            </RouterLink>
          </div>
        </div>
      </li>

      <!-- 3. packages -->
      <li class="step" :data-state="steps.deps">
        <span class="mark" aria-hidden="true">
          <AppIcon v-if="ICON[steps.deps]" :name="ICON[steps.deps] as IconName" :size="18" :class="{ spin: steps.deps === 'running' }" />
          <template v-else>3</template>
        </span>
        <div class="body">
          <p class="title">Cài thư viện <span class="sr-only">({{ STATE_TEXT[steps.deps] }})</span></p>
          <p class="text">
            <template v-if="steps.deps === 'done'">
              {{ code?.modules ? 'Đã có node_modules. Đổi package.json thì bấm cài lại.' : 'package.json không cần thư viện nào khi chạy.' }}
            </template>
            <template v-else-if="steps.deps === 'running'">Đang cài thư viện…</template>
            <template v-else-if="steps.deps === 'failed'">Lần cài gần nhất lỗi: {{ project.job?.error }}</template>
            <template v-else-if="steps.deps === 'todo'">Làm được sau khi đã có code (bước 2).</template>
            <template v-else>
              Cài {{ code?.deps }} gói trong <code>dependencies</code> (không cài devDependencies). {{ lockHint }}
              Code đã đóng gói sẵn, không cần node_modules thì
              <button type="button" class="link" :disabled="starting || !project.node_version" @click="emit('start')">khởi động luôn</button>.
            </template>
          </p>
          <div v-if="code?.manifest" class="acts">
            <BaseButton size="sm" :variant="steps.deps === 'current' || steps.deps === 'failed' ? 'primary' : 'secondary'"
              :loading="installing" :disabled="steps.deps === 'todo' || steps.deps === 'running' || !project.node_version"
              @click="emit('install')">
              <template #icon><AppIcon name="download" :size="14" /></template>
              {{ steps.deps === 'failed' ? 'Thử lại' : code.modules ? 'Cài lại thư viện' : 'Cài thư viện' }}
            </BaseButton>
            <button v-if="project.job" type="button" class="link" @click="emit('showJob')">
              {{ steps.deps === 'running' ? 'Xem tiến trình' : 'Xem log cài đặt' }}
            </button>
          </div>
        </div>
      </li>

      <!-- 4. start -->
      <li class="step" :data-state="steps.start">
        <span class="mark" aria-hidden="true">
          <AppIcon v-if="ICON[steps.start]" :name="ICON[steps.start] as IconName" :size="18" />
          <template v-else>4</template>
        </span>
        <div class="body">
          <p class="title">Khởi động <span class="sr-only">({{ STATE_TEXT[steps.start] }})</span></p>
          <p class="text">
            App chạy ở 127.0.0.1:{{ project.port }}, tự chạy lại khi lỗi hoặc khi VPS khởi động lại. Sau đó gắn tên miền ở
            thẻ “Tên miền” bên dưới.
          </p>
          <div v-if="steps.start === 'current'" class="acts">
            <BaseButton size="sm" variant="primary" :loading="starting" @click="emit('start')">
              <template #icon><AppIcon name="play" :size="14" /></template>
              Khởi động
            </BaseButton>
          </div>
        </div>
      </li>
    </ol>
  </BaseCard>
</template>

<style scoped>
.steps {
  margin: 0;
  padding: 0;
  list-style: none;
  display: grid;
  gap: 0;
}
.step {
  position: relative;
  display: grid;
  grid-template-columns: 26px minmax(0, 1fr);
  gap: 12px;
  padding-bottom: 16px;
}
.step:last-child {
  padding-bottom: 0;
}
/* the line joining the marks */
.step:not(:last-child)::before {
  content: '';
  position: absolute;
  left: 12px;
  top: 28px;
  bottom: 2px;
  width: 2px;
  background: var(--border);
}
.step[data-state='done']:not(:last-child)::before {
  background: var(--ok);
}
.mark {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  border-radius: 50%;
  border: 2px solid var(--border-strong);
  background: var(--surface);
  color: var(--text-3);
  font-size: var(--fs-sm);
  font-weight: 700;
}
.step[data-state='done'] .mark {
  border-color: transparent;
  color: var(--ok);
}
.step[data-state='current'] .mark,
.step[data-state='running'] .mark {
  border-color: var(--accent);
  background: var(--accent-soft);
  color: var(--accent);
}
.step[data-state='failed'] .mark {
  border-color: transparent;
  color: var(--danger);
}
.body {
  min-width: 0;
  padding-top: 2px;
}
.title {
  margin: 0;
  font-weight: 600;
}
.step[data-state='todo'] .title {
  color: var(--text-2);
}
.text,
.checks {
  margin: 4px 0 0;
  color: var(--text-2);
  font-size: var(--fs-sm);
}
.checks {
  padding-left: 18px;
}
.checks .warn {
  color: var(--warn);
}
.acts {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  margin-top: 8px;
}
code,
.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  overflow-wrap: anywhere;
}
.spin {
  animation: spin 1s linear infinite;
}
@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
@media (prefers-reduced-motion: reduce) {
  .spin {
    animation: none;
  }
}
</style>
