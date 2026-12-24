export interface ChartSeries {
  label: string
  /** name of the CSS custom property holding the series colour, e.g. "--chart-1" */
  color: string
  /** null = no sample there: the line breaks instead of bridging the gap */
  data: (number | null)[]
  /** dash pattern in px ([5, 4]), so a series differs by more than its colour */
  dash?: number[]
}

/**
 * percent: 0–100 axis. rate: bytes per second. count: whole numbers
 * (connections, failed sign-ins). number: plain values with decimals (load).
 */
export type ChartKind = 'percent' | 'rate' | 'count' | 'number'

export interface ChartMark {
  /** Unix seconds */
  t: number
  /** CSS custom property, e.g. "--danger" */
  color: string
  label: string
}
