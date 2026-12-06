// The modules of the panel. This array drives both the sidebar and the router:
// to add a module (Go Project, Website, Database, File, …) append one entry
// here and create the page component it points to. Nothing else changes.

import type { Component } from 'vue'
import type { IconName } from './components/ui/icons'

export interface NavItem {
  /** route name, unique */
  name: string
  /** path below "/", without the leading slash ("" = the home page) */
  path: string
  /** sidebar label and page title */
  label: string
  icon: IconName
  /** lazy page component: () => import('./pages/…') */
  component: () => Promise<{ default: Component }>
}

export const navItems: NavItem[] = [
  { name: 'dashboard', path: '', label: 'Tổng quan', icon: 'dashboard', component: () => import('./pages/DashboardPage.vue') },
  { name: 'security', path: 'security', label: 'Bảo mật', icon: 'shield', component: () => import('./pages/SecurityPage.vue') },
  { name: 'logs', path: 'logs', label: 'Nhật ký', icon: 'logs', component: () => import('./pages/LogsPage.vue') },
  { name: 'settings', path: 'settings', label: 'Cài đặt', icon: 'settings', component: () => import('./pages/SettingsPage.vue') },
]
