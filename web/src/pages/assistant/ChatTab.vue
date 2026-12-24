<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { AIChat, AIChatFull, AIConf, AIFinding, AIUsage } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import AppIcon from '../../components/ui/AppIcon.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseModal from '../../components/ui/BaseModal.vue'
import BrandMark from '../../components/ui/BrandMark.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { useHealth } from '../../composables/useHealth'
import { useNow } from '../../composables/useNow'
import { confirmDialog } from '../../state/confirm'
import { toast } from '../../state/toast'
import { num, timeAgo } from '../../utils/format'
import { isProblem, levelMeta, panelRoute } from '../health/levels'
import AnswerText from './AnswerText.vue'
import FindingCard from './FindingCard.vue'
import { AREAS, areaOf, whereOf } from './areas'

// The conversation on the left, and on the right what to do about each
// problem found. The core goes on answering when this page is closed; while
// it does, the conversation is read again every second.
const props = defineProps<{ conf: AIConf }>()
const emit = defineEmits<{ used: [u: AIUsage]; setup: [] }>()

const route = useRoute()
const router = useRouter()
const now = useNow(15_000)
const { health } = useHealth()

const ALL = 'Rà soát toàn bộ hệ thống giúp tôi'
const ASKS = ['Vì sao website chậm?', 'Có IP nào đáng nghi không?', 'Truy vấn SQL nào nặng nhất?', 'Tóm tắt 24 giờ qua']
const POLL_MS = 1000

const chat = ref<AIChatFull | null>(null)
const text = ref('')
const error = ref('')
const loadError = ref('')
const sending = ref(false)
const stopping = ref(false)
const log = ref<HTMLElement | null>(null)
const box = ref<HTMLTextAreaElement | null>(null)

const chatId = computed(() => {
  const n = Number(route.query.chat)
  return Number.isSafeInteger(n) && n > 0 ? n : 0
})
const running = computed(() => !!chat.value?.running)

// ---- reading ----

let timer: number | undefined
let ctl: AbortController | null = null
let alive = true

async function read(): Promise<void> {
  window.clearTimeout(timer)
  ctl?.abort()
  const id = chatId.value
  if (!id) return
  const c = new AbortController()
  ctl = c
  try {
    const r = await api.aiChat(id, { signal: c.signal })
    if (c.signal.aborted || !alive) return
    const down = atEnd()
    const ended = running.value && !r.running
    const first = !chat.value
    chat.value = r
    loadError.value = ''
    if (!r.running) stopping.value = false
    emit('used', r.used)
    // While it works, its latest step is in view; the answer is read from its start.
    if (ended || (first && !r.running)) void toQuestion()
    else if (down) void toEnd()
  } catch (e) {
    if (isHandled(e) || c.signal.aborted || !alive) return
    if (!chat.value) loadError.value = errorMessage(e)
  }
  if (alive && running.value && !document.hidden) timer = window.setTimeout(read, POLL_MS)
}

function onVisibility(): void {
  if (!document.hidden && running.value) void read()
}

watch(chatId, (id) => {
  if (chat.value?.id === id) return
  chat.value = null
  loadError.value = error.value = ''
  picked.value = null
  void read()
})

onMounted(async () => {
  document.addEventListener('visibilitychange', onVisibility)
  if (typeof route.query.q === 'string') {
    text.value = route.query.q.slice(0, 4000)
    void nextTick(grow)
  }
  if (chatId.value) return void read()
  if (!props.conf.on) return
  // An answer still being written is what the administrator came for.
  try {
    const open = (await api.aiChats()).find((c) => c.running)
    if (open && alive && !chatId.value) await router.replace({ query: { ...route.query, chat: open.id } })
  } catch {
    // the list has its own message
  }
})
onBeforeUnmount(() => {
  alive = false
  window.clearTimeout(timer)
  ctl?.abort()
  document.removeEventListener('visibilitychange', onVisibility)
})

/** whoever scrolled up to read is left there */
function atEnd(): boolean {
  const el = log.value
  return !el || el.scrollHeight - el.scrollTop - el.clientHeight < 80
}
async function toEnd(): Promise<void> {
  await nextTick()
  const el = log.value
  if (el) el.scrollTop = el.scrollHeight
}

