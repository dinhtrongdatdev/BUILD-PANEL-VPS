// Helpers of the "Cập nhật VPanel" card of the settings page.

/** A build reports "0.5.0", a release is tagged "v0.5.0": compare without the "v". */
export const bareVersion = (v: string): string => v.trim().replace(/^v(?=\d)/, '')

/** Shown the way releases are tagged: "0.5.0" -> "v0.5.0" (a name like "dev" stays as it is). */
export const versionLabel = (v: string): string => {
  const b = bareVersion(v)
  return /^\d/.test(b) ? `v${b}` : b || '–'
}

/** 4 -> "04:00" */
export const hourLabel = (h: number): string => `${String(h).padStart(2, '0')}:00`

/** Installs VPanel, or updates it in place, run on the VPS as root. */
export const INSTALL_COMMAND =
  'curl -fsSL https://raw.githubusercontent.com/dinhtrongdatdev/BUILD-PANEL-VPS/main/deploy/install.sh | sudo bash'

/** Where update-finish writes its log on the VPS. */
export const UPDATE_LOG = '/var/lib/vpanel/update/update.log'

/** Only an https address becomes a link. */
export const safeUrl = (url: string): string => (/^https:\/\/\S+$/i.test(url) ? url : '')
