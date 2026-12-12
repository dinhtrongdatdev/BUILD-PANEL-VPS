<script setup lang="ts">
import { computed } from 'vue'
import type { Project } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import type { IconName } from '../../components/ui/icons'
import { setupSteps, type StepState } from './shared'

// The way from a new project to a running app, each step checked on the
// server: the folder (made with the project), the code uploaded into it, its
// .venv made with the packages installed, and the app started.
const props = defineProps<{
  project: Project
  installing?: boolean
  starting?: boolean
}>()
const emit = defineEmits<{ install: []; start: []; showJob: []; settings: [] }>()

const steps = computed(() => setupSteps(props.project))
const code = computed(() => props.project.code)
const depsHint = computed(() => {
  switch (code.value?.deps) {
    case 'uv.lock':
      return 'uv.lock + pyproject.toml: cài đúng phiên bản đã khóa (uv sync).'
    case 'requirements.txt':
      return 'requirements.txt: các thư viện trong file sẽ được cài.'
    case 'pyproject.toml':
      return 'pyproject.toml: các thư viện trong dependencies sẽ được cài.'
    default:
      return 'Chưa thấy requirements.txt, pyproject.toml hay uv.lock: chỉ cài ' +
        (props.project.start === 'command' ? 'môi trường trống.' : `${props.project.start}.`)
  }
})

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
          <p class="title">Đưa code vào thư mục <span class="sr-only">({{ STATE_TEXT[steps.code] }})</span></p>
          <p v-if="steps.code !== 'done'" class="text">
            Mở thư mục trong trình quản lý File rồi kéo thả code vào (hoặc tải file .zip lên và giải nén): file chạy
            như <code>{{ code?.entry || 'app.py' }}</code> và danh sách thư viện <code>requirements.txt</code> hoặc
            <code>pyproject.toml</code>. Không cần tải thư mục <code>.venv</code> lên: panel tự tạo ở bước 3.
          </p>
          <ul v-else class="checks">
            <li>Có {{ code?.files }}{{ (code?.files ?? 0) >= 1000 ? '+' : '' }} file/thư mục.</li>
            <li v-if="code?.entry" :class="{ warn: !code.entry_found }">
              <template v-if="code.entry_found">File chạy <code>{{ code.entry }}</code> đã có.</template>
              <template v-else>
                Chưa thấy <code>{{ code.entry }}</code>, file mà project chạy từ đó. Đưa nó vào, hoặc sửa “Ứng dụng” ở
                <button type="button" class="link" @click="emit('settings')">Cài đặt</button>.
              </template>
            </li>
            <li :class="{ warn: !code?.deps }">{{ depsHint }}</li>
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

      <!-- 3. venv + packages -->
      <li class="step" :data-state="steps.venv">
        <span class="mark" aria-hidden="true">
          <AppIcon v-if="ICON[steps.venv]" :name="ICON[steps.venv] as IconName" :size="18" :class="{ spin: steps.venv === 'running' }" />
          <template v-else>3</template>
        </span>
        <div class="body">
          <p class="title">Tạo môi trường .venv và cài thư viện <span class="sr-only">({{ STATE_TEXT[steps.venv] }})</span></p>
          <p class="text">
            <template v-if="steps.venv === 'done'">
              Môi trường Python {{ project.venv_python }} ở <code>{{ project.dir }}/.venv</code>. Sửa danh sách thư viện thì
              bấm cài lại.
            </template>
            <template v-else-if="steps.venv === 'running'">Đang tạo .venv và cài thư viện…</template>
            <template v-else-if="steps.venv === 'failed'">Lần cài gần nhất lỗi: {{ project.job?.error }}</template>
            <template v-else-if="steps.venv === 'todo'">Làm được sau khi đã có code (bước 2).</template>
            <template v-else>
              Tạo <code>.venv</code> bằng Python {{ project.python }}, cài thư viện từ file của project
              {{ project.start !== 'command' ? `và ${project.start}` : '' }}.
            </template>
          </p>
          <div class="acts">
            <BaseButton size="sm" :variant="steps.venv === 'current' || steps.venv === 'failed' ? 'primary' : 'secondary'"
              :loading="installing" :disabled="steps.venv === 'todo' || steps.venv === 'running'" @click="emit('install')">
              <template #icon><AppIcon name="download" :size="14" /></template>
              {{ steps.venv === 'done' ? 'Cài lại thư viện' : steps.venv === 'failed' ? 'Thử lại' : 'Tạo .venv và cài thư viện' }}
            </BaseButton>
            <button v-if="project.job" type="button" class="link" @click="emit('showJob')">
              {{ steps.venv === 'running' ? 'Xem tiến trình' : 'Xem log cài đặt' }}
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
            App chạy ở 127.0.0.1:{{ project.port }}, tự chạy lại khi lỗi hoặc khi VPS khởi động lại. Sau đó thêm tên miền ở
            <RouterLink :to="{ name: 'websites' }">Website</RouterLink>.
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
