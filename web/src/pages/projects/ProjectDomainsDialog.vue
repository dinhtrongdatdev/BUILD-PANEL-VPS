<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { Site } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseBadge from '../../components/ui/BaseBadge.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import { confirmDialog } from '../../state/confirm'
import { toastError } from '../../state/toast'
import DomainCheckList from '../websites/DomainCheckList.vue'
import { MAX_DOMAINS, parseDomains } from '../websites/form'
import { covers, isWildcard, settingsOf, uncovered } from '../websites/shared'
import SiteDetached from '../websites/SiteDetached.vue'

// The domains of a project in one place: what it has now, each with a way
// off, and a field for more. New names join the website that is there unless
// a separate one is asked for. Taking the last name off a website does not
// delete it: it is detached, and stays in sight until it comes back or goes.
const props = defineProps<{
  open: boolean
  project: string
  /** the project's websites */
  sites: Site[]
  /** taken off this project, still there */
  detached: Site[]
  /** every website, to say where a name is taken */
  all: Site[]
  serverIps: string[]
}>()
const emit = defineEmits<{
  close: []
  changed: [site: Site]
  /** make a website of its own for these names */
  separate: [domains: string]
}>()

const NEW = ''
const router = useRouter()
const formId = useId()
const text = ref('')
const target = ref(NEW)
const fieldError = ref('')
const error = ref('')
const busy = ref(false)
/** the name being taken off or put back */
const working = ref('')
const added = ref<{ site: string; names: string[] } | null>(null)
const removed = ref<{ domain: string; site: string; index: number }[]>([])

watch(
  () => props.open,
  (open) => {
    if (!open) return
    text.value = ''
    fieldError.value = ''
    error.value = ''
    added.value = null
    removed.value = []
    target.value = props.sites[0]?.name ?? NEW
  },
)
// the chosen website may be gone meanwhile
watch(
  () => props.sites.map((s) => s.name).join(' '),
  () => {
    if (!props.sites.some((s) => s.name === target.value)) target.value = props.sites[0]?.name ?? NEW
  },
)

const mainOf = (s: Site): string => s.domains[0] ?? s.name
const rows = computed(() => props.sites.flatMap((site) => site.domains.map((domain, i) => ({ site, domain, main: i === 0 }))))
const subOf = (r: { site: Site; main: boolean }): string =>
  props.sites.length > 1
    ? r.main
      ? `Tên miền chính của website ${r.site.name}`
      : `Cùng website ${r.site.name}`
    : r.main
      ? 'Tên miền chính'
      : 'Tên miền phụ'
/** of a website still on the project: one off it is brought back whole */
const gone = computed(() => removed.value.filter((r) => props.sites.some((s) => s.name === r.site)))
const items = computed(() => parseDomains(text.value))

/** what the certificate still lacks, of the names just added */
const addedSite = computed(() => props.sites.find((s) => s.name === added.value?.site) ?? null)
const lacking = computed(() => {
  const s = addedSite.value
  if (!s || !added.value) return []
  const names = s.cert.mode ? uncovered(s) : s.domains
  return added.value.names.filter((n) => names.includes(n))
})

function taken(domain: string): string {
  const o = props.all.find((s) => s.domains.includes(domain))
  if (!o) return ''
  if (o.detached_at) return `${domain} thuộc website ${mainOf(o)} đã gỡ khỏi project ${o.project}: gắn lại hoặc xoá website đó.`
  if (o.kind === 'project' && o.project === props.project) return `${domain} đã gắn vào project này rồi.`
  return `${domain} đang thuộc website ${mainOf(o)}.`
}

async function add(): Promise<void> {
  if (busy.value) return
  error.value = ''
  added.value = null
  const bad = items.value.find((d) => d.error)
  const names = items.value.map((d) => d.domain)
  fieldError.value = !names.length
    ? 'Nhập ít nhất một tên miền.'
    : bad
      ? `${bad.domain || bad.input}: ${bad.error}`
      : (names.map(taken).find(Boolean) ?? '')
  if (fieldError.value) return
  if (target.value === NEW) {
    emit('separate', names.join('\n'))
    return
  }
  busy.value = true
  try {
    // as it is now: the list here may be some seconds old
    const cur = await api.site(target.value)
    if (cur.domains.length + names.length > MAX_DOMAINS) {
      fieldError.value = `Một website có tối đa ${MAX_DOMAINS} tên miền: chọn “Tạo website riêng”.`
      return
    }
    const s = await api.updateSite(cur.name, { ...settingsOf(cur), domains: [...cur.domains, ...names] })
    emit('changed', s)
    removed.value = removed.value.filter((r) => !names.includes(r.domain))
    added.value = { site: s.name, names }
    text.value = ''
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    busy.value = false
  }
}

