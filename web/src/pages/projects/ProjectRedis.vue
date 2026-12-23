<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { EnvVar, RedisUser, RedisUserSetReq, ServiceInfo } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import FormField from '../../components/ui/FormField.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { usePolling } from '../../composables/usePolling'
import { confirmDialog } from '../../state/confirm'
import { toast } from '../../state/toast'
import { dateTime } from '../../utils/format'
import { isServiceUp } from '../apps/catalog'
import RedisKeys from '../redis/RedisKeys.vue'
import CopyValue from '../database/CopyValue.vue'

// "Redis" of a project: its own Redis (ACL) user, which reads and writes
// only the keys starting with its prefix, so a project that is broken into
// cannot read or wipe the other projects' data. Creating it, rotating its
// password, writing the connection into the project's environment, deleting it.
const props = defineProps<{ project: string; env: EnvVar[] }>()
const emit = defineEmits<{
  /** the project's environment was rewritten (and the project restarted): fetch it again */
  envChanged: []
}>()

/** the variables set_env writes, in this order */
const ENV_KEYS = ['REDIS_URL', 'REDIS_USERNAME', 'REDIS_PASSWORD', 'REDIS_KEY_PREFIX'] as const
const ENV_LIST = ENV_KEYS.join(', ')
/** what the server accepts as a key prefix */
const PREFIX_RE = /^[A-Za-z0-9:_.-]{1,64}$/

const service = shallowRef<ServiceInfo | null>(null)
/** the service list arrived at least once */
const loaded = ref(false)
const loadError = ref('')
const users = shallowRef<RedisUser[] | null>(null)
const usersError = ref('')
/** the default user needs a password; null = not known */
const passwordEnabled = ref<boolean | null>(null)

// Bumped whenever an action answers, so that a poll already on its way (and
// carrying the list from before the action) is dropped.
let epoch = 0

const poll = usePolling(async (signal) => {
  const mine = epoch
  try {
    const list = await api.services({ signal })
    if (mine !== epoch) return
    const s = list.find((x) => x.name === 'redis') ?? null
    service.value = s
    loaded.value = true
    loadError.value = ''
    if (!s?.installed) {
      users.value = null
      usersError.value = ''
      return
    }
  } catch (e) {
    if (!isHandled(e) && !loaded.value) loadError.value = errorMessage(e)
    return
  }

  try {
    const list = await api.redisUsers({ signal })
    if (mine !== epoch) return
    users.value = list
    usersError.value = ''
  } catch (e) {
    if (isHandled(e) || mine !== epoch) return
    if (!users.value) usersError.value = errorMessage(e)
  }

  // Only for the warning below: a failure here changes nothing else.
  try {
    passwordEnabled.value = (await api.redis({ signal })).password_enabled
  } catch {
    // keep what we had
  }
}, 15_000)

function retry(): void {
  loadError.value = ''
  usersError.value = ''
  poll.refresh()
}

const installed = computed(() => !!service.value?.installed)
const running = computed(() => !!service.value && isServiceUp(service.value.state))
const user = computed(() => users.value?.find((u) => u.name === props.project) ?? null)

// ---- the environment of the project ----
/** set_env just succeeded: trust it until the page brings the project's new environment */
const envPending = ref(false)
watch(
  () => props.env,
  () => {
    envPending.value = false
  },
)

/** synced: the four variables hold this user; stale: some are there with other values */
const envState = computed<'synced' | 'stale' | 'absent'>(() => {
  const u = user.value
  if (!u) return 'absent'
  if (envPending.value) return 'synced'
  const want: Record<(typeof ENV_KEYS)[number], string> = {
    REDIS_URL: u.url,
    REDIS_USERNAME: u.name,
    REDIS_PASSWORD: u.password,
    REDIS_KEY_PREFIX: u.prefix,
  }
  const have = (k: string): string | undefined => props.env.find((e) => e.key === k)?.value
  if (ENV_KEYS.every((k) => have(k) === undefined)) return 'absent'
  return ENV_KEYS.every((k) => have(k) === want[k]) ? 'synced' : 'stale'
})

