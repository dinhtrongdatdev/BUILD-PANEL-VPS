# Trang giới thiệu VPanel

Một trang HTML tĩnh (`public/index.html`), chạy trên Cloudflare Workers dạng static assets, không có mã phía máy chủ.

## Đẩy lên Cloudflare

Cần Node.js. Chạy trong thư mục `landing`:

1. Đặt tên miền thật cho SEO (canonical, ảnh chia sẻ, sitemap):

   ```powershell
   npm run ten-mien -- tenmien-cua-ban.vn
   ```

2. Đăng nhập Cloudflare, chỉ lần đầu:

   ```powershell
   npx wrangler login
   ```

3. Đẩy lên:

   ```powershell
   npm run deploy
   ```

4. Gắn tên miền: Cloudflare Dashboard → Workers & Pages → `vpanel-landing` → Settings → Domains & Routes → Add → Custom domain.

Chưa có tên miền riêng thì đặt bằng địa chỉ `vpanel-landing.<tài khoản>.workers.dev`.

## Sau khi lên mạng

- Thêm trang vào [Google Search Console](https://search.google.com/search-console) và gửi `sitemap.xml`.
- Kiểm tra dữ liệu có cấu trúc bằng [Rich Results Test](https://search.google.com/test/rich-results).

## Ảnh

Ảnh chụp trong `public/img` lấy từ giao diện thật của panel với dữ liệu mẫu. Hình minh họa là SVG nằm ngay trong `index.html`. Đổi ảnh thì nên đổi cả tên file, vì trình duyệt giữ ảnh 7 ngày.
