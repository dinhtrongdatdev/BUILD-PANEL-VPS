<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { AlertsChat, AlertsConf } from '../../api/types'
import AlertBox from '../../components/ui/AlertBox.vue'
import BaseButton from '../../components/ui/BaseButton.vue'
import BaseCard from '../../components/ui/BaseCard.vue'
import EmptyState from '../../components/ui/EmptyState.vue'
import FormField from '../../components/ui/FormField.vue'
import SkeletonBlock from '../../components/ui/SkeletonBlock.vue'
import { toast } from '../../state/toast'
import { dateTime } from '../../utils/format'

// Where problems are sent: a Telegram chat through a bot of the
// administrator's, and email through their SMTP server. The token and the
// password never come back from the server: an empty field keeps them.
const form = reactive<AlertsConf>({
  telegram_on: false,
  telegram_token: '',
  telegram_has_token: false,
  telegram_chat: '',
  telegram_chat_name: '',
  email_on: false,
  smtp_host: '',
  smtp_port: 587,
  smtp_user: '',
  smtp_pass: '',
  smtp_has_pass: false,
  email_from: '',
  email_to: '',
  level: 'warn',
  resolved: true,
  last_sent: 0,
  last_error: '',
})
const loaded = ref(false)
const loadError = ref('')
const error = ref('')
const busy = ref<'' | 'save' | 'telegram' | 'email' | 'chats'>('')

function fill(c: AlertsConf): void {
  Object.assign(form, c, { telegram_token: '', smtp_pass: '' })
}

async function load(): Promise<void> {
  loadError.value = ''
  try {
    fill(await api.alerts())
    loaded.value = true
  } catch (e) {
    if (!isHandled(e)) loadError.value = errorMessage(e)
  }
}
onMounted(load)

async function run(what: typeof busy.value, fn: () => Promise<void>): Promise<void> {
  if (busy.value) return
  busy.value = what
  error.value = ''
  try {
    await fn()
  } catch (e) {
    if (!isHandled(e)) error.value = errorMessage(e)
  } finally {
    busy.value = ''
  }
}

const save = (): Promise<void> =>
  run('save', async () => {
    fill(await api.alertsSet({ ...form }))
    toast.success(form.telegram_on || form.email_on ? 'Đã lưu: panel sẽ báo khi có sự cố' : 'Đã lưu: không gửi cảnh báo')
  })

const test = (channel: 'telegram' | 'email'): Promise<void> =>
  run(channel, async () => {
    await api.alertsTest(channel, { ...form })
    toast.success('Đã gửi tin thử, hãy kiểm tra ' + (channel === 'telegram' ? 'Telegram' : 'hộp thư'))
  })

// ---- who the bot can write to ----

const chats = ref<AlertsChat[]>([])
const bot = ref('')
const looked = ref(false)

const findChats = (): Promise<void> =>
  run('chats', async () => {
    const r = await api.alertsChats(form.telegram_token)
    chats.value = r.chats
    bot.value = r.bot
    looked.value = true
    if (r.chats.length && !r.chats.some((c) => c.id === form.telegram_chat)) choose(r.chats[0])
  })

function choose(c: AlertsChat): void {
  form.telegram_chat = c.id
  form.telegram_chat_name = c.name
}

const chatText = computed(() => form.telegram_chat_name || form.telegram_chat)
</script>