async function remove(site: Site, domain: string): Promise<void> {
  if (working.value) return
  const rest = site.domains.filter((d) => d !== domain)
  const last = rest.length === 0
  const ok = await confirmDialog({
    title: `Gỡ ${domain} khỏi project?`,
    message: last
      ? `Đây là tên miền cuối cùng của website này. Khách vào ${domain} sẽ thấy thông báo đang bảo trì, project vẫn chạy bình thường. Website KHÔNG bị xoá: SSL và cài đặt được giữ, gắn lại được bất cứ lúc nào. Không dùng nữa thì xoá ở trang Website.`
      : `${domain} thôi được phục vụ. Website vẫn còn và tiếp tục chạy với ${rest.join(', ')}${
          site.domains[0] === domain ? ` (${rest[0]} thành tên miền chính)` : ''
        }. Gỡ nhầm thì bấm “Thêm lại” ngay trong danh sách.`,
    confirmText: 'Gỡ tên miền',
    danger: true,
  })
  if (!ok) return
  working.value = domain
  added.value = null
  try {
    const cur = await api.site(site.name)
    const names = cur.domains.filter((d) => d !== domain)
    if (names.length) {
      const s = await api.updateSite(cur.name, { ...settingsOf(cur), domains: names })
      removed.value = [...removed.value, { domain, site: s.name, index: Math.max(0, cur.domains.indexOf(domain)) }]
      emit('changed', s)
    } else {
      emit('changed', await api.detachSite(cur.name, true))
    }
  } catch (e) {
    toastError(e)
  } finally {
    working.value = ''
  }
}

/** Puts a name back where it was. */
async function restore(r: { domain: string; site: string; index: number }): Promise<void> {
  if (working.value) return
  working.value = r.domain
  try {
    const cur = await api.site(r.site)
    const names = cur.domains.filter((d) => d !== r.domain)
    names.splice(r.index, 0, r.domain)
    emit('changed', await api.updateSite(cur.name, { ...settingsOf(cur), domains: names }))
    removed.value = removed.value.filter((x) => x !== r)
  } catch (e) {
    toastError(e)
  } finally {
    working.value = ''
  }
}

function openSsl(): void {
  const s = addedSite.value
  if (!s) return
  const issue = s.domains.some(isWildcard) ? undefined : '1'
  void router.push({ name: 'website-detail', params: { name: s.name }, query: { tab: 'ssl', issue } })
}


function close(): void {
  if (!busy.value && !working.value) emit('close')
}
</script>

