// Đặt tên miền thật cho trang (canonical, Open Graph, sitemap, robots) và
// cho Worker (wrangler.jsonc).
//   node ten-mien.mjs vpanel.vn      đổi tên miền
//   node ten-mien.mjs --kiem-tra     báo lỗi nếu còn tên miền mẫu
import { readFileSync, writeFileSync } from 'node:fs'

const MAU = 'vpanel.example.com'
const files = ['index.html', 'robots.txt', 'sitemap.xml'].map((f) => new URL('./public/' + f, import.meta.url))
const now = readFileSync(files[0], 'utf8').match(/rel="canonical" href="https:\/\/([^/"]+)\//)?.[1]
const arg = (process.argv[2] ?? '').trim().toLowerCase()

if (!now) fail('Không thấy thẻ canonical trong public/index.html.')
if (arg === '--kiem-tra') {
  if (now === MAU) fail('Trang còn dùng tên miền mẫu, Google sẽ hiểu sai địa chỉ. Chạy trước: npm run ten-mien -- tenmien-cua-ban.vn')
  console.log('Tên miền: ' + now)
} else {
  const next = arg.replace(/^https?:\/\//, '').replace(/\/.*$/, '')
  if (!/^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$/.test(next)) fail('Cách dùng: npm run ten-mien -- tenmien-cua-ban.vn')
  const day = new Date().toLocaleDateString('sv')
  for (const f of files) {
    const text = readFileSync(f, 'utf8').replaceAll('https://' + now, 'https://' + next)
    writeFileSync(f, text.replace(/<lastmod>[^<]*/, '<lastmod>' + day))
  }
  const conf = new URL('./wrangler.jsonc', import.meta.url)
  writeFileSync(conf, readFileSync(conf, 'utf8').replace(`"pattern": "${now}"`, `"pattern": "${next}"`))
  console.log('Đã đổi ' + now + ' thành ' + next)
}

function fail(message) {
  console.error(message)
  process.exit(1)
}
