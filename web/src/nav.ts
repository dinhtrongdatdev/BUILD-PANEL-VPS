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
  /** further pages of the module that are not in the sidebar (detail views) */
  subPages?: NavSubPage[]
}

export interface NavSubPage {
  /** route name, unique */
  name: string
  /** path below "/", may contain params ("projects/:name") */
  path: string
  component: () => Promise<{ default: Component }>
}

export const navItems: NavItem[] = [
  { name: 'dashboard', path: '', label: 'Tổng quan', icon: 'dashboard', component: () => import('./pages/DashboardPage.vue') },
  {
    name: 'projects',
    path: 'projects',
    label: 'Go Project',
    icon: 'box',
    component: () => import('./pages/ProjectsPage.vue'),
    subPages: [
      { name: 'project-detail', path: 'projects/:name', component: () => import('./pages/ProjectDetailPage.vue') },
    ],
  },
  { name: 'files', path: 'files', label: 'File', icon: 'folder', component: () => import('./pages/FilesPage.vue') },
  { name: 'database', path: 'database', label: 'Cơ sở dữ liệu', icon: 'database', component: () => import('./pages/DatabasePage.vue') },
  { name: 'security', path: 'security', label: 'Bảo mật', icon: 'shield', component: () => import('./pages/SecurityPage.vue') },
  { name: 'logs', path: 'logs', label: 'Nhật ký', icon: 'logs', component: () => import('./pages/LogsPage.vue') },
  { name: 'settings', path: 'settings', label: 'Cài đặt', icon: 'settings', component: () => import('./pages/SettingsPage.vue') },
]