<template>
  <BaseModal
    :open="open"
    :title="`Tên miền của project ${project}`"
    size="md"
    :dismissible="!busy && !working"
    :close-on-backdrop="false"
    @close="close"
  >
    <section class="part" aria-label="Tên miền đang gắn">
      <h3 class="part-title">Đang gắn ({{ rows.length }})</h3>
      <ul v-if="rows.length || gone.length" class="list">
        <li v-for="r in rows" :key="r.domain" class="row">
          <span class="what">
            <span class="name">{{ r.domain }}</span>
            <span class="sub">
              {{ subOf(r) }}
            </span>
          </span>
          <BaseBadge v-if="covers(r.site.cert.mode ? r.site.cert.domains : [], r.domain)" class="cert" tone="ok">Có SSL</BaseBadge>
          <BaseBadge v-else class="cert" tone="neutral">Chưa có SSL</BaseBadge>
          <BaseButton
            size="sm"
            :aria-label="`Gỡ ${r.domain} khỏi project`"
            :loading="working === r.domain"
            :disabled="busy || (!!working && working !== r.domain)"
            @click="remove(r.site, r.domain)"
          >
            Gỡ
          </BaseButton>
        </li>
        <li v-for="r in gone" :key="`x-${r.domain}`" class="row is-removed">
          <span class="what">
            <span class="name">{{ r.domain }}</span>
            <span class="sub">Vừa gỡ. Website vẫn còn với các tên miền khác.</span>
          </span>
          <BaseButton
            size="sm"
            variant="primary"
            :loading="working === r.domain"
            :disabled="busy || (!!working && working !== r.domain)"
            @click="restore(r)"
          >
            Thêm lại
          </BaseButton>
        </li>
      </ul>
      <p v-else class="none">Project chưa gắn tên miền nào.</p>
      <SiteDetached v-for="s in detached" :key="s.name" :site="s" @attached="emit('changed', $event)" />
    </section>

    <form :id="formId" class="part" novalidate @submit.prevent="add">
      <h3 class="part-title">Gắn thêm</h3>
      <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
      <AlertBox v-if="added && addedSite" :tone="lacking.length ? 'warn' : 'ok'">
        <div class="ssl">
          <span class="ssl-text">
            Đã gắn {{ added.names.join(', ') }}.
            <template v-if="lacking.length">
              Chứng chỉ SSL chưa có {{ lacking.length > 1 ? 'các tên này' : 'tên này' }}<template
                v-if="addedSite.cert.mode && addedSite.force_https"
                >, mà website đang tự chuyển sang HTTPS nên khách sẽ thấy cảnh báo bảo mật</template
              >: hãy xin lại SSL.
            </template>
          </span>
          <BaseButton v-if="lacking.length" size="sm" variant="primary" @click="openSsl">
            <template #icon><AppIcon name="lock" :size="13" /></template>
            Xin SSL
          </BaseButton>
        </div>
      </AlertBox>
      <FormField
        v-slot="f"
        label="Tên miền mới"
        :error="fieldError"
        hint="Chỉ nhập tên miền muốn gắn thêm, mỗi dòng một tên. Muốn có cả www thì thêm một dòng nữa."
      >
        <textarea
          :id="f.id"
          v-model="text"
          class="input is-mono lines"
          rows="2"
          placeholder="www.example.com"
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
          :aria-invalid="f.invalid || undefined"
          :aria-describedby="f.describedby"
          @input="fieldError = ''"
        />
      </FormField>
      <DomainCheckList v-if="items.length" :items="items" :server-ips="serverIps" :show-main="target === NEW" />
      <FormField
        v-if="sites.length"
        v-slot="f"
        label="Gắn vào"
        :hint="
          target === NEW
            ? 'SSL, giới hạn tốc độ, cấu hình nginx và nhật ký tách riêng với website đang có.'
            : 'Dùng chung SSL, cài đặt và nhật ký với các tên miền của website này.'
        "
      >
        <select :id="f.id" v-model="target" class="input" :aria-describedby="f.describedby">
          <option v-for="s in sites" :key="s.name" :value="s.name">Website đang có: {{ mainOf(s) }}</option>
          <option :value="NEW">Tạo website riêng</option>
        </select>
      </FormField>
    </form>

    <template #footer>
      <BaseButton :disabled="busy || !!working" @click="close">Đóng</BaseButton>
      <BaseButton type="submit" :form="formId" variant="primary" :loading="busy" :disabled="!!working || !items.length">
        {{ target === NEW ? 'Tiếp tục' : 'Gắn tên miền' }}
      </BaseButton>
    </template>
  </BaseModal>
</template>

<style scoped>
.part {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 10px;
}
.part + .part {
  margin-top: 18px;
  padding-top: 16px;
  border-top: 1px solid var(--border);
}
.part-title {
  margin: 0;
  font-size: var(--fs-md);
  font-weight: 600;
}
.list {
  max-height: 300px;
  margin: 0;
  padding: 0;
  overflow-y: auto;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  list-style: none;
}
.row {
  display: flex;
  align-items: center;
  gap: 8px 10px;
  padding: 8px 10px 8px 12px;
}
.row + .row {
  border-top: 1px solid var(--border);
}
.row.is-removed {
  background: var(--warn-soft);
}
.is-removed .name {
  text-decoration: line-through;
  color: var(--text-2);
}
.what {
  display: grid;
  flex: 1;
  min-width: 0;
}
.name {
  font-family: var(--font-mono);
  font-size: var(--fs-sm);
  font-weight: 600;
  overflow-wrap: anywhere;
}
.sub,
.none {
  font-size: var(--fs-xs);
  color: var(--text-2);
  overflow-wrap: anywhere;
}
.none {
  margin: 0;
  font-size: var(--fs-sm);
}
@media (max-width: 520px) {
  .row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .cert {
    grid-row: 2;
    justify-self: start;
  }
  .row > :last-child {
    grid-row: 1 / span 2;
    grid-column: 2;
  }
  .row.is-removed > :last-child {
    grid-row: 1;
  }
}
.lines {
  resize: vertical;
}
.ssl {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 14px;
}
.ssl-text {
  flex: 1 1 240px;
  min-width: 0;
  overflow-wrap: anywhere;
}
</style>
