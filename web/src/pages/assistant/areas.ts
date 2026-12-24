// The five parts of the VPS the assistant looks at, and how each is doing by
// the panel's own checks (no question to the AI is needed for that).

import type { AIFinding, HealthCheck } from '../../api/types'
import type { IconName } from '../../components/ui/icons'

export type AreaId = AIFinding['area']

export interface Area {
  id: AreaId
  label: string
  icon: IconName
  /** what is asked when the tile is pressed */
  ask: string
}

export const AREAS: Area[] = [
  { id: 'site', label: 'Website', icon: 'globe', ask: 'Rà soát mọi website: website nào đang lỗi, chậm hoặc có lưu lượng bất thường?' },
  { id: 'project', label: 'Project', icon: 'box', ask: 'Rà soát mọi project: project nào đang dừng, hay khởi động lại hoặc dùng nhiều CPU, RAM?' },
  { id: 'database', label: 'Cơ sở dữ liệu', icon: 'database', ask: 'Rà soát MariaDB và Redis: truy vấn nào nặng nhất, bộ nhớ và sao lưu có ổn không?' },
  { id: 'security', label: 'Bảo mật', icon: 'shield', ask: 'Rà soát bảo mật: có IP nào đang tấn công hoặc dò mật khẩu không, cần chặn gì?' },
  { id: 'server', label: 'Máy chủ', icon: 'server', ask: 'Rà soát máy chủ: CPU, RAM, đĩa và các dịch vụ có gì bất thường không?' },
]

export const whereOf = (f: AIFinding): string => {
  const a = AREAS.find((x) => x.id === f.area)?.label ?? 'Máy chủ'
  return f.name ? `${a} ${f.label || f.name}` : a
}

export function areaOf(c: HealthCheck): AreaId {
  if (c.group === 'mariadb' || c.group === 'redis') return 'database'
  if (c.group === 'security' || c.link.startsWith('/health/suspects')) return 'security'
  if (c.link.startsWith('/projects/')) return 'project'
  if (c.group === 'web' || c.link.startsWith('/websites/')) return 'site'
  return 'server'
}

export const PROVIDERS = [
  { id: 'openrouter', label: 'OpenRouter', note: 'Một khóa dùng được nhiều hãng. Báo đúng chi phí.', keys: 'https://openrouter.ai/keys', host: 'openrouter.ai/keys' },
  { id: 'openai', label: 'OpenAI', note: 'Các model GPT.', keys: 'https://platform.openai.com/api-keys', host: 'platform.openai.com' },
  { id: 'gemini', label: 'Google Gemini', note: 'Các model Gemini.', keys: 'https://aistudio.google.com/apikey', host: 'aistudio.google.com' },
  { id: 'other', label: 'Loại khác', note: 'Mọi API theo chuẩn OpenAI, kể cả chạy ngay trên VPS.', keys: '', host: '' },
] as const
