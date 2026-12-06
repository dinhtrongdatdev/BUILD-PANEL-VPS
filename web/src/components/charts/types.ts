export interface ChartSeries {
  label: string
  /** name of the CSS custom property holding the series colour, e.g. "--chart-1" */
  color: string
  data: number[]
}

export type ChartKind = 'percent' | 'rate'