<template>
  <BaseCard v-if="!loaded" title="Cảnh báo">
    <EmptyState v-if="loadError" icon="alert" title="Không tải được cài đặt cảnh báo">
      {{ loadError }}
      <template #actions><BaseButton @click="load">Thử lại</BaseButton></template>
    </EmptyState>
    <SkeletonBlock v-else width="60%" />
  </BaseCard>

  <form v-else class="stack" novalidate @submit.prevent="save">
    <AlertBox v-if="form.last_error" tone="warn">Lần gửi gần nhất bị lỗi: {{ form.last_error }}</AlertBox>

    <BaseCard title="Telegram" subtitle="Nhanh nhất: tin tới điện thoại trong khoảng một phút">
      <label class="switch">
        <input v-model="form.telegram_on" type="checkbox" />
        <span class="switch-track"><span class="switch-thumb" /></span>
        <span class="switch-text"><span class="switch-label">Gửi cảnh báo qua Telegram</span></span>
      </label>
      <div v-if="form.telegram_on" class="fields">
        <FormField
          v-slot="f"
          label="1. Token của bot"
          hint="Mở @BotFather trên Telegram, gửi /newbot, đặt tên, rồi dán token nhận được. Nên dùng bot riêng cho panel."
        >
          <input
            :id="f.id"
            v-model="form.telegram_token"
            class="input is-mono"
            type="password"
            autocomplete="off"
            spellcheck="false"
            :placeholder="form.telegram_has_token ? 'Đã lưu, để trống nếu không đổi' : '123456789:AAE…'"
            :aria-describedby="f.describedby"
          />
        </FormField>
        <div class="field">
          <span class="field-label">2. Nơi nhận</span>
          <p class="field-hint">
            Mở bot vừa tạo rồi bấm <strong>Start</strong> (hoặc thêm bot vào nhóm), sau đó bấm nút dưới đây.
          </p>
          <div class="line">
            <BaseButton :loading="busy === 'chats'" :disabled="!form.telegram_token && !form.telegram_has_token" @click="findChats">
              Tìm nơi nhận
            </BaseButton>
            <span v-if="chatText">Đang chọn: <strong>{{ chatText }}</strong></span>
          </div>
          <div v-if="chats.length > 1" class="chats" role="radiogroup" aria-label="Nơi nhận">
            <label v-for="c in chats" :key="c.id" class="check">
              <input type="radio" name="chat" :checked="c.id === form.telegram_chat" @change="choose(c)" />
              {{ c.name || c.id }}
            </label>
          </div>
          <p v-if="looked && !chats.length" class="none" role="status">
            Chưa có ai nhắn cho bot.
            <a v-if="bot" :href="`https://t.me/${bot}`" target="_blank" rel="noopener noreferrer">Mở @{{ bot }}</a>, bấm
            Start rồi tìm lại.
          </p>
        </div>
        <div>
          <BaseButton :loading="busy === 'telegram'" :disabled="!form.telegram_chat" @click="test('telegram')">Gửi thử</BaseButton>
        </div>
      </div>
    </BaseCard>

    <BaseCard title="Email" subtitle="Qua hộp thư của bạn (Gmail, email công ty…)">
      <label class="switch">
        <input v-model="form.email_on" type="checkbox" />
        <span class="switch-track"><span class="switch-thumb" /></span>
        <span class="switch-text"><span class="switch-label">Gửi cảnh báo qua email</span></span>
      </label>
      <div v-if="form.email_on" class="fields two">
        <FormField v-slot="f" label="Gửi tới" hint="Nhiều địa chỉ thì cách nhau bởi dấu phẩy.">
          <input :id="f.id" v-model="form.email_to" class="input" type="text" placeholder="ban@example.com" :aria-describedby="f.describedby" />
        </FormField>
        <div class="host">
          <FormField v-slot="f" label="Máy chủ SMTP">
            <input :id="f.id" v-model="form.smtp_host" class="input" placeholder="smtp.gmail.com" spellcheck="false" />
          </FormField>
          <FormField v-slot="f" label="Port">
            <input :id="f.id" v-model.number="form.smtp_port" class="input" type="number" min="1" max="65535" />
          </FormField>
        </div>
        <FormField v-slot="f" label="Tài khoản">
          <input :id="f.id" v-model="form.smtp_user" class="input" autocomplete="off" placeholder="ban@gmail.com" spellcheck="false" />
        </FormField>
        <FormField v-slot="f" label="Mật khẩu" hint="Gmail: dùng mật khẩu ứng dụng (myaccount.google.com/apppasswords).">
          <input
            :id="f.id"
            v-model="form.smtp_pass"
            class="input"
            type="password"
            autocomplete="new-password"
            :placeholder="form.smtp_has_pass ? 'Đã lưu, để trống nếu không đổi' : ''"
            :aria-describedby="f.describedby"
          />
        </FormField>
        <FormField v-slot="f" label="Địa chỉ gửi (không bắt buộc)" hint="Để trống: dùng luôn tài khoản ở trên.">
          <input :id="f.id" v-model="form.email_from" class="input" placeholder="canhbao@example.com" spellcheck="false" :aria-describedby="f.describedby" />
        </FormField>
        <div class="wide">
          <BaseButton :loading="busy === 'email'" :disabled="!form.email_to || !form.smtp_host" @click="test('email')">Gửi thử</BaseButton>
        </div>
      </div>
    </BaseCard>

    <BaseCard title="Báo những gì">
      <fieldset class="level">
        <legend class="sr-only">Mức báo</legend>
        <label class="check"><input v-model="form.level" type="radio" value="warn" /> Mọi cảnh báo và sự cố</label>
        <label class="check"><input v-model="form.level" type="radio" value="crit" /> Chỉ sự cố nghiêm trọng</label>
      </fieldset>
      <label class="check"><input v-model="form.resolved" type="checkbox" /> Báo cả khi sự cố đã hết</label>
      <p class="note">
        Sự cố nghiêm trọng được gửi ngay, cảnh báo thường gửi sau 3 phút nếu vẫn còn. Mục bạn đã bỏ qua ở trang Giám sát
        thì không gửi. Nếu cả VPS mất mạng hay tắt nguồn, panel không gửi được tin lúc đó; khi VPS chạy lại panel sẽ báo.
      </p>
      <p v-if="form.last_sent" class="note">Tin gần nhất: {{ dateTime(form.last_sent) }}</p>
    </BaseCard>

    <AlertBox v-if="error" tone="danger">{{ error }}</AlertBox>
    <div><BaseButton type="submit" variant="primary" :loading="busy === 'save'">Lưu</BaseButton></div>
  </form>
</template>

<style scoped>
.fields {
  display: grid;
  gap: 14px;
  margin-top: 14px;
}
.fields :deep(.field),
.field {
  margin: 0;
}
@media (min-width: 720px) {
  .two {
    grid-template-columns: 1fr 1fr;
    align-items: start;
  }
  .wide {
    grid-column: 1 / -1;
  }
}
.host {
  display: grid;
  grid-template-columns: 1fr 96px;
  gap: 10px;
}
.line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  margin-top: 6px;
  overflow-wrap: anywhere;
}
.chats {
  display: grid;
  gap: 6px;
  margin-top: 10px;
}
.none {
  margin: 8px 0 0;
  color: var(--warn);
}
.level {
  display: grid;
  gap: 8px;
  margin: 0 0 12px;
  padding: 0;
  border: 0;
}
.note {
  margin: 10px 0 0;
  color: var(--text-2);
  font-size: var(--fs-sm);
}
</style>
