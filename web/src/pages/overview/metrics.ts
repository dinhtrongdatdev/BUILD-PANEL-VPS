import type { Board, BoardFigures } from '../../api/types'
import { num } from '../../utils/format'

export type MetricId = 'req' | 'err' | 'ms' | 'cpu' | 'mem' | 'disk'

export interface Metric {
  id: MetricId
  label: string
  /** heading of the chart */
  title: string
  unit: string
  /** 0–100 axis; the others fit their data */
  percent: boolean
}

export const METRICS: Metric[] = [
  { id: 'req', label: 'Request/phút', title: 'Request mỗi phút, tất cả website', unit: '', percent: false },
  { id: 'err', label: 'Tỉ lệ lỗi 5xx', title: 'Tỉ lệ request bị lỗi 5xx', unit: '%', percent: false },
  { id: 'ms', label: 'Phản hồi TB', title: 'Thời gian phản hồi trung bình', unit: ' ms', percent: false },
  { id: 'cpu', label: 'CPU', title: 'CPU của VPS', unit: '%', percent: true },
  { id: 'mem', label: 'RAM', title: 'RAM của VPS', unit: '%', percent: true },
  { id: 'disk', label: 'Ổ đĩa', title: 'Dung lượng ổ đĩa đã dùng', unit: '%', percent: true },
]

export function figure(m: Metric, v: number | null | undefined): string {
  if (v === null || v === undefined) return '–'
  return `${num(v, v >= 100 || m.id === 'ms' ? 0 : 1)}${m.unit}`
}

export const before = (b: Board | null, m: Metric): number | null => (b ? (b.before[m.id as keyof BoardFigures] ?? null) : null)
