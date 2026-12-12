// What the "Ứng dụng" pages know about each service beyond what the API
// says: a one-line description, the install promises, what uninstalling
// without keeping the data destroys. A service the panel learns to install
// later still shows up (from /api/services) with the generic fallback.

import type { RouteLocationRaw } from 'vue-router'
import type { Job, ServiceConfig, ServiceConfigSetReq, ServiceInfo } from '../../api/types'
import type { IconName } from '../../components/ui/icons'
import type { Tone } from '../database/shared'

/** What to do with an app once it is installed, offered at the end of the install dialog. */
export interface AppNext {
  text: string
  /** the button */
  label: string
  to: RouteLocationRaw
}

export interface AppInfo {
  description: string
  icon: IconName
  /** what installing does, shown on the install card */
  points: string[]
  next?: AppNext
  /** what is lost when uninstalling without "Giữ lại dữ liệu" */
  dataLoss: string
  /** set when uninstalling never deletes anything: what stays, instead of the "Giữ lại dữ liệu" choice */
  keeps?: string
}

/** Where a configuration comes from other than a service's own endpoints (PHP: one per version). */
export interface ConfigSource {
  title: string
  load: () => Promise<ServiceConfig>
  save: (req: ServiceConfigSetReq) => Promise<ServiceConfig>
}

const APPS: Record<string, AppInfo> = {
  mariadb: {
    description: 'Cơ sở dữ liệu SQL',
    icon: 'database',
    points: [
      'Cài bản MariaDB LTS bạn chọn bên dưới, từ kho chính thức của MariaDB.',
      'Chỉ nghe trên 127.0.0.1: ứng dụng trên VPS kết nối được, bên ngoài thì không.',
      'Tài khoản root chỉ đăng nhập được bằng user root của máy chủ, không dùng mật khẩu.',
      'Xoá user ẩn danh và database test có sẵn.',
      'Tự tối ưu bộ nhớ và số kết nối theo RAM, CPU của VPS này.',
    ],
    next: {
      text: 'Tạo database kèm user riêng cho từng ứng dụng, rồi dùng thông tin kết nối panel đưa ra.',
      label: 'Tạo database',
      to: { name: 'database' },
    },
    dataLoss: 'xóa toàn bộ database; trước đó panel sao lưu từng database, bản sao lưu được giữ lại',
  },
  redis: {
    description: 'Bộ nhớ đệm / hàng đợi trong RAM',
    icon: 'memory',
    points: [
      'Cài bản Redis ổn định mới nhất từ kho chính thức packages.redis.io (có kiểm tra khoá ký).',
      'Chỉ nghe trên 127.0.0.1: ứng dụng trên VPS kết nối được, bên ngoài thì không.',
      'Bật mật khẩu ngay từ đầu (panel tự sinh).',
      'Đặt giới hạn bộ nhớ vừa với RAM của VPS.',
      'Tự động cài các bản cập nhật bảo mật.',
    ],
    next: {
      text: 'Xem địa chỉ kết nối và mật khẩu để khai báo cho ứng dụng của bạn.',
      label: 'Xem kết nối',
      to: { name: 'app-detail', params: { name: 'redis' } },
    },
    dataLoss: 'xóa toàn bộ dữ liệu Redis',
  },
  nginx: {
    description: 'Máy chủ web cho website và tên miền',
    icon: 'globe',
    points: [
      'Cài nginx từ kho Ubuntu (bản vá bảo mật tự động).',
      'Cấu hình theo CPU/RAM của VPS.',
      'Chặn truy cập bằng tên miền lạ / IP trực tiếp.',
      'Mở sẵn port 80/443 trên tường lửa.',
    ],
    next: {
      text: 'Thêm website đầu tiên: trỏ tên miền về VPS, chọn nơi nhận truy cập rồi bật HTTPS miễn phí.',
      label: 'Thêm website',
      to: { name: 'websites' },
    },
    dataLoss: 'gỡ nginx',
    keeps:
      'Các website và chứng chỉ SSL vẫn được panel giữ lại: cài lại nginx là chúng hoạt động trở lại. Trong lúc chưa cài lại, mọi website đều không truy cập được.',
  },
  php: {
    description: 'Chạy website PHP, nhiều phiên bản song song (7.4 → mới nhất)',
    icon: 'code',
    points: [
      'Cài từng phiên bản PHP từ packages.sury.org (kho PHP của người bảo trì PHP cho Debian, có kiểm tra khoá ký).',
      'Mỗi website PHP chạy php-fpm riêng bằng user riêng, giới hạn RAM theo VPS, không đọc được file của website khác.',
      'Tối ưu sẵn: OPcache, realpath cache, số tiến trình theo RAM; cache trang tuỳ chọn cho từng website.',
      'Bật/tắt extension (mysqli, gd, imagick, intl, redis…) cho từng phiên bản.',
    ],
    next: {
      text: 'Tạo website loại PHP và chọn phiên bản vừa cài.',
      label: 'Thêm website',
      to: { name: 'websites' },
    },
    dataLoss: 'gỡ phiên bản PHP',
    keeps: 'Gỡ theo từng phiên bản trong trang PHP; phiên bản đang có website dùng thì không gỡ được.',
  },
}

export function appInfo(name: string): AppInfo {
  return (
    APPS[name] ?? {
      description: '',
      icon: 'box',
      points: [],
      dataLoss: 'xóa toàn bộ dữ liệu của ứng dụng',
    }
  )
}

export const appTitle = (s: ServiceInfo): string => s.title || s.name

const STATES: Record<string, { label: string; tone: Tone }> = {
  active: { label: 'Đang chạy', tone: 'ok' },
  activating: { label: 'Đang khởi động', tone: 'accent' },
  reloading: { label: 'Đang tải lại', tone: 'accent' },
  deactivating: { label: 'Đang dừng', tone: 'accent' },
  inactive: { label: 'Đã dừng', tone: 'neutral' },
  failed: { label: 'Lỗi', tone: 'danger' },
  absent: { label: 'Chưa cài', tone: 'neutral' },
}

export function serviceState(s: ServiceInfo): { label: string; tone: Tone } {
  if (!s.installed) return STATES.absent
  return STATES[s.state] ?? { label: s.state || 'Không rõ', tone: 'neutral' }
}

/** Start/Stop/Restart treat these as "running". */
export const isServiceUp = (state: string): boolean =>
  state === 'active' || state === 'activating' || state === 'reloading'

/** "11.8 (11.8.3)", or whichever of the two is known. */
export function versionText(s: ServiceInfo): string {
  if (s.series && s.version && s.version !== s.series) return `${s.series} (${s.version})`
  return s.series || s.version || ''
}

/** What the logs endpoint's sources are called on screen. */
export const LOG_SOURCE_LABELS: Record<string, string> = {
  journal: 'Dịch vụ (systemd)',
  slow: 'Truy vấn chậm',
  file: 'File log',
  error: 'Lỗi nginx (error.log)',
}

/** Verb for a job on an app card ("Đang cài đặt", …). */
export function jobVerb(job: Job): string {
  switch (job.kind) {
    case 'install':
      return 'Đang cài đặt'
    case 'upgrade':
      return 'Đang nâng cấp'
    case 'uninstall':
      return 'Đang gỡ cài đặt'
    case 'ssl':
      return 'Đang xin chứng chỉ'
    default:
      return 'Đang chạy tác vụ'
  }
}
