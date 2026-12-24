<script setup lang="ts">
import { computed, ref, shallowRef, useId, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Project, SitePhpDefaults } from '../../api/types'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import FormField from '../../components/ui/FormField.vue'
import FilePicker from '../files/FilePicker.vue'
import { slugify } from '../../utils/names'
import { cleanPath, FILE_ROOT, isInRoot } from '../files/paths'
import { stateInfo } from '../projects/shared'
import DomainCheckList from './DomainCheckList.vue'
import {
  DEFAULT_BODY_MB,
  DEFAULT_CACHE_MINUTES,
  DEFAULT_TIMEOUT_SEC,
  derivedName,
  wildcardBase,
  MAX_BODY_MB,
  MAX_DOMAINS,
  MAX_TIMEOUT_SEC,
  parseDomains,
  PHP_MAX_TIMEOUT_SEC,
  type SiteForm,
  type SiteFormErrors,
} from './form'
import { KINDS } from './shared'

// The fields of a website's settings, shared by the create dialog and the
// "Cài đặt" card. The parent owns `form` (a reactive object edited in place)
// and `errors` (filled by validateSiteForm), and wraps this in its own <form>.
const props = withDefaults(
  defineProps<{
    form: SiteForm
    errors: SiteFormErrors
    /** the name cannot change once the site exists (and is not asked for) */
    editing?: boolean
    /** opened from a project: the kind and the project are settled */
    forProject?: boolean
    /** this VPS's public addresses, for the DNS hint */
    serverIps?: string[]
  }>(),
  { serverIps: () => [] },
)

const kindName = useId()
const domainItems = computed(() => parseDomains(props.form.domains))
const mainDomain = computed(() => domainItems.value.find((d) => !d.error)?.domain ?? '')
const proxied = computed(() => props.form.kind === 'proxy' || props.form.kind === 'project')
const isPhp = computed(() => props.form.kind === 'php')

const domainHint = computed(
  () =>
    `Mỗi dòng một tên miền, dòng đầu là tên miền chính (tối đa ${MAX_DOMAINS}). Muốn có cả www thì thêm dòng www.… Wildcard (*.example.com) nhận mọi tên miền con, dùng với chứng chỉ tải lên (ví dụ Cloudflare Origin CA).`,
)

// ---- static: the folder, picked with the file browser ----

const picking = ref(false)
const defaultRoot = computed(() => `${FILE_ROOT}/${wildcardBase(mainDomain.value) || 'example.com'}`)
const pickerStart = computed(() => {
  const r = cleanPath(props.form.root)
  return r && isInRoot(r) ? r : FILE_ROOT
})

function onPick(path: string): void {
  props.form.root = path
  props.errors.root = ''
  picking.value = false
}

// ---- project: the Go projects to choose from ----

const projects = shallowRef<Project[] | null>(null)
const projectsError = ref('')
let loadingProjects = false

async function loadProjects(): Promise<void> {
  if (loadingProjects) return
  loadingProjects = true
  projectsError.value = ''
  try {
    projects.value = (await api.projects(undefined, 'all')).projects
  } catch (e) {
    if (!isHandled(e)) projectsError.value = errorMessage(e)
  } finally {
    loadingProjects = false
  }
}

watch(
  () => props.form.kind,
  (k) => {
    if (k === 'project' && !projects.value) void loadProjects()
  },
  { immediate: true },
)

// ---- php: the installed versions and this VPS's defaults ----

const phpInfo = shallowRef<SitePhpDefaults | null>(null)
const phpError = ref('')
let loadingPhp = false

async function loadPhp(): Promise<void> {
  if (loadingPhp) return
  loadingPhp = true
  phpError.value = ''
  try {
    phpInfo.value = (await api.sites()).php
    // A new website gets the newest version.
    if (!props.form.php && phpInfo.value.versions.length) props.form.php = phpInfo.value.versions[0]
  } catch (e) {
    if (!isHandled(e)) phpError.value = errorMessage(e)
  } finally {
    loadingPhp = false
  }
}