async function toQuestion(): Promise<void> {
  await nextTick()
  const el = log.value
  const q = el?.querySelectorAll<HTMLElement>('.me')
  if (el && q?.length) el.scrollTop = q[q.length - 1].offsetTop - 14
}

// ---- asking ----

async function ask(q: string): Promise<void> {
  q = q.trim()
  if (!q || sending.value || running.value) return
  sending.value = true
  error.value = ''
  try {
    const c = await api.aiAsk(chatId.value, q)
    if (!alive) return
    if (text.value.trim() === q) text.value = ''
    void nextTick(grow)
    pane.value = 'chat'
    if (chatId.value !== c.id) await router.replace({ query: { chat: c.id } })
    else await read()
    void toEnd()
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    sending.value = false
  }
}

function onKey(e: KeyboardEvent): void {
  // While a Vietnamese input method is composing, Enter ends the word.
  if (e.key !== 'Enter' || e.shiftKey || e.isComposing || e.keyCode === 229) return
  e.preventDefault()
  void ask(text.value)
}

function grow(): void {
  const el = box.value
  if (!el) return
  el.style.height = 'auto'
  el.style.height = `${Math.min(el.scrollHeight, 140)}px`
}

async function stop(): Promise<void> {
  stopping.value = true
  try {
    await api.aiStop()
    void read()
  } catch (e) {
    stopping.value = false
    if (!isHandled(e)) error.value = errorMessage(e)
  }
}

async function fresh(): Promise<void> {
  list.value = null
  await router.replace({ query: {} })
  pane.value = 'chat'
  box.value?.focus()
}

// ---- the parts of the VPS, by the panel's own checks ----

const areas = computed(() =>
  AREAS.map((a) => {
    const bad = (health.value?.checks ?? []).filter((c) => isProblem(c.level) && !c.ignored && areaOf(c) === a.id)
    const meta = levelMeta(bad.some((c) => c.level === 'crit') ? 'crit' : bad.length ? 'warn' : 'ok')
    return { ...a, meta, count: bad.length, note: !health.value ? 'Đang kiểm tra' : bad.length ? bad[0].title : 'Đang ổn' }
  }),
)

// ---- what to do ----

const pane = ref<'chat' | 'todo'>('chat')
const picked = ref<string | null>(null)
/** the problems of the latest answer that has any */
const todo = computed<{ key: string; f: AIFinding }[]>(() => {
  const m = [...(chat.value?.messages ?? [])].reverse().find((x) => x.findings.length)
  return m ? m.findings.map((f, i) => ({ key: `${m.id}-${i}`, f })) : []
})
async function pick(key: string): Promise<void> {
  if (!todo.value.some((t) => t.key === key)) return
  picked.value = key
  pane.value = 'todo'
  await nextTick()
  const el = document.getElementById(`todo-${key}`)
  el?.scrollIntoView({ block: 'nearest' })
  el?.focus({ preventScroll: true })
}

// ---- conversations from before ----

const list = ref<AIChat[] | null>(null)
const listError = ref('')
const showList = ref(false)
async function openList(): Promise<void> {
  showList.value = true
  listError.value = ''
  try {
    list.value = await api.aiChats()
  } catch (e) {
    if (!isHandled(e)) listError.value = errorMessage(e)
  }
}
async function go(id: number): Promise<void> {
  showList.value = false
  pane.value = 'chat'
  await router.replace({ query: { chat: id } })
}
async function forget(c: AIChat): Promise<void> {
  if (!(await confirmDialog({ title: 'Xóa cuộc trò chuyện này?', message: `"${c.title}" sẽ bị xóa khỏi panel.`, confirmText: 'Xóa', danger: true }))) return
  try {
    await api.aiForget(c.id)
    toast.success('Đã xóa cuộc trò chuyện')
    if (c.id === chatId.value) await router.replace({ query: {} })
    list.value = list.value?.filter((x) => x.id !== c.id) ?? null
  } catch (e) {
    if (!isHandled(e)) listError.value = errorMessage(e)
  }
}