/** the connection string with the password hidden, until "Hiện" */
const maskedUrl = computed(() => {
  const u = user.value
  if (!u) return ''
  return u.password ? u.url.split(u.password).join('••••••••') : u.url
})

// ---- actions ----
type Action = '' | 'create' | 'rotate' | 'env' | 'delete'
const action = ref<Action>('')
/** what the server answered to the last action, shown above the card's content */
const actionError = ref('')

async function save(req: Omit<RedisUserSetReq, 'name'>): Promise<RedisUser> {
  const u = await api.redisUserSet({ name: props.project, ...req })
  epoch++
  users.value = [...(users.value ?? []).filter((x) => x.name !== u.name), u]
  if (req.set_env) {
    envPending.value = true
    emit('envChanged')
  }
  poll.refresh()
  return u
}

/** A failed action may still have changed something (the user made, the environment not): look again. */
function failed(e: unknown): void {
  if (isHandled(e)) return
  actionError.value = errorMessage(e)
  epoch++
  poll.refresh()
}

// create
const prefix = ref(`${props.project}:`)
const prefixError = ref('')
const setEnv = ref(true)
const shownPrefix = computed(() => prefix.value.trim() || `${props.project}:`)

async function create(): Promise<void> {
  if (action.value) return
  const p = prefix.value.trim()
  if (p && !PREFIX_RE.test(p)) {
    prefixError.value = 'Tiền tố chỉ gồm chữ, số và : _ . - (tối đa 64 ký tự).'
    return
  }
  prefixError.value = ''
  actionError.value = ''
  action.value = 'create'
  const withEnv = setEnv.value
  try {
    const u = await save({ prefix: p, set_env: withEnv })
    toast.success(
      withEnv
        ? `Đã tạo user Redis ${u.name} và đưa vào biến môi trường; project đang khởi động lại`
        : `Đã tạo user Redis ${u.name}`,
    )
  } catch (e) {
    failed(e)
  } finally {
    action.value = ''
  }
}

// rotate: a dialog, for the choice of writing the new password into the environment
const rotateOpen = ref(false)
const rotateEnv = ref(true)
const rotateError = ref('')

function openRotate(): void {
  if (action.value) return
  rotateEnv.value = true
  rotateError.value = ''
  rotateOpen.value = true
}

function closeRotate(): void {
  if (action.value !== 'rotate') rotateOpen.value = false
}

async function rotate(): Promise<void> {
  const u = user.value
  if (!u || action.value) return
  rotateError.value = ''
  actionError.value = ''
  action.value = 'rotate'
  const withEnv = rotateEnv.value
  try {
    // the current prefix goes along: an empty one would mean "<name>:"
    await save({ prefix: u.prefix, rotate: true, set_env: withEnv })
    rotateOpen.value = false
    toast.success(
      withEnv
        ? 'Đã đổi mật khẩu user Redis và cập nhật biến môi trường; project đang khởi động lại'
        : 'Đã đổi mật khẩu user Redis. Nhớ cập nhật cấu hình của ứng dụng.',
    )
  } catch (e) {
    if (isHandled(e)) return
    rotateError.value = errorMessage(e)
    epoch++
    poll.refresh()
  } finally {
    action.value = ''
  }
}

async function pushEnv(): Promise<void> {
  const u = user.value
  if (!u || action.value) return
  const ok = await confirmDialog({
    title: 'Đưa vào biến môi trường?',
    message: `Panel ghi ${ENV_LIST} của user ${u.name} vào biến môi trường của project (thay giá trị cũ nếu có), rồi khởi động lại project.`,
    confirmText: 'Ghi và khởi động lại',
  })
  if (!ok) return
  actionError.value = ''
  action.value = 'env'
  try {
    await save({ prefix: u.prefix, set_env: true })
    toast.success('Đã đưa thông tin Redis vào biến môi trường; project đang khởi động lại')
  } catch (e) {
    failed(e)
  } finally {
    action.value = ''
  }
}

