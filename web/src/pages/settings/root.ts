// The root account card: its status, what sshd allows for root, and the
// password rules (the same the server enforces).

import type { RootInfo } from '../../api/types'

export const PW_MIN = 12
export const PW_MAX = 128
/** from this length on, any mix of characters will do */
export const PW_LONG = 20

const CONTROL = /\p{Cc}/u

const CLASSES: { name: string; re: RegExp }[] = [
  { name: 'chữ thường', re: /\p{Ll}/u },
  { name: 'chữ hoa', re: /\p{Lu}/u },
  { name: 'chữ số', re: /\p{Nd}/u },
  { name: 'ký hiệu', re: /[^\p{L}\p{N}]/u },
]

export interface PasswordCheck {
  /** in characters (code points), as the server counts */
  length: number
  /** "" = acceptable */
  error: string
  /** what is still missing, for the strength hint; "" = nothing */
  need: string
  /** 0 not acceptable, 1 acceptable, 2 strong, 3 very strong */
  score: 0 | 1 | 2 | 3
}

export function checkRootPassword(pw: string): PasswordCheck {
  const length = [...pw].length
  const present = CLASSES.filter((c) => c.re.test(pw))
  const missing = CLASSES.filter((c) => !c.re.test(pw)).map((c) => c.name)
  const kinds = present.length

  let error = ''
  let need = ''
  if (CONTROL.test(pw)) {
    error = 'Mật khẩu không được chứa ký tự điều khiển (xuống dòng, tab…).'
    need = 'bỏ ký tự điều khiển'
  } else if (length < PW_MIN) {
    error = `Mật khẩu phải có ít nhất ${PW_MIN} ký tự.`
    need = `cần thêm ${PW_MIN - length} ký tự`
  } else if (length > PW_MAX) {
    error = `Mật khẩu dài tối đa ${PW_MAX} ký tự.`
    need = `bớt ${length - PW_MAX} ký tự`
  } else if (length < PW_LONG && kinds < 3) {
    error = `Mật khẩu dưới ${PW_LONG} ký tự cần ít nhất 3 trong 4 loại: chữ thường, chữ hoa, chữ số, ký hiệu.`
    need = `cần thêm ${3 - kinds} loại ký tự (${missing.join(', ')}) hoặc dài từ ${PW_LONG} ký tự`
  }

  let score: PasswordCheck['score'] = 0
  if (!error) {
    if (length >= PW_LONG && kinds >= 3) score = 3
    else if (length >= 16) score = 2
    else score = 1
  }
  return { length, error, need, score }
}

export type Tone = 'neutral' | 'accent' | 'ok' | 'warn' | 'danger'

export function rootStatus(s: string): { label: string; tone: Tone; hint: string } {
  switch (s) {
    case 'P':
      return { label: 'Đã đặt mật khẩu', tone: 'ok', hint: '' }
    case 'L':
      return {
        label: 'Bị khóa',
        tone: 'neutral',
        hint: 'Root không đăng nhập được bằng mật khẩu; đặt mật khẩu mới sẽ mở lại.',
      }
    case 'NP':
      return {
        label: 'Chưa có mật khẩu',
        tone: 'warn',
        hint: 'Tài khoản root đang không có mật khẩu: nên đặt một mật khẩu mạnh.',
      }
    default:
      return { label: 'Không rõ', tone: 'neutral', hint: '' }
  }
}

/** One line for the "Root đăng nhập SSH" row. */
export function sshRootSummary(i: RootInfo): string {
  switch (i.ssh_root_login) {
    case 'yes':
      return i.ssh_password_auth ? 'Được phép, kể cả bằng mật khẩu' : 'Được phép, chỉ bằng khóa SSH'
    case 'prohibit-password':
    case 'without-password':
      return 'Chỉ bằng khóa SSH'
    case 'forced-commands-only':
      return 'Chỉ chạy lệnh định sẵn, bằng khóa SSH'
    case 'no':
      return 'Không được phép'
    default:
      return 'Không rõ'
  }
}

/**
 * What this password means for SSH. `advice` (when set) is followed by
 * "PermitRootLogin prohibit-password trong /etc/ssh/sshd_config.".
 */
export function sshRootNote(i: RootInfo): { tone: 'info' | 'ok' | 'warn'; text: string; advice: string } {
  const advice = 'Nên đăng nhập bằng khóa SSH và đặt'
  switch (i.ssh_root_login) {
    case 'yes':
      return i.ssh_password_auth
        ? {
            tone: 'warn',
            text: 'SSH đang cho root đăng nhập bằng mật khẩu: ai biết mật khẩu này đều vào được máy chủ qua SSH, và các bot dò mật khẩu luôn thử tài khoản root.',
            advice,
          }
        : {
            tone: 'info',
            text: 'SSH cho root đăng nhập nhưng không nhận mật khẩu (chỉ khóa SSH): mật khẩu này không dùng được qua SSH.',
            advice: '',
          }
    case 'prohibit-password':
    case 'without-password':
    case 'forced-commands-only':
      return {
        tone: 'ok',
        text: 'SSH chỉ cho root đăng nhập bằng khóa SSH: mật khẩu này không dùng được qua SSH.',
        advice: '',
      }
    case 'no':
      return { tone: 'ok', text: 'SSH không cho root đăng nhập: mật khẩu này không dùng được qua SSH.', advice: '' }
    default:
      return i.ssh_password_auth
        ? {
            tone: 'warn',
            text: 'Không đọc được thiết lập PermitRootLogin của SSH, trong khi SSH vẫn nhận đăng nhập bằng mật khẩu: root có thể đăng nhập qua SSH bằng mật khẩu này.',
            advice: 'Hãy kiểm tra lại; nên dùng khóa SSH và đặt',
          }
        : {
            tone: 'info',
            text: 'SSH không nhận đăng nhập bằng mật khẩu: mật khẩu này không dùng được qua SSH.',
            advice: '',
          }
  }
}

/** A day stored as unix seconds at midnight UTC, as dd/mm/yyyy. */
export function utcDate(ts: number): string {
  const d = new Date(ts * 1000)
  const p2 = (n: number): string => String(n).padStart(2, '0')
  return `${p2(d.getUTCDate())}/${p2(d.getUTCMonth() + 1)}/${d.getUTCFullYear()}`
}
