// A website's rate limit as the forms edit it, and its wording.

import type { SiteRateLimit } from '../../api/types'
import { num } from '../../utils/format'

export interface RateForm {
  on: boolean
  rate: string
  burst: string
  ban: boolean
  banAfter: string
  banHours: string
}

/** What a new rule starts from: a page with its images and scripts is tens of requests at once. */
export const RATE_DEFAULT: SiteRateLimit = { rate: 20, burst: 100, ban_after: 600, ban_hours: 1 }

export const RATE_PRESETS: { label: string; hint: string; rule: SiteRateLimit }[] = [
  { label: 'Website thường', hint: '20 request/giây, vượt 100; chặn sau 600 lần bị từ chối/phút', rule: RATE_DEFAULT },
  { label: 'Nghiêm (đang bị tấn công)', hint: '5 request/giây, vượt 30; chặn sau 120 lần/phút, 24 giờ', rule: { rate: 5, burst: 30, ban_after: 120, ban_hours: 24 } },
  { label: 'API nhiều request', hint: '100 request/giây, vượt 300; chặn sau 3.000 lần/phút', rule: { rate: 100, burst: 300, ban_after: 3000, ban_hours: 1 } },
]

export function toForm(r: SiteRateLimit): RateForm {
  const base = r.rate > 0 ? r : RATE_DEFAULT
  return {
    on: r.rate > 0,
    rate: String(base.rate),
    burst: String(base.burst),
    ban: r.rate > 0 ? r.ban_after > 0 : true,
    banAfter: String(base.ban_after || RATE_DEFAULT.ban_after),
    banHours: String(base.ban_hours || RATE_DEFAULT.ban_hours),
  }
}

const int = (s: string): number | null => (/^\d+$/.test(s.trim()) ? Number(s.trim()) : null)

/** The rule, or what is wrong with the form. */
export function fromForm(f: RateForm): { rule?: SiteRateLimit; errors: Record<string, string> } {
  const errors: Record<string, string> = {}
  if (!f.on) return { rule: { rate: 0, burst: 0, ban_after: 0, ban_hours: 0 }, errors }
  const rate = int(f.rate)
  const burst = int(f.burst)
  const after = int(f.banAfter)
  const hours = int(f.banHours)
  if (rate === null || rate < 1 || rate > 10000) errors.rate = 'Từ 1 đến 10.000 request mỗi giây.'
  if (burst === null || burst > 100000) errors.burst = 'Từ 0 đến 100.000.'
  if (f.ban && (after === null || after < 1 || after > 1000000)) errors.banAfter = 'Từ 1 đến 1.000.000 lần mỗi phút.'
  if (f.ban && (hours === null || hours < 1 || hours > 720)) errors.banHours = 'Từ 1 đến 720 giờ.'
  if (Object.keys(errors).length) return { errors }
  return { rule: { rate: rate!, burst: burst!, ban_after: f.ban ? after! : 0, ban_hours: f.ban ? hours! : 0 }, errors }
}

/** "20 request/giây mỗi IP, vượt 100 · tự chặn 1 giờ sau 600 lần/phút", or "Không giới hạn". */
export function rateText(r: SiteRateLimit | undefined | null): string {
  if (!r || r.rate <= 0) return 'Không giới hạn'
  let t = `${num(r.rate)} request/giây mỗi IP, cho vượt ${num(r.burst)}`
  if (r.ban_after > 0) t += ` · tự chặn ${num(r.ban_hours)} giờ sau ${num(r.ban_after)} lần bị từ chối/phút`
  return t
}
