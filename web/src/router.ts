import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import { navItems } from './nav'
import { currentStage, ensureSession, session, stagePath, type SessionStage } from './state/session'
import { toast } from './state/toast'

declare module 'vue-router' {
  interface RouteMeta {
    /** session stage a route requires; defaults to "full" (signed in) */
    stage?: SessionStage
    title?: string
    /** login screens: a 401 here is shown inline instead of redirecting */
    guest?: boolean
  }
}

const routes: RouteRecordRaw[] = [
  {
    path: '/login',
    component: () => import('./layouts/AuthLayout.vue'),
    meta: { guest: true },
    children: [
      {
        path: '',
        name: 'login',
        component: () => import('./pages/auth/LoginPage.vue'),
        meta: { stage: 'none', title: 'Đăng nhập' },
      },
      {
        path: 'totp',
        name: 'login-totp',
        component: () => import('./pages/auth/TotpPage.vue'),
        meta: { stage: 'totp', title: 'Xác thực hai bước' },
      },
      {
        path: 'enroll',
        name: 'login-enroll',
        component: () => import('./pages/auth/EnrollPage.vue'),
        meta: { stage: 'enroll', title: 'Thiết lập xác thực hai bước' },
      },
    ],
  },
  {
    path: '/',
    component: () => import('./layouts/AppLayout.vue'),
    meta: { stage: 'full' },
    children: navItems.flatMap((item): RouteRecordRaw[] => [
      { path: item.path, name: item.name, component: item.component, meta: { title: item.label } },
      ...(item.subPages ?? []).map(
        (sub): RouteRecordRaw => ({
          path: sub.path,
          name: sub.name,
          component: sub.component,
          meta: { title: item.label },
        }),
      ),
    ]),
  },
  // Go and Python projects were two modules before they became the tabs of "Project".
  { path: '/python', redirect: (to) => ({ path: '/projects', query: { ...to.query, tab: 'python' }, hash: to.hash }) },
  { path: '/python/:name', redirect: (to) => ({ path: `/projects/python/${encodeURIComponent(String(to.params.name))}`, query: to.query, hash: to.hash }) },
  { path: '/:pathMatch(.*)*', redirect: '/' },
]

export const router = createRouter({
  history: createWebHistory('/'),
  routes,
  // A #hash scrolls to that element, clear of the sticky top bar.
  scrollBehavior: (to, _from, saved) => saved ?? (to.hash ? { el: to.hash, top: 64 } : { top: 0 }),
})

// /api/auth/me is asked once (ensureSession caches); after that every
// navigation is checked against the stage the session is in, so a half-done
// login can only see its own screen and a signed-in user never sees /login.
router.beforeEach(async (to) => {
  await ensureSession()
  // the alerts were a tab of the settings; messages already sent link there
  if (to.name === 'settings' && to.query.tab === 'alerts') return { name: 'alerts', replace: true }
  const stage = currentStage()
  const required = to.meta.stage ?? 'full'
  if (required === stage) return true
  if (required === 'full' && stage === 'none') session.returnTo = to.fullPath
  return { path: stagePath(stage), replace: true }
})

router.afterEach((to, _from, failure) => {
  if (failure) return // still on the page before
  document.title = to.meta.title ? `${to.meta.title} · VPanel` : 'VPanel'
})

router.onError(() => {
  // Typically a lazy chunk that no longer exists after the panel was upgraded.
  toast.error('Không tải được trang. Hãy tải lại trình duyệt (F5).')
})