const money = (v: number): string => (v > 0 && v < 0.01 ? 'dưới 0,01' : num(v, 2))
const spent = computed(() => {
  const { used: u, limit, limit_usd: usd } = props.conf
  if (u.priced && usd > 0) return `Hôm nay ${money(u.cost)} / ${num(usd, 2)} USD`
  return `Hôm nay ${num(u.in + u.out)} / ${num(limit)} token`
})
const took = (u: AIUsage): string => (u.priced ? `${money(u.cost)} USD` : `${num(u.in + u.out)} token`)
</script>

<template>
  <div v-if="!conf.on" class="card">
    <EmptyState icon="spark" title="Kết nối AI để bắt đầu">
      Dùng khóa API của bạn ở OpenRouter, OpenAI, Google Gemini hoặc nơi khác theo chuẩn OpenAI. AI chỉ xem và hướng dẫn, không tự thay đổi gì trên VPS.
      <template #actions><BaseButton variant="primary" @click="emit('setup')">Kết nối AI</BaseButton></template>
    </EmptyState>
  </div>

  <div v-else class="ai">
    <div class="bar">
      <BaseButton variant="primary" :disabled="running || sending" @click="ask(ALL)">
        <template #icon><AppIcon name="search" :size="16" /></template>
        Rà soát toàn bộ
      </BaseButton>
      <BaseButton :disabled="!chatId" @click="fresh">
        <template #icon><AppIcon name="plus" :size="16" /></template>
        Cuộc mới
      </BaseButton>
      <BaseButton @click="openList">
        <template #icon><AppIcon name="history" :size="16" /></template>
        Lịch sử
      </BaseButton>
      <span class="spent">{{ spent }}</span>
    </div>

    <ul class="areas" aria-label="Tình trạng từng phần, theo các kiểm tra của panel">
      <li v-for="a in areas" :key="a.id">
        <button type="button" :disabled="running || sending" :title="`Hỏi AI: ${a.ask}`" @click="ask(a.ask)">
          <AppIcon :name="a.icon" :size="20" :class="`is-${a.meta.tone}`" />
          <span class="name">{{ a.label }}<template v-if="a.count">: {{ a.count }}</template></span>
          <span class="note">{{ a.note }}</span>
        </button>
      </li>
    </ul>

    <div class="seg pick" role="group" aria-label="Phần đang xem">
      <button type="button" class="seg-btn" :aria-pressed="pane === 'chat'" @click="pane = 'chat'">Trò chuyện</button>
      <button type="button" class="seg-btn" :aria-pressed="pane === 'todo'" @click="pane = 'todo'">Cách xử lý ({{ todo.length }})</button>
    </div>

    <div class="duo">
      <section class="card chat" :class="{ off: pane !== 'chat' }" aria-label="Trò chuyện">
        <div ref="log" class="log" role="log" aria-live="polite">
          <EmptyState v-if="loadError" icon="alert" title="Không tải được cuộc trò chuyện">
            {{ loadError }}
            <template #actions><BaseButton @click="read">Thử lại</BaseButton></template>
          </EmptyState>
          <div v-else-if="chatId && !chat" class="skeleton-stack" aria-hidden="true"><SkeletonBlock width="45%" /><SkeletonBlock height="90px" /></div>
          <div v-else-if="!chat" class="hello">
            <BrandMark :size="44" />
            <h2>Bạn muốn kiểm tra gì?</h2>
            <p>AI xem số liệu, nhật ký và các thay đổi gần đây rồi trả lời. Bấm một câu có sẵn hoặc tự gõ.</p>
          </div>
          <template v-for="m in chat?.messages ?? []" v-else :key="m.id">
            <p v-if="m.role === 'user'" class="me">{{ m.text }}</p>
            <div v-else class="bot">
              <BrandMark :size="28" class="mk" />
              <div class="x">
                <details v-if="m.steps.length && m.state !== 'running'" class="trace">
                  <summary><AppIcon name="eye" :size="15" />Đã xem {{ m.steps.length }} nguồn số liệu trong {{ m.sec }} giây<AppIcon name="chevron-right" :size="15" class="chev" /></summary>
                  <ul>
                    <li v-for="(s, i) in m.steps" :key="i">{{ s.label }}<template v-if="!s.ok"> (không đọc được)</template></li>
                  </ul>
                </details>
                <ul v-else-if="m.state === 'running'" class="live">
                  <li v-for="(s, i) in m.steps" :key="i">
                    <AppIcon :name="s.ok ? 'check' : 'info'" :size="15" />{{ s.label }}<template v-if="!s.ok"> (không đọc được)</template>
                  </li>
                  <li class="on"><span class="spinner" aria-hidden="true" />{{ stopping ? 'Đang dừng' : m.steps.length ? 'Đang phân tích' : 'Đang bắt đầu' }}</li>
                </ul>
                <AnswerText v-if="m.text" :text="m.text" />
                <AlertBox v-if="m.state === 'error'" tone="danger">{{ m.error }}</AlertBox>
                <p v-else-if="m.state === 'stopped'" class="muted">{{ m.error }}</p>
                <FindingCard v-for="(f, i) in m.findings" :key="i" :f="f" :active="picked === `${m.id}-${i}`" @open="pick(`${m.id}-${i}`)" />
                <p v-if="m.state !== 'running' && m.used.in" class="cost">{{ timeAgo(Math.min(m.time, now), now) }} · {{ m.model }} · {{ took(m.used) }}</p>
              </div>
            </div>
          </template>
        </div>

        <form class="box" @submit.prevent="ask(text)">
          <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
          <div v-if="!running" class="asks" :class="{ later: chat?.messages.length }">
            <button v-for="q in ASKS" :key="q" type="button" class="btn btn-secondary btn-sm" :disabled="sending" @click="ask(q)">
              <span class="btn-label">{{ q }}</span>
            </button>
          </div>
          <div class="comp">
            <textarea
              ref="box"
              v-model="text"
              rows="1"
              maxlength="4000"
              placeholder="Hỏi về website, project, database…"
              aria-label="Câu hỏi cho AI"
              @input="grow"
              @keydown="onKey"
            />
            <BaseButton v-if="running" :loading="stopping" @click="stop">
              <template #icon><AppIcon name="stop" :size="16" /></template>
              Dừng
            </BaseButton>
            <BaseButton v-else variant="primary" type="submit" :loading="sending" :disabled="!text.trim()">
              <template #icon><AppIcon name="arrow-up" :size="16" /></template>
              Gửi
            </BaseButton>
          </div>
          <p class="under">AI chỉ xem và hướng dẫn, có thể sai. Mật khẩu và khóa được che trước khi gửi đi.<span class="spent2">{{ ` ${spent}.` }}</span></p>
        </form>
      </section>

      <section class="card todo" :class="{ off: pane !== 'todo' }" aria-labelledby="ai-todo">
        <header>
          <h2 id="ai-todo">Cách xử lý</h2>
          <p>{{ todo.length ? `${todo.length} vấn đề, nặng nhất ở trên` : 'Theo từng vấn đề AI tìm thấy' }}</p>
        </header>
        <div class="tl">
          <EmptyState v-if="!todo.length" icon="check-circle" title="Chưa có việc nào">Bấm Rà soát toàn bộ để AI tìm vấn đề. Cách xử lý từng việc sẽ hiện ở đây.</EmptyState>
          <article v-for="t in todo" :id="`todo-${t.key}`" :key="t.key" class="job" :class="{ 'is-active': picked === t.key }" tabindex="-1">
            <h3><AppIcon :name="levelMeta(t.f.level).icon" :size="16" :class="`is-${levelMeta(t.f.level).tone}`" />{{ t.f.title }}</h3>
            <p class="where">{{ levelMeta(t.f.level).label }} · {{ whereOf(t.f) }}</p>
            <ol>
              <li v-for="(s, i) in t.f.steps" :key="i">{{ s }}</li>
            </ol>
            <div class="acts">
              <RouterLink v-if="panelRoute(t.f.link)" class="btn btn-secondary btn-sm" :to="panelRoute(t.f.link)!"><span class="btn-label">Mở trang xử lý</span></RouterLink>
              <BaseButton size="sm" variant="ghost" :disabled="running || sending" @click="ask(`Giải thích kỹ hơn vấn đề: ${t.f.title} (${whereOf(t.f)}). Vì sao xảy ra và nên làm gì trước?`)">Hỏi kỹ hơn</BaseButton>
            </div>
          </article>
        </div>
      </section>
    </div>

    <BaseModal :open="showList" title="Các cuộc trò chuyện" size="md" @close="showList = false">
      <AlertBox v-if="listError" tone="danger">{{ listError }}</AlertBox>
      <SkeletonBlock v-else-if="!list" width="60%" />
      <EmptyState v-else-if="!list.length" icon="history" title="Chưa có cuộc trò chuyện nào" />
      <ul v-if="list?.length" class="old">
        <li v-for="c in list" :key="c.id">
          <button type="button" class="oldgo" :aria-current="c.id === chatId || undefined" @click="go(c.id)">
            <span class="t">{{ c.title }}</span>
            <span class="muted">{{ c.running ? 'Đang trả lời' : timeAgo(Math.min(c.updated, now), now) }}</span>
          </button>
          <BaseButton size="sm" variant="ghost" :disabled="c.running" :aria-label="`Xóa cuộc trò chuyện ${c.title}`" @click="forget(c)">Xóa</BaseButton>
        </li>
      </ul>
      <p v-if="list?.length" class="muted keep">Panel giữ 100 cuộc gần nhất.</p>
    </BaseModal>
  </div>
