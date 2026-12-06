# VPanel

Panel quản trị VPS siêu nhẹ, ưu tiên bảo mật, viết bằng Go. Một binary duy nhất, giao diện tiếng Việt.

Hệ điều hành hỗ trợ: **Ubuntu 24.04 / 26.04 LTS**.

## Trạng thái

Mốc 1 (nền tảng) đã xong: đăng nhập + 2FA bắt buộc, đường dẫn bí mật, tách hai tiến trình, nhật ký thao tác móc xích hash, tường lửa nftables mặc định chặn, tự chặn IP dò mật khẩu, bảng tổng quan realtime, tự tính cấu hình theo phần cứng, lệnh cứu hộ.

Các mốc sau: Go project + website + SSL (2), MariaDB + phpMyAdmin (3), quản lý file (4), trung tâm bảo mật (5), thống kê lịch sử + báo cáo (6).

## Kiến trúc

```
Internet ──<port panel>/<đường dẫn bí mật>──> vpanel web   user vpanel-web, không capability, seccomp
                                                  │  RPC có kiểu qua unix socket, kèm session ticket
                                                  ▼
                                              vpanel core  root, không nghe mạng
```

- `vpanel web` hứng Internet: TLS, đường dẫn bí mật, giới hạn tốc độ, phục vụ giao diện. Không giữ bí mật nào, không đọc được database.
- `vpanel core` giữ database, tự kiểm tra mật khẩu và mã 2FA rồi mới phát session ticket. **Mọi lệnh đặc quyền đều bị kiểm tra ticket tại đây**, nên lỗi ở tầng web không tự chạm được quyền root.

## Build (trên Windows)

Cần Go ≥ 1.25 và Node.

```powershell
pwsh scripts\build.ps1 -Version 0.1.0
```

Kết quả: `dist\vpanel-0.1.0-linux.tar.gz` (binary amd64 + arm64, `install.sh`, `SHA256SUMS`).

## Cài lên VPS

```bash
scp dist/vpanel-0.1.0-linux.tar.gz root@<IP-VPS>:/root/
ssh root@<IP-VPS>
mkdir vpanel && tar -xzf vpanel-0.1.0-linux.tar.gz -C vpanel && bash vpanel/install.sh
```

Installer in ra địa chỉ panel, tài khoản và mật khẩu (**chỉ hiện một lần**), rồi tự chạy `vpanel doctor` để kiểm tra bản cài. Lần đăng nhập đầu sẽ bắt thiết lập 2FA.

Tùy chọn: `--port N`, `--entrance S`, `--user S`, `--no-firewall`, `--no-tune`.

Tường lửa sau khi cài chỉ mở: 80, 443, port SSH đang dùng, port panel.

## Lệnh cứu hộ (chạy bằng root trên VPS)

| Lệnh | Tác dụng |
|---|---|
| `vpanel doctor` | Tự kiểm tra: dịch vụ, tách quyền, quyền file, tường lửa, HTTPS, nhật ký |
| `vpanel info` | Xem địa chỉ panel, tài khoản, vân tay chứng chỉ |
| `vpanel reset-password` | Sinh mật khẩu mới, hủy mọi phiên |
| `vpanel reset-2fa` | Xóa 2FA để thiết lập lại |
| `vpanel set-port <port>` / `set-entrance [path]` | Đổi port / đường dẫn bí mật |
| `vpanel unban <ip>` | Gỡ chặn một IP |
| `vpanel firewall apply --confirm 60` | Nạp lại tường lửa, tự khôi phục sau 60 giây nếu không `vpanel firewall confirm` |
| `vpanel firewall disable` | Tắt hẳn tường lửa (khi tự khóa mình) |

## Phát triển

```powershell
go run ./cmd/vpanel dev        # cả hai tầng, HTTP tại http://127.0.0.1:8787/devdevdev, dữ liệu trong .devdata
cd web; npm run dev            # giao diện có hot reload, proxy /api về 8787
go test ./...
```

Trên máy không phải Linux, số liệu hệ thống là dữ liệu giả lập để làm giao diện.

Test cài đặt thật trong container Ubuntu (cần Docker): `bash test/integration/run.sh`.
