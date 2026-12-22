import type { Site, SiteKind } from '../../api/types'

// Ready-made snippets for "Cấu hình nginx", inserted into the editor for the
// administrator to read and adjust before saving. Each says in a comment what
// it does. `where`: inside the server blocks, or inside "location /".

export interface NginxPreset {
  id: string
  label: string
  where: 'server' | 'location'
  /** offered for these kinds of site only (all when absent) */
  kinds?: SiteKind[]
  /** offered only when this says so */
  when?: (site: Site) => boolean
  text: (site: Site) => string
}

const ASSETS = 'css|js|mjs|map|png|jpe?g|gif|webp|avif|svg|ico|woff2?|ttf|otf|mp4|webm'

/** scheme://host[:port] of the site's upstream: a regex location may not proxy to a path. */
function origin(site: Site): string {
  try {
    const u = new URL(site.target)
    return `${u.protocol}//${u.host}`
  } catch {
    return site.target
  }
}

function wwwPair(site: Site): { www: string; bare: string } | null {
  for (const d of site.domains) {
    if (d.startsWith('www.') && site.domains.includes(d.slice(4))) return { www: d, bare: d.slice(4) }
  }
  return null
}

export const NGINX_PRESETS: NginxPreset[] = [
  {
    id: 'spa',
    label: 'Ứng dụng một trang (Vue, React…): đường dẫn lạ trả về index.html',
    where: 'server',
    kinds: ['static'],
    text: () => `# Ứng dụng một trang: đường dẫn không có file thì trả về index.html
error_page 404 =200 /index.html;`,
  },
  {
    id: 'cache-static',
    label: 'Cache file tĩnh (ảnh, CSS, JS, font) 30 ngày',
    where: 'server',
    text: (site) =>
      site.kind === 'static'
        ? `# Trình duyệt giữ file tĩnh 30 ngày
location ~* \\.(?:${ASSETS})$ {
	expires 30d;
	access_log off;
	try_files $uri =404;
}`
        : `# Trình duyệt giữ file tĩnh 30 ngày (vẫn lấy từ app)
location ~* \\.(?:${ASSETS})$ {
	proxy_pass ${origin(site)};
	proxy_set_header Host $host;
	expires 30d;
	access_log off;
}`,
  },
  {
    id: 'static-dir',
    label: 'Thư mục static riêng (Django, Flask…): nginx phục vụ thẳng, không qua app',
    where: 'server',
    kinds: ['proxy', 'project'],
    text: (site) => `# Sửa đường dẫn cho đúng thư mục static của bạn (giữ dấu / ở cuối)
location /static/ {
	alias /www/wwwroot/${site.project || site.name}/static/;
	expires 7d;
	access_log off;
}`,
  },
  {
    id: 'security-headers',
    label: 'Header bảo mật (chống nhúng iframe, đoán kiểu file…)',
    where: 'server',
    text: () => `# Header bảo mật. Lưu ý: location nào tự có add_header thì không nhận các dòng này.
add_header X-Content-Type-Options "nosniff" always;
add_header X-Frame-Options "SAMEORIGIN" always;
add_header Referrer-Policy "strict-origin-when-cross-origin" always;
add_header Permissions-Policy "camera=(), microphone=(), geolocation=()" always;`,
  },
  {
    id: 'block-files',
    label: 'Chặn file nhạy cảm (.env, .git, file backup, .sql)',
    where: 'server',
    // the panel refuses hidden files itself, unless the site lets them through
    text: (site) =>
      (site.allow_hidden
        ? '# Không bao giờ trả về file ẩn và file backup/dữ liệu\nlocation ~ /\\.(?!well-known/) {\n\tdeny all;\n}\n'
        : '# Không bao giờ trả về file backup/dữ liệu\n') +
      'location ~* \\.(?:sql|bak|old|orig|swp|env|ini|log|sh)$ {\n\tdeny all;\n}',
  },
  {
    id: 'block-scanners',
    label: 'Chặn công cụ quét lỗ hổng (sqlmap, nikto, wpscan…)',
    where: 'server',
    text: () => `# Trả 403 cho các công cụ quét lỗ hổng phổ biến
if ($http_user_agent ~* "(sqlmap|nikto|nmap|masscan|zgrab|nuclei|wpscan|dirbuster|gobuster|ffuf)") {
	return 403;
}`,
  },
  {
    id: 'methods',
    label: 'Chỉ cho phép GET, POST, HEAD, OPTIONS',
    where: 'server',
    text: () => `# Từ chối các phương thức khác (PUT, DELETE, TRACE…)
if ($request_method !~ ^(GET|POST|HEAD|OPTIONS)$) {
	return 405;
}`,
  },
  {
    id: 'www',
    label: 'Chuyển www về tên miền chính',
    where: 'server',
    when: (site) => wwwPair(site) !== null,
    text: (site) => {
      const p = wwwPair(site)!
      return `# ${p.www} → ${p.bare}
if ($host = ${p.www}) {
	return 301 $scheme://${p.bare}$request_uri;
}`
    },
  },
  {
    id: 'hide-headers',
    label: 'Ẩn header lộ công nghệ của app (X-Powered-By, Server)',
    where: 'location',
    kinds: ['proxy', 'project'],
    text: () => `proxy_hide_header X-Powered-By;
proxy_hide_header Server;`,
  },
  {
    id: 'no-store',
    label: 'Không cho trình duyệt lưu cache trang',
    where: 'location',
    text: () => `add_header Cache-Control "no-store" always;`,
  },
  {
    id: 'cors',
    label: 'Cho phép gọi API từ một tên miền khác (CORS)',
    where: 'location',
    kinds: ['proxy', 'project'],
    text: () => `# Thay bằng tên miền được phép gọi
add_header Access-Control-Allow-Origin "https://app.example.com" always;
add_header Access-Control-Allow-Credentials "true" always;
add_header Vary "Origin" always;`,
  },
  {
    id: 'autoindex',
    label: 'Hiện danh sách file khi thư mục không có index.html',
    where: 'location',
    kinds: ['static'],
    text: () => `autoindex on;
autoindex_exact_size off;
autoindex_localtime on;`,
  },
]

export function presetsFor(site: Site, where: NginxPreset['where']): NginxPreset[] {
  return NGINX_PRESETS.filter(
    (p) => p.where === where && (!p.kinds || p.kinds.includes(site.kind as SiteKind)) && (!p.when || p.when(site)),
  )
}
