// Names the server turns into system names: a project "blog" runs as the
// user app-blog (unit vpanel-app-blog), a website "shop" gets nginx and log
// files called shop. Only a-z, 0-9 and "-" are allowed there, so what is
// typed is brought into that form as it is typed: "Blog Cá Nhân" → "blog-ca-nhan".

export interface SlugOptions {
  /** longest result */
  max: number
  /**
   * the name is finished (blur, submit): no "-" at the end. While typing a
   * trailing "-" stays, or "my-app" could not be typed.
   */
  final?: boolean
}

/** Lowercase, drop Vietnamese (and other) accents, anything else becomes one "-". */
export function slugify(raw: string, { max, final = false }: SlugOptions): string {
  let s = raw
    .normalize('NFD')
    .replace(/[̀-ͯ]/g, '') // combining accents
    .replace(/[đĐ]/g, 'd')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+/, '')
    .slice(0, max)
  if (final) s = s.replace(/-+$/, '')
  return s
}

/** The server's rule for a project name (Go and Python): app-<name> is a Linux user. */
export const PROJECT_NAME_MAX = 28

export function projectNameError(name: string): string {
  if (!name) return 'Nhập tên project.'
  if (name.length < 3 || name.length > PROJECT_NAME_MAX) return `Tên phải dài từ 3 đến ${PROJECT_NAME_MAX} ký tự.`
  if (!/^[a-z]/.test(name)) return 'Tên phải bắt đầu bằng một chữ cái thường (a–z).'
  if (/[^a-z0-9-]/.test(name)) return 'Tên chỉ gồm chữ thường (a–z), chữ số và dấu gạch ngang.'
  if (name.endsWith('-')) return 'Tên không được kết thúc bằng dấu gạch ngang.'
  if (name.includes('--')) return 'Không dùng hai dấu gạch ngang liền nhau.'
  return ''
}
