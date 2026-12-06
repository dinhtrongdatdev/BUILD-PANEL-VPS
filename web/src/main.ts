import { createApp } from 'vue'
import App from './App.vue'
import { configureHttp } from './api/http'
import { router } from './router'
import { settleConfirm } from './state/confirm'
import { requestElevation, settleElevation } from './state/elevate'
import { clearSession, session } from './state/session'
import { initTheme } from './state/theme'
import { toast } from './state/toast'
import './styles/tokens.css'
import './styles/base.css'
import './styles/components.css'
import './styles/layout.css'

initTheme()

configureHttp({
  // 401 outside the login screens: the session is gone.
  onUnauthorized() {
    const route = router.currentRoute.value
    if (route.meta.guest) return false
    const wasSignedIn = session.user !== null
    if (wasSignedIn) session.returnTo = route.fullPath
    clearSession()
    settleElevation(false)
    if (wasSignedIn) toast.info('Phiên đăng nhập đã hết hạn. Vui lòng đăng nhập lại.')
    void router.replace('/login')
    return true
  },
  requestElevation,
  onGateClosed() {
    session.gateClosed = true
    settleElevation(false)
    settleConfirm(false)
  },
})

createApp(App).use(router).mount('#app')
