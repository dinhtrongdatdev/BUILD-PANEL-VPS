// The modules of the panel. This array drives both the sidebar and the router:
// to add a module (Project, Website, Database, File, …) append one entry
// here and create the page component it points to. Nothing else changes.

import type { Component } from 'vue'
import type { IconName } from './components/ui/icons'
import { healthCounts, panelUpdate, problemText } from './composables/useHealth'

export interface NavItem {
  /** route name, unique */
  name: string
  /** path below "/", without the leading slash ("" = the home page) */
  path: string
  /** starts a section of the sidebar, under this heading */
  section?: string
  /** sidebar label and page title */
  label: string
  icon: IconName
  /** lazy page component: () => import('./pages/…') */
  component: () => Promise<{ default: Component }>
  /** further pages of the module that are not in the sidebar (detail views) */
  subPages?: NavSubPage[]
  /** a count shown next to the label (reactive: read during render); null = none */
  badge?: () => NavBadge | null
}

export interface NavBadge {
  /** 0 = a plain dot: something new, nothing to count */
  count: number
  tone: 'danger' | 'warn' | 'info'
  /** what the count means, for screen readers and the tooltip */
  label: string
}

export interface NavSubPage {
  /** route name, unique */
  name: string
  /** path below "/", may contain params ("projects/:name") */
  path: string
  component: () => Promise<{ default: Component }>
}

export const navItems: NavItem[] = [
  { name: 'dashboard', path: '', section: 'Giám sát', label: 'Tổng quan', icon: 'dashboard', component: () => import('./pages/DashboardPage.vue') },
  { name: 'assistant', path: 'assistant', label: 'Trợ lý AI', icon: 'spark', component: () => import('./pages/AssistantPage.vue') },
  {
    name: 'health',
    path: 'health',
    label: 'Sự cố',
    icon: 'alert',
    component: () => import('./pages/HealthPage.vue'),
    subPages: [
      { name: 'health-checks', path: 'health/checks', component: () => import('./pages/HealthChecksPage.vue') },
      { name: 'health-incidents', path: 'health/incidents', component: () => import('./pages/HealthIncidentsPage.vue') },
      { name: 'incident', path: 'health/incidents/:id', component: () => import('./pages/IncidentPage.vue') },
    ],
    badge: () => {
      const { crit, warn, problems } = healthCounts.value
      return problems ? { count: problems, tone: crit ? 'danger' : 'warn', label: problemText(crit, warn) } : null
    },
  },
  {
    name: 'health-traffic',
    path: 'health/traffic',
    label: 'Lưu lượng',
    icon: 'bars',
    component: () => import('./pages/HealthTrafficPage.vue'),
    subPages: [
      { name: 'health-suspects', path: 'health/suspects', component: () => import('./pages/HealthSuspectsPage.vue') },
      { name: 'health-attacks', path: 'health/attacks', component: () => import('./pages/HealthAttacksPage.vue') },
    ],
  },
  { name: 'alerts', path: 'alerts', label: 'Cảnh báo', icon: 'bell', component: () => import('./pages/AlertsPage.vue') },
  {
    name: 'websites',
    path: 'websites',
    section: 'Vận hành',
    label: 'Website',
    icon: 'globe',
    component: () => import('./pages/WebsitesPage.vue'),
    subPages: [
      { name: 'website-detail', path: 'websites/:name', component: () => import('./pages/WebsiteDetailPage.vue') },
    ],
  },
  {
    name: 'projects',
    path: 'projects',
    label: 'Project',
    icon: 'box',
    component: () => import('./pages/ProjectsPage.vue'),
    subPages: [
      {
        name: 'python-project-detail',
        path: 'projects/python/:name',
        component: () => import('./pages/PythonProjectDetailPage.vue'),
      },
      {
        name: 'node-project-detail',
        path: 'projects/node/:name',
        component: () => import('./pages/NodeProjectDetailPage.vue'),
      },
      { name: 'project-detail', path: 'projects/:name', component: () => import('./pages/ProjectDetailPage.vue') },
    ],
  },
  { name: 'database', path: 'database', label: 'Cơ sở dữ liệu', icon: 'database', component: () => import('./pages/DatabasePage.vue') },
  { name: 'files', path: 'files', label: 'File', icon: 'folder', component: () => import('./pages/FilesPage.vue') },
  { name: 'tasks', path: 'tasks', label: 'Tác vụ định kỳ', icon: 'clock', component: () => import('./pages/TasksPage.vue') },
  { name: 'terminal', path: 'terminal', label: 'Terminal', icon: 'terminal', component: () => import('./pages/TerminalPage.vue') },
  {
    name: 'apps',
    path: 'apps',
    section: 'Máy chủ',
    label: 'Ứng dụng',
    icon: 'apps',
    component: () => import('./pages/AppsPage.vue'),
    subPages: [
      { name: 'app-python', path: 'apps/python', component: () => import('./pages/PythonPage.vue') },
      { name: 'app-node', path: 'apps/node', component: () => import('./pages/NodePage.vue') },
      { name: 'app-php', path: 'apps/php', component: () => import('./pages/PhpPage.vue') },
      { name: 'app-detail', path: 'apps/:name', component: () => import('./pages/AppDetailPage.vue') },
    ],
  },
  { name: 'security', path: 'security', label: 'Bảo mật', icon: 'shield', component: () => import('./pages/SecurityPage.vue') },
  { name: 'logs', path: 'logs', label: 'Nhật ký', icon: 'logs', component: () => import('./pages/LogsPage.vue') },
  { name: 'system', path: 'system', label: 'Hệ thống', icon: 'server', component: () => import('./pages/SystemPage.vue') },
  {
    name: 'settings',
    path: 'settings',
    label: 'Cài đặt',
    icon: 'settings',
    component: () => import('./pages/SettingsPage.vue'),
    badge: () => {
      const u = panelUpdate.value
      return u ? { count: 0, tone: 'info', label: u.tag ? `Có bản VPanel mới: ${u.tag}` : 'Có bản VPanel mới' } : null
    },
  },
]
