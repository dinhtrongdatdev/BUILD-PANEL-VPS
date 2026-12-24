<script setup lang="ts">
import { nextTick, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { ApiError } from '../api/http'
import { clearSession, currentStage, session, stagePath, takeReturnTo } from '../state/session'
import AlertBox from './ui/AlertBox.vue'
import AppIcon from './ui/AppIcon.vue'
import BaseButton from './ui/BaseButton.vue'
import BrandMark from './ui/BrandMark.vue'
import BrandWord from './ui/BrandWord.vue'

// Shown instead of the app when the API starts answering bare 404s: the
// panel hides behind a secret entrance path and its gate cookie (12 h, bound
// to the client IP) is no longer valid. Nothing is polled while this is up.
const router = useRouter()
const busy = ref(false)
const stillClosed = ref(false)
const title = ref<HTMLElement | null>(null)

onMounted(() => title.value?.focus())

async function retry(): Promise<void> {
  if (busy.value) return
  busy.value = true
  stillClosed.value = false
  try {
    session.user = await api.me({ skipAuthRedirect: true })
    session.ready = true
    session.gateClosed = false
    // The page underneath comes back as it was, unless it no longer matches
    // the session (e.g. the gate closed before the first /me answered).
    const stage = currentStage()
    if ((router.currentRoute.value.meta.stage ?? 'full') !== stage) {
      void router.replace(stage === 'full' ? takeReturnTo() : stagePath(stage))
    }
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      // Through the gate again, but the login session did not survive.
      clearSession()
      session.gateClosed = false
      void router.replace('/login')
    } else {
      stillClosed.value = true
      await nextTick()
      title.value?.focus()
    }
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <main class="auth">
    <div class="auth-main">
      <div class="auth-brand">
        <BrandMark :size="30" />
        <BrandWord :height="16" />
      </div>
      <section class="auth-card auth-card-wide" aria-labelledby="gate-title">
        <h1 id="gate-title" ref="title" class="auth-title" tabindex="-1">Phiên truy cập panel đã hết hạn</h1>
        <p class="auth-lead">
          Để ẩn mình trước các công cụ dò quét, panel chỉ trả lời những trình duyệt đã đi qua đường dẫn truy cập bí
          mật. Quyền truy cập đó hết hạn sau 12 giờ hoặc khi địa chỉ IP của bạn thay đổi.
        </p>
        <p>Hãy mở lại đường dẫn truy cập bí mật của panel (trong một thẻ khác cũng được), rồi bấm “Thử lại”.</p>
        <AlertBox v-if="stillClosed" tone="warn">Vẫn chưa truy cập được. Hãy mở lại đường dẫn bí mật trước.</AlertBox>
        <BaseButton variant="primary" block :loading="busy" @click="retry">
          <template #icon><AppIcon name="refresh" :size="14" /></template>
          Thử lại
        </BaseButton>
      </section>
    </div>
  </main>
</template>
