import type { CloudflareProblem } from '../../api/types'

/** Why a domain is not ready for "Chỉ nhận từ Cloudflare". */
export function problemReason(p: CloudflareProblem): string {
  return p.addresses.length ? `đang trỏ thẳng tới ${p.addresses.join(', ')}` : 'chưa có bản ghi DNS'
}

export const CLOUDFLARE_FIX = 'Vào Cloudflare → DNS, bật đám mây màu cam (Proxied) cho tên miền, đợi vài phút rồi bấm Bật lại.'
