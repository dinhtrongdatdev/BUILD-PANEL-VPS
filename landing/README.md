# Trang giới thiệu VPanel

Một trang HTML tĩnh (`public/index.html`), chạy trên Cloudflare Workers dạng static assets, không có mã phía máy chủ.

## Đẩy lên Cloudflare

Cần Node.js. Chạy trong thư mục `landing`:

1. Đăng nhập Cloudflare, chỉ lần đầu:

   ```powershell
   npx wrangler login
   ```

2. Đẩy lên:

   ```powershell
   npm run deploy
   ```

Trang chạy ở `vpanel.unro.net`. Lệnh deploy tự gắn tên miền này cho Worker và tự tạo bản ghi DNS, với điều kiện tài khoản Cloudflare đang đăng nhập quản lý `unro.net` và `vpanel` chưa có bản ghi DNS nào khác.

Đổi sang tên miền khác (canonical, ảnh chia sẻ, sitemap và Worker đổi cùng lúc), rồi đẩy lên lại:

```powershell
npm run ten-mien -- tenmien-cua-ban.vn
```

## Chạy trên VPS của bạn thay cho Workers

Tạo website tĩnh trong VPanel rồi chép mọi thứ trong `public` vào thư mục của nó. Hai file chỉ dành cho Cloudflare là `_headers` và `wrangler.jsonc` thì bỏ qua. Đừng để file `.zip` lại trong thư mục website.

## Sau khi lên mạng

- Thêm trang vào [Google Search Console](https://search.google.com/search-console) và gửi `sitemap.xml`.
- Kiểm tra dữ liệu có cấu trúc bằng [Rich Results Test](https://search.google.com/test/rich-results).

## Ảnh

Ảnh chụp trong `public/img` lấy từ giao diện thật của panel với dữ liệu mẫu. Hình minh họa là SVG nằm ngay trong `index.html`. Đổi ảnh thì nên đổi cả tên file, vì trình duyệt giữ ảnh 7 ngày.