watch(
  () => props.form.kind,
  (k) => {
    if (k === 'php' && !phpInfo.value) void loadPhp()
  },
  { immediate: true },
)

/** the website's version was removed meanwhile */
const phpMissing = computed(() => !!phpInfo.value && !!props.form.php && !phpInfo.value.versions.includes(props.form.php))

/** the chosen project is not (or no longer) in the list */
const projectMissing = computed(
  () => !!projects.value && !!props.form.project && !projects.value.some((p) => p.name === props.form.project),
)
const chosenProject = computed(() => projects.value?.find((p) => p.name === props.form.project) ?? null)

function projectLabel(p: Project): string {
  const kind = p.runtime === 'python' ? `Python ${p.python}` : p.runtime === 'node' ? p.node ? `Node.js ${p.node}` : 'Lệnh riêng' : 'Go'
  return `${p.name} (${kind}) · port ${p.port} · ${stateInfo(p.status.state).label}`
}

// ---- advanced settings: opened by themselves when one of them is wrong ----

const advOpen = ref(false)
watch(
  () => [
    props.errors.name,
    props.errors.maxBody,
    props.errors.timeout,
    props.errors.phpMemory,
    props.errors.phpChildren,
    props.errors.cacheMinutes,
    props.errors.noExecDirs,
  ],
  (errs) => {
    if (errs.some(Boolean)) advOpen.value = true
  },
)

function onAdvToggle(e: Event): void {
  advOpen.value = (e.target as HTMLDetailsElement).open
}

// The name becomes nginx and log file names: accents, spaces and other
// characters are turned into a-z, 0-9 and "-" as it is typed.
watch(
  () => props.form.name,
  (n) => {
    if (props.editing) return
    const s = slugify(n, { max: 63 })
    if (s !== n) props.form.name = s
  },
)
</script>

