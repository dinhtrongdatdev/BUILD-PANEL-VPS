// Shared by the "Địa chỉ tấn công" card, its dialogs and the Monitoring page:
// the time windows, how a ban and an event kind are shown, and the summary
// of a ban-many / unban-many.

import type { AttackerEventKind, AttackerHours, AttackerRow, FirewallBulkResp } from '../../api/types'
import type { IconName } from '../../components/ui/icons'
import { toast } from '../../state/toast'
import { clock, dateTime, duration, shortDate } from '../../utils/format'

export const WINDOWS: { hours: AttackerHours; label: string; since: string }[] = [
  { hours: 1, label: '1 giờ', since: 'trong 1 giờ qua' },
  { hours: 24, label: '24 giờ', since: 'trong 24 giờ qua' },
  { hours: 168, label: '7 ngày', since: 'trong 7 ngày qua' },
  { hours: 720, label: '30 ngày', since: 'trong 30 ngày qua' },
]

/** "trong 24 giờ qua" */
export function sinceText(hours: number): string {
  return WINDOWS.find((w) => w.hours === hours)?.since ?? `trong ${duration(hours * 3600)} qua`
}

export const BAN_HOURS_MAX = 8760
export const BAN_REASON_MAX = 120
export const DEFAULT_BAN_REASON = 'dò mật khẩu / quét'

export const BAN_PRESETS = [
  { hours: 1, label: '1 giờ' },
  { hours: 24, label: '24 giờ' },
  { hours: 168, label: '7 ngày' },
  { hours: 720, label: '30 ngày' },
  { hours: 8760, label: '1 năm' },
]

export const ADMIN_HINT =
  'Quản trị viên đã đăng nhập thành công từ IP này trong 30 ngày qua: panel không chặn địa chỉ này.'
export const YOUR_IP_HINT = 'Đây là IP của bạn: chặn nó sẽ khóa bạn khỏi máy chủ.'

type Tone = 'neutral' | 'accent' | 'ok' | 'warn' | 'danger'

const KINDS: Record<AttackerEventKind, { label: string; icon: IconName; tone: Tone }> = {
  panel_fail: { label: 'Đăng nhập panel sai', icon: 'lock', tone: 'warn' },
  ssh_fail: { label: 'SSH thất bại', icon: 'terminal', tone: 'warn' },
  entrance_probe: { label: 'Dò đường dẫn panel', icon: 'search', tone: 'neutral' },
  rate_limited: { label: 'Gửi quá nhanh', icon: 'clock', tone: 'neutral' },
  ban: { label: 'Bị chặn', icon: 'ban', tone: 'danger' },
  ssh_login: { label: 'Đăng nhập SSH thành công', icon: 'check-circle', tone: 'ok' },
  ban_spared: { label: 'Không chặn (danh sách loại trừ)', icon: 'shield', tone: 'accent' },
  ssh_spared: { label: 'Không chặn (IP quản trị viên)', icon: 'shield', tone: 'accent' },
}

export function eventKind(kind: string): { label: string; icon: IconName; tone: Tone } {
  return KINDS[kind as AttackerEventKind] ?? { label: kind || 'Khác', icon: 'info', tone: 'neutral' }
}

/** "08/12 14:30", with the year when it is not this year's */
export function stamp(ts: number, seconds = false): string {
  if (!ts) return '–'
  const d = new Date(ts * 1000)
  if (d.getFullYear() !== new Date().getFullYear()) return seconds ? dateTime(ts) : `${shortDate(ts)}/${d.getFullYear()} ${clock(ts)}`
  return `${shortDate(ts)} ${clock(ts, seconds)}`
}

/** The ban in force on a row, as a badge; null when it is not banned. */
export function banBadge(r: AttackerRow): { text: string; tone: Tone; title: string } | null {
  if (!r.banned) return null
  const until = r.ban_until > 0 ? ` đến ${stamp(r.ban_until)}` : ''
  if (r.ban_soft) {
    return {
      text: `Khóa đăng nhập${until}`,
      tone: 'warn',
      title: `Panel từ chối đăng nhập từ IP này, nhưng tường lửa không chặn kết nối.${r.ban_reason ? ` Lý do: ${r.ban_reason}` : ''}`,
    }
  }
  return { text: `Đang chặn${until}`, tone: 'danger', title: r.ban_reason ? `Lý do: ${r.ban_reason}` : 'Đang bị chặn' }
}

/**
 * Toasts the outcome of a ban-many / unban-many: "Đã chặn 12 IP; 1 IP không
 * chặn được". Returns the refusals.
 */
export function bulkToast(kind: 'ban' | 'unban', r: FirewallBulkResp, hours = 0): FirewallBulkResp['results'] {
  const verb = kind === 'ban' ? 'chặn' : 'gỡ chặn'
  const failed = r.results.filter((x) => !x.ok)
  const one = r.results.length === 1 ? r.results[0] : null
  if (r.done === 0) {
    toast.error(one ? `Không ${verb} được ${one.ip}: ${one.error || 'lỗi không rõ'}` : `Không ${verb} được IP nào`)
  } else if (failed.length) {
    toast.info(`Đã ${verb} ${r.done} IP; ${failed.length} IP không ${verb} được`)
  } else {
    const what = one ? one.ip : `${r.done} IP`
    const span = BAN_PRESETS.find((p) => p.hours === hours)?.label ?? duration(hours * 3600)
    toast.success(kind === 'ban' && hours ? `Đã chặn ${what} trong ${span}` : `Đã ${verb} ${what}`)
  }
  return failed
}