async function remove(): Promise<void> {
  const u = user.value
  if (!u || action.value) return
  const ok = await confirmDialog({
    title: `Xóa user Redis ${u.name}?`,
    message:
      `Ứng dụng sẽ mất quyền truy cập Redis, trừ khi nó dùng mật khẩu mặc định của Redis. ` +
      `Dữ liệu (các khóa bắt đầu bằng ${u.prefix}) vẫn còn trong Redis; các biến REDIS_… trong biến môi trường của project không tự xóa.`,
    confirmText: 'Xóa user',
    danger: true,
  })
  if (!ok) return
  actionError.value = ''
  action.value = 'delete'
  try {
    await api.redisUserDelete(u.name)
    epoch++
    users.value = (users.value ?? []).filter((x) => x.name !== u.name)
    prefix.value = u.prefix
    prefixError.value = ''
    setEnv.value = true
    poll.refresh()
    toast.success(`Đã xóa user Redis ${u.name}`)
  } catch (e) {
    failed(e)
  } finally {
    action.value = ''
  }
}
</script>

<template>
  <div class="stack">
    <BaseCard title="Redis" subtitle="User Redis riêng của project: chỉ thấy các khóa của chính nó">
      <div class="rd">
        <div v-if="!loaded && loadError" class="rd-error">
          <p>Không tải được trạng thái Redis: {{ loadError }}</p>
          <BaseButton size="sm" @click="retry">Thử lại</BaseButton>
        </div>

        <div v-else-if="!loaded" class="skeleton-stack" aria-hidden="true">
          <SkeletonBlock width="45%" />
          <SkeletonBlock width="70%" />
        </div>

        <AlertBox v-else-if="!installed" tone="info">
          Muốn project có user Redis riêng, VPS cần cài Redis.
          <RouterLink :to="{ name: 'app-detail', params: { name: 'redis' } }">Cài Redis</RouterLink>
          trong trang Ứng dụng, rồi quay lại đây.
        </AlertBox>

        <div v-else-if="!users && usersError" class="rd-error">
          <p>Không tải được danh sách user Redis: {{ usersError }}</p>
          <BaseButton size="sm" @click="retry">Thử lại</BaseButton>
        </div>

        <div v-else-if="!users" class="skeleton-stack" aria-hidden="true">
          <SkeletonBlock width="45%" />
          <SkeletonBlock width="70%" />
        </div>

        <template v-else>
          <AlertBox v-if="!running" tone="warn">
            Redis đang không chạy: project không kết nối được, và panel không tạo hay đổi được user.
            <RouterLink :to="{ name: 'app-detail', params: { name: 'redis' } }">Mở Ứng dụng → Redis</RouterLink>
          </AlertBox>
          <AlertBox v-if="passwordEnabled === false" tone="warn">
            Redis đang không yêu cầu mật khẩu: mọi chương trình trên VPS vào được bằng user mặc định và thấy mọi khóa, nên
            user riêng chưa bảo vệ được gì. Bật “Yêu cầu mật khẩu” ở
            <RouterLink :to="{ name: 'database', query: { tab: 'redis' } }">Cơ sở dữ liệu → Redis</RouterLink>.
          </AlertBox>
          <AlertBox v-if="actionError" tone="danger">{{ actionError }}</AlertBox>

          <!-- no user yet -->
          <form v-if="!user" class="rd-form" novalidate @submit.prevent="create">
            <div class="rd-intro">
              <p>
                Mỗi project dùng một user Redis riêng: chỉ đọc/ghi được khóa bắt đầu bằng
                <code>{{ shownPrefix }}</code>, không chạy được FLUSHALL, KEYS, CONFIG…
              </p>
              <p>Nếu project bị hack, dữ liệu Redis của project khác vẫn an toàn.</p>
            </div>

            <FormField
              v-slot="f"
              label="Tiền tố khóa"
              hint="Gồm chữ, số và các ký tự : _ . - (tối đa 64). Không được trùng hay lồng vào tiền tố của project khác."
              :error="prefixError"
            >
              <input
                :id="f.id"
                v-model="prefix"
                class="input is-mono rd-prefix"
                type="text"
                autocomplete="off"
                autocapitalize="none"
                spellcheck="false"
                maxlength="64"
                :placeholder="`${project}:`"
                :disabled="action === 'create'"
                :aria-invalid="f.invalid || undefined"
                :aria-describedby="f.describedby"
                @input="prefixError = ''"
              />
            </FormField>

            <label class="check rd-check">
              <input v-model="setEnv" type="checkbox" :disabled="action === 'create'" />
              <span>
                Đưa thông tin kết nối vào biến môi trường của project ({{ ENV_LIST }}) — project sẽ khởi động lại
              </span>
            </label>

            <div>
              <BaseButton type="submit" variant="primary" :loading="action === 'create'">
                <template #icon><AppIcon name="key" :size="14" /></template>
                Tạo user Redis
              </BaseButton>
            </div>
          </form>

          <!-- the project's user -->
          <template v-else>
            <dl class="rd-facts">
              <div>
                <dt>User</dt>
                <dd class="is-mono">{{ user.name }}</dd>
              </div>
              <div>
                <dt>Tiền tố khóa</dt>
                <dd class="is-mono">{{ user.prefix }}</dd>
              </div>
              <div>
                <dt>Tạo lúc</dt>
                <dd>{{ dateTime(user.created) }}</dd>
              </div>
            </dl>

            <div class="rd-creds">
              <CopyValue label="Mật khẩu" :value="user.password" secret />
              <CopyValue label="URL kết nối" :value="user.url" :display="maskedUrl" secret />
            </div>

            <p v-if="envState === 'synced'" class="rd-env is-ok">
              <AppIcon name="check-circle" :size="14" />
              <span>Đã có trong biến môi trường của project: {{ ENV_LIST }}.</span>
            </p>
            <AlertBox v-else-if="envState === 'stale'" tone="warn">
              Các biến REDIS_… trong biến môi trường của project không khớp với user này (chẳng hạn sau khi đổi mật khẩu):
              ứng dụng có thể không kết nối được Redis. Bấm “Đưa vào biến môi trường” để cập nhật.
            </AlertBox>
            <p v-else class="rd-env">
              <AppIcon name="info" :size="14" />
              <span>
                Chưa có trong biến môi trường của project. Bấm “Đưa vào biến môi trường”, hoặc tự đặt thông tin trên vào
                cấu hình của ứng dụng.
              </span>
            </p>

            <div class="rd-actions">
              <BaseButton
                size="sm"
                :variant="envState === 'synced' ? 'secondary' : 'primary'"
                :loading="action === 'env'"
                :disabled="!!action && action !== 'env'"
                @click="pushEnv"
              >
                <template #icon><AppIcon name="settings" :size="14" /></template>
                Đưa vào biến môi trường
              </BaseButton>
              <BaseButton size="sm" :disabled="!!action" @click="openRotate">
                <template #icon><AppIcon name="key" :size="14" /></template>
                Đổi mật khẩu
              </BaseButton>
              <BaseButton
                size="sm"
                variant="ghost"
                class="rd-delete"
                :loading="action === 'delete'"
                :disabled="!!action && action !== 'delete'"
                @click="remove"
              >
                <template #icon><AppIcon name="trash" :size="14" /></template>
                Xóa user
              </BaseButton>
            </div>

            <div class="rd-dev">
              <p class="rd-dev-title">Cho lập trình viên</p>
              <ul>
                <li>
                  Mọi khóa phải bắt đầu bằng tiền tố, ví dụ <code>{{ user.prefix }}session:123</code>; kênh pub/sub cũng
                  vậy. Khóa khác tiền tố bị Redis từ chối (NOPERM).
                </li>
                <li>
                  <code>KEYS</code>, <code>FLUSHDB</code>, <code>FLUSHALL</code> bị từ chối: dùng
                  <code>SCAN 0 MATCH {{ user.prefix }}*</code> rồi <code>UNLINK</code> hoặc <code>DEL</code> từng khóa.
                </li>
                <li>
                  Go (go-redis): <code>redis.ParseURL(os.Getenv("REDIS_URL"))</code> đã gồm cả user lẫn mật khẩu.
                </li>
              </ul>
            </div>
          </template>
        </template>
      </div>

      <BaseModal
        :open="rotateOpen"
        :title="`Đổi mật khẩu user Redis ${project}?`"
        size="md"
        :dismissible="action !== 'rotate'"
        :close-on-backdrop="false"
        @close="closeRotate"
      >
        <form class="rd-modal" novalidate @submit.prevent="rotate">
          <p class="modal-text">
            Panel sinh mật khẩu mới cho user <code>{{ project }}</code> và mật khẩu cũ hết hiệu lực ngay: ứng dụng phải
            dùng mật khẩu mới thì mới kết nối được Redis.
          </p>
          <label class="check rd-check">
            <input v-model="rotateEnv" type="checkbox" :disabled="action === 'rotate'" />
            <span>Đưa thông tin kết nối mới vào biến môi trường của project ({{ ENV_LIST }}) — project sẽ khởi động lại</span>
          </label>
          <AlertBox v-if="!rotateEnv" tone="warn">
            Bạn phải tự cập nhật mật khẩu trong cấu hình của ứng dụng rồi khởi động lại nó; cho tới lúc đó ứng dụng không
            kết nối được Redis.
          </AlertBox>
          <AlertBox v-if="rotateError" tone="danger">{{ rotateError }}</AlertBox>
        </form>
        <template #footer>
          <BaseButton :disabled="action === 'rotate'" @click="closeRotate">Huỷ</BaseButton>
          <BaseButton variant="primary" :loading="action === 'rotate'" @click="rotate">Đổi mật khẩu</BaseButton>
        </template>
      </BaseModal>
    </BaseCard>

    <RedisKeys v-if="user && running" :key="user.prefix" :scope="{ project }" :prefix="user.prefix" />
  </div>