<template>
  <div class="sform">
    <FormField v-slot="f" label="Tên miền" :error="errors.domains" :hint="domainHint">
      <textarea
        :id="f.id"
        v-model="form.domains"
        class="input is-mono sform-lines"
        rows="3"
        placeholder="example.com&#10;www.example.com"
        autocomplete="off"
        autocapitalize="none"
        spellcheck="false"
        :aria-invalid="f.invalid || undefined"
        :aria-describedby="f.describedby"
        @input="errors.domains = ''"
      />
    </FormField>
    <DomainCheckList :items="domainItems" :server-ips="serverIps" />

    <div v-if="!forProject" class="field">
      <span :id="`${kindName}-label`" class="field-label">Loại website</span>
      <div class="kinds" role="radiogroup" :aria-labelledby="`${kindName}-label`">
        <label v-for="k in KINDS" :key="k.value" class="kind" :class="{ 'is-on': form.kind === k.value }">
          <input v-model="form.kind" type="radio" :name="kindName" :value="k.value" />
          <span class="kind-icon" aria-hidden="true"><AppIcon :name="k.icon" :size="18" /></span>
          <span class="kind-text">
            <span class="kind-title">{{ k.label }}</span>
            <span class="kind-desc">{{ k.desc }}</span>
          </span>
        </label>
      </div>
    </div>

    <template v-if="isPhp">
      <FormField
        v-if="!phpInfo || phpInfo.versions.length > 0 || form.php"
        v-slot="f"
        label="Phiên bản PHP"
        :error="errors.php || (phpMissing ? `PHP ${form.php} không còn được cài.` : '')"
        hint="Đổi phiên bản sau này được: website khởi động lại PHP với bản mới. Thêm phiên bản ở Ứng dụng → PHP."
      >
        <select
          :id="f.id"
          v-model="form.php"
          class="input"
          :disabled="!phpInfo"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @change="errors.php = ''"
        >
          <option v-if="!phpInfo" :value="form.php">{{ form.php ? `PHP ${form.php}` : 'Đang tải…' }}</option>
          <template v-else>
            <option value="" disabled>Chọn phiên bản…</option>
            <option v-if="phpMissing" :value="form.php">PHP {{ form.php }} (không còn)</option>
            <option v-for="v in phpInfo.versions" :key="v" :value="v">PHP {{ v }}</option>
          </template>
        </select>
      </FormField>
      <div v-else class="noproj">
        <p>
          Chưa cài phiên bản PHP nào. Cài ở
          <RouterLink :to="{ name: 'app-php' }">Ứng dụng → PHP</RouterLink> trước, rồi quay lại đây.
        </p>
      </div>
      <p v-if="phpError" class="field-error" role="alert">
        <AppIcon name="alert" :size="14" />
        <span>
          Không tải được danh sách phiên bản PHP: {{ phpError }}
          <button type="button" class="link" @click="loadPhp">Thử lại</button>
        </span>
      </p>
    </template>

    <FormField
      v-if="form.kind === 'static' || isPhp"
      v-slot="f"
      label="Thư mục website"
      :error="errors.root"
      :hint="
        isPhp
          ? `Để trống: ${defaultRoot}. Laravel, Symfony: chọn thư mục public bên trong. Thư mục thuộc user riêng của website; website khác không đọc được.`
          : `Để trống: ${defaultRoot}. Panel tạo thư mục và một trang index.html mẫu nếu chưa có; file ẩn (bắt đầu bằng dấu chấm) không bao giờ được phục vụ.`
      "
    >
      <div class="pick">
        <input
          :id="f.id"
          v-model="form.root"
          class="input is-mono"
          type="text"
          :placeholder="defaultRoot"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @input="errors.root = ''"
        />
        <BaseButton aria-label="Chọn thư mục website" @click="picking = true">Chọn…</BaseButton>
      </div>
    </FormField>

    <FormField
      v-else-if="form.kind === 'proxy'"
      v-slot="f"
      label="Địa chỉ ứng dụng"
      :error="errors.upstream"
      hint="Nơi nginx chuyển tiếp truy cập tới, ví dụ http://127.0.0.1:3000 (ứng dụng trên VPS này) hoặc https://app.example.net. Có thể kèm đường dẫn."
    >
      <input
        :id="f.id"
        v-model="form.upstream"
        class="input is-mono"
        type="text"
        placeholder="http://127.0.0.1:3000"
        autocomplete="off"
        autocapitalize="none"
        spellcheck="false"
        :aria-invalid="f.invalid || undefined"
        :aria-describedby="f.describedby"
        @input="errors.upstream = ''"
      />
    </FormField>

    <template v-else-if="!forProject">
      <FormField
        v-if="!projects || projects.length > 0 || form.project"
        v-slot="f"
        label="Project (Go, Python hoặc Node.js)"
        :error="errors.project || (projectMissing ? `Không còn project nào tên “${form.project}”.` : '')"
        :hint="
          chosenProject
            ? `Website gửi truy cập tới 127.0.0.1:${chosenProject.port}; đổi port của project thì website tự theo.`
            : 'Website gửi truy cập tới 127.0.0.1 và port của project; đổi port của project thì website tự theo.'
        "
      >
        <select
          :id="f.id"
          v-model="form.project"
          class="input"
          :disabled="!projects"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @change="errors.project = ''"
        >
          <option v-if="!projects" :value="form.project">{{ form.project || 'Đang tải danh sách project…' }}</option>
          <template v-else>
            <option value="" disabled>Chọn một project…</option>
            <option v-if="projectMissing" :value="form.project">{{ form.project }} (không còn)</option>
            <option v-for="p in projects" :key="p.name" :value="p.name">{{ projectLabel(p) }}</option>
          </template>
        </select>
      </FormField>
      <div v-else class="noproj">
        <p>
          Chưa có project nào. Tạo project
          <RouterLink :to="{ name: 'projects', query: { tab: 'go' } }">Go</RouterLink>,
          <RouterLink :to="{ name: 'projects', query: { tab: 'python' } }">Python</RouterLink> hoặc
          <RouterLink :to="{ name: 'projects', query: { tab: 'node' } }">Node.js</RouterLink> ở trang Project trước, rồi
          quay lại đây.
        </p>
      </div>
      <p v-if="projectsError" class="field-error" role="alert">
        <AppIcon name="alert" :size="14" />
        <span>
          Không tải được danh sách project: {{ projectsError }}
          <button type="button" class="link" @click="loadProjects">Thử lại</button>
        </span>
      </p>
    </template>

    <details class="adv" :open="advOpen" @toggle="onAdvToggle">
      <summary class="adv-head">
        <AppIcon class="adv-chevron" name="chevron-right" :size="16" />
        Tuỳ chọn nâng cao
      </summary>
      <div class="adv-body">
        <FormField
          v-if="!editing"
          v-slot="f"
          label="Tên website"
          :error="errors.name"
          hint="Dùng cho file cấu hình và nhật ký: a–z, 0–9 và dấu gạch ngang (dấu và ký tự khác được tự đổi); không đổi được sau khi tạo. Để trống để panel đặt theo tên miền chính."
        >
          <input
            :id="f.id"
            v-model.trim="form.name"
            class="input is-mono"
            type="text"
            :placeholder="derivedName(mainDomain) || 'example-com'"
            maxlength="63"
            autocomplete="off"
            autocapitalize="none"
            spellcheck="false"
            :aria-invalid="f.invalid || undefined"
            :aria-describedby="f.describedby"
            @input="errors.name = ''"
            @blur="form.name = slugify(form.name, { max: 63, final: true })"
          />
        </FormField>

        <div class="sform-row">
          <FormField
            v-slot="f"
            label="Tải lên tối đa (MB)"
            :error="errors.maxBody"
            :hint="`Dung lượng lớn nhất của một yêu cầu (form, file tải lên). 0 = ${DEFAULT_BODY_MB} MB; tối đa ${MAX_BODY_MB}.`"
          >
            <input
              :id="f.id"
              v-model="form.maxBody"
              class="input is-mono"
              type="text"
              inputmode="numeric"
              autocomplete="off"
              :aria-invalid="f.invalid || undefined"
              :aria-describedby="f.describedby"
              @input="errors.maxBody = ''"
            />
          </FormField>
          <FormField
            v-if="proxied || isPhp"
            v-slot="f"
            :label="isPhp ? 'Thời gian chạy tối đa (giây)' : 'Thời gian chờ (giây)'"
            :error="errors.timeout"
            :hint="
              isPhp
                ? `Một yêu cầu PHP chạy quá lâu thì bị dừng. 0 = ${DEFAULT_TIMEOUT_SEC} giây; từ 5 đến ${PHP_MAX_TIMEOUT_SEC}.`
                : `Chờ ứng dụng trả lời tối đa bao lâu. 0 = ${DEFAULT_TIMEOUT_SEC} giây; tối đa ${MAX_TIMEOUT_SEC}.`
            "
          >
            <input
              :id="f.id"
              v-model="form.timeout"
              class="input is-mono"
              type="text"
              inputmode="numeric"
              autocomplete="off"
              :aria-invalid="f.invalid || undefined"
              :aria-describedby="f.describedby"
              @input="errors.timeout = ''"
            />
          </FormField>
        </div>

        <template v-if="isPhp">
          <div class="sform-row">
            <FormField
              v-slot="f"
              label="RAM mỗi yêu cầu PHP (MB)"
              :error="errors.phpMemory"
              :hint="`memory_limit. 0 = theo VPS (${phpInfo?.memory_limit_mb ?? '…'} MB).`"
            >
              <input
                :id="f.id"
                v-model="form.phpMemory"
                class="input is-mono"
                type="text"
                inputmode="numeric"
                autocomplete="off"
                :aria-invalid="f.invalid || undefined"
                :aria-describedby="f.describedby"
                @input="errors.phpMemory = ''"
              />
            </FormField>
            <FormField
              v-slot="f"
              label="Số tiến trình PHP"
              :error="errors.phpChildren"
              :hint="`Số yêu cầu PHP chạy cùng lúc. 0 = theo VPS (${phpInfo?.children ?? '…'}, khởi động khi có truy cập).`"
            >
              <input
                :id="f.id"
                v-model="form.phpChildren"
                class="input is-mono"
                type="text"
                inputmode="numeric"
                autocomplete="off"
                :aria-invalid="f.invalid || undefined"
                :aria-describedby="f.describedby"
                @input="errors.phpChildren = ''"
              />
            </FormField>
          </div>

          <div class="field">
            <label class="check">
              <input v-model="form.fastcgiCache" type="checkbox" :aria-describedby="`${kindName}-cache`" />
              <span>Cache trang (FastCGI cache)</span>
            </label>
            <p :id="`${kindName}-cache`" class="field-hint">
              nginx giữ trang đã tạo cho khách chưa đăng nhập, PHP không phải chạy lại: nhanh hơn nhiều với WordPress
              và trang ít đổi. Người đã đăng nhập, giỏ hàng, trang quản trị, POST và URL có tham số luôn tới PHP. Xoá
              cache bằng nút trong trang website.
            </p>
          </div>
          <FormField
            v-if="form.fastcgiCache"
            v-slot="f"
            label="Giữ cache (phút)"
            :error="errors.cacheMinutes"
            :hint="`0 = ${DEFAULT_CACHE_MINUTES} phút.`"
          >
            <input
              :id="f.id"
              v-model="form.cacheMinutes"
              class="input is-mono sform-short"
              type="text"
              inputmode="numeric"
              autocomplete="off"
              :aria-invalid="f.invalid || undefined"
              :aria-describedby="f.describedby"
              @input="errors.cacheMinutes = ''"
            />
          </FormField>

          <FormField
            v-slot="f"
            label="Thư mục cấm chạy PHP"
            :error="errors.noExecDirs"
            :hint="`Mỗi dòng một thư mục (tính từ thư mục website). Luôn cấm sẵn: ${(phpInfo?.noexec_dirs ?? []).join(', ')}. File .php tải lên vào đây sẽ không chạy được.`"
          >
            <textarea
              :id="f.id"
              v-model="form.noExecDirs"
              class="input is-mono sform-lines"
              rows="2"
              placeholder="wp-content/cache"
              autocomplete="off"
              autocapitalize="none"
              spellcheck="false"
              :aria-invalid="f.invalid || undefined"
              :aria-describedby="f.describedby"
              @input="errors.noExecDirs = ''"
            />
          </FormField>

          <div class="field">
            <label class="check">
              <input v-model="form.phpAllowExec" type="checkbox" :aria-describedby="`${kindName}-exec`" />
              <span>Cho phép PHP chạy lệnh hệ thống</span>
            </label>
            <p :id="`${kindName}-exec`" class="field-hint">
              Mặc định tắt exec, shell_exec, system, proc_open, popen…: mã độc tải lên không chạy được lệnh. Chỉ bật khi
              ứng dụng thật sự cần (vài plugin sao lưu, xử lý ảnh bằng lệnh ngoài).
            </p>
          </div>
        </template>

        <div v-if="proxied" class="field">
          <label class="check">
            <input v-model="form.streaming" type="checkbox" :aria-describedby="`${kindName}-stream`" />
            <span>Truyền dữ liệu liên tục (streaming)</span>
          </label>
          <p :id="`${kindName}-stream`" class="field-hint">
            Tắt bộ đệm của nginx để dữ liệu tới trình duyệt ngay khi ứng dụng gửi: cần cho Server-Sent Events, long
            polling hay luồng tải xuống dài.
          </p>
        </div>

        <div v-if="proxied" class="field">
          <label class="check">
            <input v-model="form.allowHidden" type="checkbox" :aria-describedby="`${kindName}-hidden`" />
            <span>Cho phép truy cập đường dẫn ẩn (/.env, /.git…)</span>
          </label>
          <p :id="`${kindName}-hidden`" class="field-hint">
            Mặc định nginx trả 403 cho mọi đường dẫn bắt đầu bằng dấu chấm, nên app phục vụ nhầm cả thư mục code cũng
            không lộ mật khẩu; SSL (/.well-known/) vẫn hoạt động. Chỉ bật khi app cần, ví dụ Gitea, trình quản lý file
            hay Vite ở chế độ dev.
          </p>
        </div>
      </div>
    </details>

    <FilePicker
      :open="picking"
      mode="dir"
      :start="pickerStart"
      title="Chọn thư mục website"
      @close="picking = false"
      @pick="onPick"
    />
  </div>
