import { computed } from 'vue'
import { healthCounts } from '../../composables/useHealth'

/** "Sự cố": what is wrong now, every check, what was wrong before */
export const incidentTabs = computed(() => [
  { name: 'health', label: 'Đang xảy ra', count: healthCounts.value.problems },
  { name: 'health-checks', label: 'Tất cả kiểm tra' },
  { name: 'health-incidents', label: 'Nhật ký sự cố' },
])

/** "Lưu lượng": the websites, who sends too much, who guesses passwords */
export const trafficTabs = [
  { name: 'health-traffic', label: 'Lưu lượng website' },
  { name: 'health-suspects', label: 'IP nghi tấn công' },
  { name: 'health-attacks', label: 'Dò mật khẩu 24 giờ' },
]