</template>

<style scoped>
.ai {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 12px;
}
.bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.spent {
  margin-left: auto;
  font-size: var(--fs-sm);
  color: var(--text-2);
  font-variant-numeric: tabular-nums;
}
.is-danger {
  color: var(--danger);
}
.is-warn {
  color: var(--warn);
}
.is-ok {
  color: var(--ok);
}
.is-neutral {
  color: var(--accent);
}
.muted {
  color: var(--text-2);
}

.areas {
  display: grid;
  grid-template-columns: repeat(5, minmax(0, 1fr));
  gap: 10px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.areas button {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: 0 10px;
  align-items: center;
  width: 100%;
  height: 100%;
  padding: 10px 14px;
  border: 1px solid var(--border);
  border-radius: var(--radius-lg);
  background: var(--surface);
  text-align: left;
}
.areas button:hover:not(:disabled) {
  border-color: var(--border-strong);
}
.areas button:disabled {
  cursor: default;
}
.areas .icon {
  grid-row: span 2;
}
.areas .name {
  font-weight: 600;
}
.areas .note {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--fs-sm);
  color: var(--text-2);
}

.pick {
  display: none;
  justify-self: start;
}
.duo {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 360px;
  gap: 12px;
  height: calc(100vh - 356px);
  height: calc(100dvh - 356px);
  min-height: 460px;
}
.chat,
.todo {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
}
.log {
  position: relative;
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 18px;
  padding: 18px 20px;
  overflow-y: auto;
  overscroll-behavior: contain;
}
.hello {
  display: grid;
  justify-items: center;
  gap: 8px;
  margin: auto;
  text-align: center;
  color: var(--text-2);
}
.hello h2 {
  margin-top: 4px;
  font-size: var(--fs-lg);
  font-weight: 650;
  color: var(--text);
}
.hello p {
  max-width: 46ch;
}
.me {
  align-self: flex-end;
  max-width: 80%;
  padding: 9px 15px;
  border-radius: 18px 18px 5px 18px;
  background: var(--accent-solid);
  color: var(--on-accent);
  white-space: pre-line;
  overflow-wrap: anywhere;
}
.bot {
  display: grid;
  grid-template-columns: 28px minmax(0, 1fr);
  gap: 12px;
}
.x {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 12px;
  padding-top: 3px;
}
.trace {
  width: fit-content;
  max-width: 100%;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.trace summary {
  display: flex;
  align-items: center;
  gap: 7px;
  min-height: 24px;
  cursor: pointer;
  list-style: none;
}
.trace summary::-webkit-details-marker {
  display: none;
}
.trace[open] .chev {
  transform: rotate(90deg);
}
.trace ul {
  display: grid;
  gap: 4px;
  margin: 6px 0 0 7px;
  padding-left: 14px;
  border-left: 1px solid var(--border-strong);
  list-style: none;
}
.live {
  display: grid;
  gap: 6px;
  margin: 0;
  padding: 0;
  list-style: none;
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.live li {
  display: flex;
  align-items: center;
  gap: 8px;
}
.live .icon {
  color: var(--ok);
}
.live .on {
  color: var(--text);
  font-weight: 500;
}
.cost {
  font-size: var(--fs-xs);
  color: var(--text-2);
}

.box {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 10px;
  padding: 10px 14px 12px;
  border-top: 1px solid var(--border);
}
.asks {
  display: flex;
  gap: 8px;
  overflow-x: auto;
  scrollbar-width: none;
}
.asks .btn {
  flex: none;
}
.comp {
  display: flex;
  align-items: flex-end;
  gap: 8px;
  padding: 5px 5px 5px 16px;
  border: 1px solid var(--border-strong);
  border-radius: 24px;
}
.comp:focus-within {
  border-color: var(--accent);
  box-shadow: 0 0 0 1px var(--accent);
}
.comp textarea {
  flex: 1;
  min-width: 0;
  max-height: 140px;
  padding: calc((var(--tap) - 1.5em) / 2) 0;
  border: 0;
  outline: 0;
  background: none;
  color: inherit;
  font: inherit;
  line-height: 1.5;
  resize: none;
}
.spent2 {
  display: none;
}
.under {
  font-size: var(--fs-xs);
  color: var(--text-2);
}

.todo header {
  padding: 12px 16px;
  border-bottom: 1px solid var(--border);
}
.todo header h2 {
  font-size: var(--fs-md);
  font-weight: 600;
}
.todo header p,
.job .where {
  font-size: var(--fs-sm);
  color: var(--text-2);
}
.tl {
  position: relative;
  flex: 1;
  overflow-y: auto;
}
.job {
  display: grid;
  gap: 8px;
  padding: 14px 16px;
  border-bottom: 1px solid var(--border);
  overflow-wrap: anywhere;
}
.job.is-active {
  background: var(--accent-soft);
}
.job:focus {
  outline: none;
}
.job h3 {
  display: grid;
  grid-template-columns: 16px minmax(0, 1fr);
  gap: 8px;
  font-size: var(--fs-md);
  font-weight: 600;
  line-height: 1.4;
}
.job h3 .icon {
  margin-top: 2px;
}
.job ol {
  display: grid;
  gap: 4px;
  margin: 0;
  padding-left: 20px;
}
.acts {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.old {
  margin: 0;
  padding: 0;
  list-style: none;
}
.old li {
  display: flex;
  align-items: center;
  gap: 8px;
  border-bottom: 1px solid var(--border);
}
.oldgo {
  flex: 1;
  display: grid;
  gap: 2px;
  min-width: 0;
  min-height: var(--tap);
  padding: 8px 4px;
  border: 0;
  background: none;
  text-align: left;
}
.oldgo .t {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.oldgo:hover .t {
  color: var(--accent);
}
.oldgo[aria-current] .t {
  font-weight: 600;
}
.oldgo .muted,
.keep {
  font-size: var(--fs-sm);
}
.keep {
  margin-top: 10px;
}

@container page (max-width: 900px) {
  .areas {
    display: flex;
    overflow-x: auto;
    scrollbar-width: none;
  }
  .areas li {
    flex: none;
  }
  .areas button {
    padding: 8px 12px;
  }
  .areas .icon {
    grid-row: auto;
  }
  .areas .note {
    display: none;
  }
  .pick {
    display: inline-flex;
  }
  .duo {
    grid-template-columns: minmax(0, 1fr);
    height: calc(100vh - 376px);
    height: calc(100dvh - 376px);
    min-height: 420px;
  }
  .off {
    display: none;
  }
}
@container page (max-width: 600px) {
  .log {
    padding: 14px 12px;
  }
  .bot {
    grid-template-columns: minmax(0, 1fr);
  }
  .bot .mk {
    display: none;
  }
  .box {
    padding: 8px 10px 10px;
  }
  .bar .btn {
    flex: 1 1 auto;
    padding-inline: 10px;
  }
  .spent,
  .asks.later {
    display: none;
  }
  .spent2 {
    display: inline;
  }
}
</style>