</template>

<style scoped>
/* its own container, so the two-column rows fold the same way in a card and in a dialog */
.sform {
  display: grid;
  gap: 14px;
  container-type: inline-size;
}
.sform-row {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px 12px;
  align-items: start;
}
.is-mono {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
}
.sform-lines {
  display: block;
  min-height: 72px;
  line-height: 1.5;
  resize: vertical;
}
.pick {
  display: flex;
  gap: 6px;
}
.pick .input {
  flex: 1;
  min-width: 0;
}
.sform-short {
  max-width: 160px;
}

/* the kind: three radio options drawn as cards */
.kinds {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
  min-width: 0;
}
.kind {
  position: relative;
  display: flex;
  align-items: flex-start;
  gap: 10px;
  min-width: 0;
  padding: 10px 12px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius);
  background: var(--surface);
  cursor: pointer;
  transition:
    border-color 0.12s ease,
    background-color 0.12s ease;
}
.kind:hover {
  border-color: var(--text-3);
}
.kind.is-on {
  border-color: var(--accent);
  background: var(--accent-soft);
  box-shadow: inset 0 0 0 1px var(--accent);
}
.kind input {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  margin: 0;
  opacity: 0;
  cursor: pointer;
}
.kind:has(input:focus-visible) {
  outline: 2px solid var(--focus);
  outline-offset: 2px;
}
.kind-icon {
  flex: none;
  display: grid;
  place-items: center;
  width: 30px;
  height: 30px;
  border-radius: var(--radius);
  background: var(--surface-2);
  color: var(--text-2);
}
.kind.is-on .kind-icon {
  background: var(--surface);
  color: var(--accent);
}
.kind-text {
  display: grid;
  gap: 2px;
  min-width: 0;
}
.kind-title {
  font-weight: 600;
  font-size: var(--fs-sm);
}
.kind.is-on .kind-title {
  color: var(--accent);
}
.kind-desc {
  font-size: var(--fs-xs);
  color: var(--text-2);
}

.noproj {
  padding: 10px 12px;
  border: 1px dashed var(--border-strong);
  border-radius: var(--radius);
  font-size: var(--fs-sm);
  color: var(--text-2);
}

.adv {
  border: 1px solid var(--border);
  border-radius: var(--radius);
}
.adv-head {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 8px 12px;
  font-size: var(--fs-sm);
  font-weight: 500;
  cursor: pointer;
  list-style: none;
  border-radius: var(--radius);
}
.adv-head::-webkit-details-marker {
  display: none;
}
.adv-head:hover {
  background: var(--surface-2);
}
.adv-chevron {
  color: var(--text-2);
  transition: transform 0.12s ease;
}
.adv[open] .adv-chevron {
  transform: rotate(90deg);
}
.adv-body {
  display: grid;
  gap: 14px;
  padding: 4px 12px 14px;
}

@container (max-width: 560px) {
  .kinds {
    grid-template-columns: minmax(0, 1fr);
  }
}
@container (max-width: 420px) {
  .sform-row {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
