import { computed, ref, shallowRef, type Ref, type ShallowRef } from 'vue'
import { api } from '../../api'
import { errorMessage, isHandled } from '../../api/http'
import type { AlertPlan, AlertRule, BoardItem, RuleMetric } from '../../api/types'
import { toast, toastError } from '../../state/toast'
import { num } from '../../utils/format'

/** What the administrator set for the alerts, with the websites and projects it can be about. */
export interface Plan {
  plan: ShallowRef<AlertPlan | null>
  items: ShallowRef<BoardItem[]>
  error: Ref<string>
  saving: Ref<boolean>
  load: () => Promise<void>
  /** Reads the plan again, changes it and stores it, so that another tab's change is not lost. */
  change: (f: (p: AlertPlan) => void, done: string) => Promise<boolean>
}

export function usePlan(): Plan {
  const plan = shallowRef<AlertPlan | null>(null)
  const items = shallowRef<BoardItem[]>([])
  const error = ref('')
  const saving = ref(false)

  async function load(): Promise<void> {
    error.value = ''
    try {
      const [p, b] = await Promise.all([api.alertPlan(), api.board('1h')])
      plan.value = p
      items.value = b.items
    } catch (e) {
      if (!isHandled(e)) error.value = errorMessage(e)
    }
  }

  async function change(f: (p: AlertPlan) => void, done: string): Promise<boolean> {
    if (saving.value) return false
    saving.value = true
    try {
      const p = await api.alertPlan()
      f(p)
      plan.value = await api.alertPlanSet(p)
      toast.success(done)
      return true
    } catch (e) {
      toastError(e)
      return false
    } finally {
      saving.value = false
    }
  }

  return { plan, items, error, saving, load, change }
}

export interface MetricDef {
  id: RuleMetric
  label: string
  /** what stands before the number */
  above: string
  unit: string
  /** the number on the page times this is what is stored */
  times: number
  preset: number
  minutes: number
  min: number
  max: number
  step: number
  hint: string
}

const M = (d: MetricDef): MetricDef => d

export const METRICS: Record<'site' | 'project' | 'vps', MetricDef[]> = {
  site: [
    M({ id: 'ms', label: 'Phản hồi chậm', above: 'Trung bình lâu hơn', unit: 'giây', times: 1000, preset: 2, minutes: 5, min: 0.1, max: 600, step: 0.1, hint: 'Cần ít nhất 3 lượt truy cập trong khoảng đó để tính trung bình.' }),
    M({ id: 'err', label: 'Nhiều lỗi 5xx', above: 'Lỗi nhiều hơn', unit: '% số request', times: 1, preset: 5, minutes: 5, min: 0.1, max: 100, step: 0.1, hint: 'Cần ít nhất 5 lượt truy cập trong khoảng đó.' }),
    M({ id: 'req', label: 'Truy cập tăng vọt', above: 'Nhiều hơn', unit: 'request mỗi phút', times: 1, preset: 1000, minutes: 5, min: 1, max: 10_000_000, step: 1, hint: 'Xem mức bình thường ở biểu đồ Lượt truy cập trong trang của website.' }),
    M({ id: 'none', label: 'Không có ai truy cập', above: '', unit: '', times: 1, preset: 0, minutes: 30, min: 0, max: 0, step: 1, hint: 'Hợp với website luôn có khách. Website ít khách sẽ báo nhầm vào ban đêm.' }),
  ],
  project: [
    M({ id: 'mem', label: 'RAM gần chạm giới hạn', above: 'Dùng nhiều hơn', unit: '% giới hạn RAM', times: 1, preset: 85, minutes: 5, min: 1, max: 100, step: 1, hint: 'Project không đặt giới hạn RAM thì không tính.' }),
    M({ id: 'cpu', label: 'Dùng nhiều CPU', above: 'Dùng nhiều hơn', unit: '% của một nhân', times: 1, preset: 80, minutes: 10, min: 1, max: 25_600, step: 1, hint: 'Project chạy được trên nhiều nhân thì có thể vượt 100%.' }),
  ],
  vps: [
    M({ id: 'cpu', label: 'CPU của VPS', above: 'Dùng nhiều hơn', unit: '%', times: 1, preset: 85, minutes: 10, min: 1, max: 100, step: 1, hint: 'Tính trên mọi nhân.' }),
    M({ id: 'mem', label: 'RAM của VPS', above: 'Dùng nhiều hơn', unit: '%', times: 1, preset: 85, minutes: 10, min: 1, max: 100, step: 1, hint: '' }),
    M({ id: 'disk', label: 'Ổ đĩa đầy', above: 'Đã dùng nhiều hơn', unit: '%', times: 1, preset: 75, minutes: 1, min: 1, max: 100, step: 1, hint: 'Báo sớm hơn mức có sẵn của panel.' }),
  ],
}

export const kindOf = (scope: string): 'site' | 'project' | 'vps' => (scope.startsWith('site') ? 'site' : scope.startsWith('project') ? 'project' : 'vps')

export const metricOf = (r: Pick<AlertRule, 'scope' | 'metric'>): MetricDef => METRICS[kindOf(r.scope)].find((m) => m.id === r.metric) ?? METRICS[kindOf(r.scope)][0]

export function scopeText(scope: string, items: BoardItem[]): string {
  if (scope === 'sites') return 'Mọi website'
  if (scope === 'projects') return 'Mọi project'
  if (scope === 'vps') return 'VPS'
  return targetText(scope, items)
}

/** "shop.vn" or "project shop" for site:<name> or project:<name> */
export function targetText(target: string, items: BoardItem[]): string {
  const [kind, name] = [target.slice(0, target.indexOf(':')), target.slice(target.indexOf(':') + 1)]
  const it = items.find((i) => i.kind === kind && i.name === name)
  return kind === 'project' ? `Project ${name}` : (it?.title ?? name)
}

/** "Trung bình lâu hơn 2 giây trong 5 phút" */
export function ruleText(r: AlertRule): string {
  const m = metricOf(r)
  if (m.id === 'none') return `Không có request nào trong ${r.minutes} phút`
  const v = `${m.above} ${num(r.value / m.times, 1)}${m.unit.startsWith('%') ? '' : ' '}${m.unit}`
  return m.id === 'disk' ? v : `${v} trong ${r.minutes} phút`
}

/** The same, inside a sentence */
export const ruleTail = (r: AlertRule): string => ruleText(r).replace(/^./, (c) => c.toLowerCase())

export const CHANNELS: Record<string, string> = { telegram: 'Telegram', email: 'Email' }

export const channelText = (channels: string[]): string => (channels.length ? channels.map((c) => CHANNELS[c] ?? c).join(' và ') : '')

export const useSorted = (items: () => BoardItem[]) => ({
  sites: computed(() => items().filter((i) => i.kind === 'site').sort((a, b) => a.title.localeCompare(b.title))),
  projects: computed(() => items().filter((i) => i.kind === 'project').sort((a, b) => a.name.localeCompare(b.name))),
})