</template>

<style scoped>
.rd {
  display: grid;
  gap: 14px;
}
.rd-error {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 14px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.rd-error p {
  flex: 1 1 260px;
}

.rd-form {
  display: grid;
  gap: 14px;
}
.rd-intro {
  display: grid;
  gap: 2px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.rd-intro code {
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  color: var(--text);
  overflow-wrap: anywhere;
}
.rd-prefix {
  max-width: 320px;
}
.is-mono {
  font-family: var(--font-mono);
}
.input.is-mono {
  font-size: var(--fs-sm);
}

/* a long label: wraps under itself, the box stays at the first line */
.rd-check {
  align-items: flex-start;
  width: auto;
  font-size: var(--fs-sm);
  font-weight: 400;
}
.rd-check input {
  flex: none;
  margin-top: 2px;
}
.rd-check span {
  min-width: 0;
  overflow-wrap: anywhere;
}

.rd-facts {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
  gap: 12px 20px;
  margin: 0;
}
.rd-facts > div {
  min-width: 0;
}
.rd-facts dt {
  font-size: var(--fs-xs);
  color: var(--text-2);
}
.rd-facts dd {
  margin: 2px 0 0;
  font-size: var(--fs-sm);
  font-weight: 600;
  line-height: 1.5;
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}

.rd-creds {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: 10px 16px;
}

.rd-env {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.rd-env .icon {
  flex: none;
  margin-top: 3px;
}
.rd-env span {
  min-width: 0;
  overflow-wrap: anywhere;
}
.rd-env.is-ok {
  color: var(--ok);
}

.rd-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.rd-delete {
  color: var(--danger);
}
.rd-delete:hover:not(:disabled) {
  background: var(--danger-soft);
  color: var(--danger);
}

.rd-dev {
  padding-top: 12px;
  border-top: 1px solid var(--border);
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.rd-dev-title {
  margin-bottom: 4px;
  font-weight: 600;
  color: var(--text);
}
.rd-dev ul {
  display: grid;
  gap: 4px;
  margin: 0;
  padding-left: 18px;
}
.rd-dev code,
.rd-modal code {
  font-family: var(--font-mono);
  font-size: var(--fs-xs);
  color: var(--text);
  overflow-wrap: anywhere;
}

.rd-modal {
  display: grid;
  gap: 12px;
}
</style>
