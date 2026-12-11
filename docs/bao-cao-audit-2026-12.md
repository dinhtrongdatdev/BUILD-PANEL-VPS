# Báo cáo audit VPanel — 11/12/2026

Phạm vi: `internal/` (web, rpc, core, files, execx, tasks, tuner, store, jobs, update), `web/src`, `deploy/install.sh`, unit systemd do `vpanel setup` sinh (`internal/setup/templates.go`). Mốc mã: commit `87a31f6`.
Chỉ đọc mã, chưa sửa gì. Chưa chạy thử trên VPS thật.

Cách đọc mức độ:

- **Cao**: có đường dẫn tới root, hoặc cả hệ thống ngừng chạy.
- **Trung bình**: lộ dữ liệu, hoặc VPS yếu bị sập/ì vì một thao tác bình thường.
- **Thấp**: phòng thủ thêm, hoặc chi phí nhỏ.

Mô hình kẻ tấn công dùng ở dưới: core tự cho rằng "lỗi ở tầng web không tự mình chạm tới root được". Vậy kẻ có **phiên đăng nhập thường** (ví dụ chiếm được tiến trình `vpanel-web` và đọc được cookie của admin) nhưng **không có mã 2FA** không được phép lên root. Kẻ điều khiển được **một project** (app web bị hack, chạy bằng user riêng của project) cũng không được phép lên root.

---

## Tóm tắt

| # | Mức | Vấn đề | Chỗ |
|---|-----|--------|-----|
| H1 | Cao | Bản cập nhật tự động không có chữ ký, chỉ có SHA256SUMS tải từ cùng chỗ | `internal/update`, `core/update.go`, `install.sh` |
| H2 | Cao | Tác vụ shell chạy bằng root trong `/www/wwwroot`, mà file ở đó do user project và phiên thường sửa được | `core/tasks.go` |
| M1 | Trung bình | Tác vụ gọi URL là SSRF từ tiến trình root, chỉ cần phiên thường | `core/tasks.go` `execURL` |
| M2 | Trung bình | Log của tác vụ shell ghi ra đĩa không giới hạn; unit tác vụ không giới hạn RAM | `core/tasks.go` `execShell` |
| M3 | Trung bình | Core/web không có `StartLimitIntervalSec=0`; goroutine nền không `recover` | `setup/templates.go`, `core/core.go` |
| M4 | Trung bình | MariaDB ở RAM ≤ 1 GB còn để mặc định nhiều bộ đệm lớn | `mariadb/config.go`, `tuner` |
| M5 | Trung bình | Swap chỉ tạo khi còn ≥ 6 GB đĩa trống; VPS 512 MB đĩa nhỏ thì không có swap | `tuner.go` |
| M6 | Trung bình | Khi bị quét rải nhiều IP: web gửi tối đa 5000 RPC mỗi lượt, mỗi RPC một INSERT riêng, 10 giây một lượt | `web/ratelimit.go`, `core/guard.go` |
| L1 | Thấp | `firewall/unban-many` chỉ cần phiên thường, còn `unban` cần 2FA | `core/core.go` |
| L2 | Thấp | Jobs giữ tới 50 job × 5000 dòng log trong RAM | `jobs/jobs.go` |
| L3 | Thấp | Theo dõi tác vụ shell bằng `systemctl show` 2 giây một lần, suốt tới 24 giờ | `core/tasks.go` `waitShell` |
| L4 | Thấp | Cập nhật đọc nguyên binary vào RAM | `core/update.go` |
| L5 | Thấp | nginx của Ubuntu không có `Restart=`; panel chỉ báo lỗi, không tự khởi động lại | `nginx`, `core/health.go` |
| L6 | Thấp | nginx đi theo symlink trong thư mục website tĩnh | `nginx/render.go` |
| L7 | Thấp | SQLite: không có `journal_size_limit`, `PRAGMA optimize`; lệnh dọn `security_events` theo `ts` phải quét cả bảng | `store/store.go`, `core.go prune` |
| L8 | Thấp | `task_runs` có thể chiếm tới ~640 MB trong DB | `core/tasks.go` |
| L9 | Thấp | Các thao tác file nặng chạy đồng bộ, không có ctx, không giới hạn số lượt chạy cùng lúc | `files`, `core/filesvc.go` |
| L10 | Thấp | Vặt: installer không dọn tmp khi lỗi; RPC chép body thừa một lần | `install.sh`, `rpc/server.go` |

---

## CAO

### H1. Bản cập nhật không có chữ ký

**Hiện trạng.** `runUpdate` tải `SHA256SUMS` và binary từ cùng một release GitHub rồi so hash (`core/update.go:203-211`). `install.sh` làm y hệt. Hash chỉ phát hiện file bị hỏng khi tải, không chứng minh được ai phát hành file.

**Cách khai thác.** Kẻ chiếm được tài khoản GitHub, một token có quyền release hoặc CI, chỉ cần đăng một tag mới kèm binary độc và SHA256SUMS khớp. Mọi panel bật tự động cập nhật sẽ cài nó bằng root vào giờ đã đặt, trong vòng 15 phút. Panel không bật thì bị dính khi admin bấm "Cập nhật". Người cài mới qua `curl | bash` cũng bị dính.

**Cách sửa.**
1. Ký `SHA256SUMS` bằng ed25519 (`ssh-keygen -Y sign -n vpanel-release`, hoặc minisign). Khóa bí mật để offline hoặc trong secret của CI, có bảo vệ môi trường (environment protection).
2. Nhúng khóa công khai vào binary (`internal/update`). Core tải thêm `SHA256SUMS.sig`; chữ ký sai thì từ chối cài.
3. `install.sh` kiểm chữ ký bằng `ssh-keygen -Y verify` (Ubuntu có sẵn) với khóa công khai ghi thẳng trong script.
4. Chuẩn bị đường đổi khóa: binary mang được 2 khóa công khai.

### H2. Tác vụ shell chạy bằng root, nhưng file nó chạy thì người khác sửa được

**Hiện trạng.** `execShell` chạy `bash -c <lệnh>` bằng root, với `WorkingDirectory=/www/wwwroot` (`tasks.go:707-720`). Tạo hoặc sửa *lệnh* thì phải nhập lại 2FA. Còn *nội dung các file mà lệnh gọi tới* thì:
- user của project (chủ thư mục project) sửa được;
- phiên thường (không 2FA) sửa được qua trình quản lý file (`MFilesWrite`, `MFilesUpload`, `MFilesChown` đều chỉ ở mức `LevelSession`).

**Cách khai thác.** Kiểu cron rất hay gặp: `cd /www/wwwroot/app && python manage.py cleanup`, `bash /www/wwwroot/site/backup.sh`, `php artisan schedule:run`.
1. App của project bị hack (RCE trong app, chạy bằng `vp-app`). Kẻ tấn công sửa `manage.py` hoặc `backup.sh`. Tới lượt chạy kế tiếp, mã của nó chạy bằng root. Như vậy từ user project lên được root.
2. Kẻ có phiên thường (không 2FA) dùng trình quản lý file ghi đè `backup.sh`, rồi bấm "Chạy ngay" (`MTasksRun` chỉ cần `LevelSession`). Lệnh root chạy ngay mà không cần 2FA.

**Cách sửa** (nên làm cả hai):
1. Thêm trường "Chạy bằng user" cho tác vụ shell: mặc định là user của project nếu thư mục làm việc nằm trong một project, hoặc `nobody`. Chọn root phải có 2FA và có cảnh báo rõ. Truyền bằng `systemd-run --uid= --gid=`, giống `pyrt` đang làm (`pyrt.go:481`).
2. Khi lệnh vẫn chạy bằng root: `MTasksRun` cho tác vụ shell chạy bằng root phải cần `LevelElevated`. Mặc định `WorkingDirectory=/root` thay vì `/www/wwwroot`. Giao diện cảnh báo khi lệnh nhắc tới đường dẫn trong `/www/wwwroot`.

> **Đã sửa (chưa push).**
> - **Trường `run_as`.** Tác vụ shell có trường `run_as`, chọn từ cùng danh sách user với "Đổi chủ sở hữu" của trình quản lý file: root, www-data, `app-<project>`. Chọn user khác root thì lệnh chạy bằng `--uid/--gid` của user đó, kèm `NoNewPrivileges` (không dùng được sudo hay chương trình setuid). File log vẫn do systemd mở bằng root.
> - **Mặc định.** Tác vụ mới mặc định chạy bằng user của project, không phải root. Tác vụ cũ (chưa có trường này) vẫn chạy bằng root như trước.
> - **2FA cho root.** Chạy ngay hoặc bật lại một tác vụ chạy bằng root đều cần 2FA. Tắt tác vụ thì không cần.
> - **Cảnh báo.** Giao diện báo đỏ khi chọn root, và nói rõ hơn khi lệnh gọi tới file trong `/www/wwwroot`. Nhật ký thao tác ghi rõ lệnh chạy bằng user nào.
> - **Chưa làm** đổi thư mục làm việc của root sang `/root`: tác vụ cũ hay viết `cd shop && …`, đổi sẽ làm hỏng chúng.

---

## TRUNG BÌNH

### M1. Tác vụ gọi URL là SSRF từ tiến trình root

**Hiện trạng.** Kiểu tác vụ `url` chỉ cần phiên thường. Core (root) gọi URL bất kỳ, kể cả `127.0.0.1`, `169.254.169.254`, dải mạng riêng, và đi theo tối đa 5 lần chuyển hướng. 4 KB đầu của phản hồi được lưu vào log, đọc được qua `GET /api/tasks/{id}/runs/{run}`.

**Cách khai thác.** Tạo tác vụ `GET http://169.254.169.254/metadata/v1/user-data` (DigitalOcean, không cần header), hoặc `.../latest/meta-data/iam/security-credentials/` (AWS IMDSv1). Bấm "Chạy ngay", đọc log, lấy được user-data hay khóa cloud. Cách này cũng đọc được các endpoint quản trị chỉ nghe trên loopback.

> **Đã sửa (chưa commit).** Mỗi lần chạy dùng một client riêng; `net.Dialer.Control` kiểm địa chỉ thật lúc kết nối, áp dụng cả cho chuyển hướng. Metadata, link-local, multicast và `0.0.0.0/8` luôn bị chặn. Loopback, mạng riêng và CGNAT chỉ được gọi khi tác vụ được lưu kèm 2FA: trường `allow_local` do core đặt. Đổi tên tác vụ mà không đổi URL thì giữ quyền này. Tác vụ cũ gọi địa chỉ nội bộ sẽ báo lỗi cho tới khi được lưu lại kèm 2FA.

**Cách sửa.** Cho `httpc` một `net.Dialer` có `Control`. Hàm này kiểm IP *lúc kết nối*, nên chặn được cả DNS rebinding lẫn chuyển hướng. Từ chối loopback, link-local, `169.254.0.0/16`, `fd00::/8`, dải riêng (RFC 1918, CGNAT), trừ khi tác vụ được tạo kèm 2FA và có cờ "cho phép địa chỉ nội bộ". Đặt `Transport.Proxy = nil`.

### M2. Log của tác vụ shell không giới hạn; unit tác vụ không giới hạn tài nguyên

**Hiện trạng.** Output ghi bằng `StandardOutput=append:<file>`. Chỉ khi chạy xong mới cắt còn 64 KB. Một lệnh in nhiều (`yes`, `rsync -v`, vòng lặp lỗi) chạy 24 giờ sẽ làm đầy đĩa, kéo MariaDB và SQLite của panel chết theo. Unit tác vụ cũng không có `MemoryMax`, `OOMScoreAdjust` hay `TasksMax`. Trên máy 512 MB, một tác vụ ngốn RAM khiến kernel giết project (+300) trước khi giết tác vụ (0).

> **Đã sửa (chưa commit).** Đúng như hai ý dưới đây, với `MemoryMax` bằng 3/4 RAM (tối thiểu 256 MB).

**Cách sửa.**
- Trong `waitShell`, mỗi lần kiểm thì `Stat` file log. Quá 8 MB thì giữ 64 KB cuối rồi `Truncate(0)`. Ghi bằng `O_APPEND` vẫn tiếp tục đúng sau khi truncate.
- Thêm cho unit tác vụ: `--property=OOMScoreAdjust=500`, `--property=MemoryMax=<GoApp.MemoryMaxMB của tuner>M`, `--property=TasksMax=512`, `--property=CPUWeight=20`.

### M3. Panel có thể tự chết hẳn khi rơi vào vòng crash

**Hiện trạng.** `vpanel-core` và `vpanel-web` có `Restart=always`, `RestartSec=2`, nhưng không đặt `StartLimitIntervalSec`. Mặc định của systemd là 5 lần khởi động trong 10 giây. Một lỗi khi khởi động (panic trong `migrateProjects`/`reconcileRuns`, DB khóa, đĩa đầy) lặp lại đủ nhanh thì unit vào trạng thái `failed` vĩnh viễn, và panel mất cho tới khi có người SSH vào. Unit của project đã làm đúng (`StartLimitIntervalSec=0`, `RestartSteps`), nhưng chính panel thì chưa.
Ngoài ra, các goroutine nền (`janitor`, `watchHealth`, `watchCerts`, `autoBackups`, `runTasks`, `watchUpdates`, goroutine của `reconcileRuns`) không có `recover`. Một panic do dữ liệu lạ (ví dụ journal lạ trong `sshScan`) giết cả core, kéo theo mọi job đang chạy.

> **Đã sửa phần unit (chưa commit).** Cố ý *không* thêm `recover` cho goroutine nền: các vòng như `sshScan` khóa `mon.mu` mà không dùng `defer`, nên một panic bị nuốt có thể để lại mutex đang khóa. Khi đó core vẫn sống nhưng treo, khó nhận ra hơn crash. Giờ unit không bao giờ bỏ cuộc, nên để core crash rồi systemd khởi động lại sau 2–30 giây là cách hồi phục sạch hơn. Tác vụ shell chạy trong unit riêng nên không bị cắt ngang; job trong core (cài gói, backup) thì có.

**Cách sửa.**
- Thêm vào cả hai unit: `StartLimitIntervalSec=0` (trong `[Unit]`), `RestartSteps=5`, `RestartMaxDelaySec=30`. Ubuntu 24.04 có systemd 255 nên hỗ trợ.
- Viết hàm `c.loop(name, fn)`: bọc `recover`, ghi log kèm stack, chờ 30 giây rồi chạy lại vòng. Dùng nó thay cho các `go c.xxx(ctx)` trong `core.Run`.

### M4. MariaDB ở RAM ≤ 1 GB

**Hiện trạng.** Với 512 MB, tuner cho buffer pool 64 MB, `max_connections=30`. Tốt. Nhưng vẫn để mặc định: `key_buffer_size` 128M, `aria_pagecache_buffer_size` 128M (bảng tạm nội bộ trên đĩa dùng Aria, nên RSS tăng dần theo truy vấn), `innodb_log_buffer_size` 16M, `max_allowed_packet` 64M cho mỗi kết nối.

**Cách sửa.** Khi `mem < 2000`, ghi thêm: `key_buffer_size=8M`, `aria_pagecache_buffer_size=16M`, `innodb_log_buffer_size=8M`, `table_definition_cache=400`, `max_allowed_packet=16M`, `sort_buffer_size=1M`, `join_buffer_size=1M`. Nên để thành trường của `tuner.MariaDB` để màn Cấu hình hiển thị được.

### M5. Swap trên VPS nhỏ

**Hiện trạng.** `SwapfileMB` chỉ được đặt khi `DiskFreeGB >= 6` (`tuner.go:143`). VPS rẻ 512 MB thường có đĩa 5–10 GB. Sau khi cài OS và MariaDB, đĩa trống hay dưới 6 GB, nên máy không có swap, và chỉ một lúc tăng RAM ngắn cũng gặp OOM-killer.

**Cách sửa.** RAM ≤ 1.1 GB và đĩa trống ≥ 2 GB thì tạo swap, kích thước `min(1024, đĩa trống/5)`, tối thiểu 512 MB. Nên cân nhắc thêm zram (`systemd-zram-generator`, kích thước `ram/2`, `zstd`) cho máy ≤ 1 GB; khi có zram thì để swappiness khoảng 60–100. Tối thiểu nên ghi rõ lý do "không tạo swap" trên trang Tuning.

### M6. Báo cáo dò quét làm VPS 1 vCPU ì

**Hiện trạng.** Mỗi 10 giây, `probeReporter.flush` gửi từng IP một RPC riêng, tối đa 5000 IP. Mỗi RPC chạy `INSERT` (một transaction riêng), `isBanned`, rồi `SELECT SUM(...)`. Một đợt quét rải nhiều IP (botnet, dải IPv6) tạo ~500 ghi/giây kéo dài liên tục.

**Cách sửa.** Thêm method `MGuardReportBatch`: gửi cả lô, core ghi trong một transaction. Chỉ gửi tối đa ~500 IP có `count` cao nhất mỗi lượt; phần còn lại gộp thành một con số.

---

## THẤP

**L1. Cấp quyền chưa nhất quán.** `MFirewallUnbanMany` là `LevelSession`, trong khi `MFirewallUnban` là `LevelElevated`. Phiên không 2FA vẫn gỡ chặn được bằng `unban-many`. Sửa: đổi thành `LevelElevated`.
Các method sau cũng chỉ ở mức phiên thường; xin anh/chị xác nhận đây là chủ ý: `MSitesCreate`/`MSitesUpdate`/`MSitesSSL`, `MServiceAction` (dừng nginx/mariadb), `MMariaDBBDelete`, `MFilesDelete`/`MFilesPurge`, `MFilesChown` (giao cho `root`), `MTasksRun`.

**L2. Jobs giữ log trong RAM.** `keepDone=50`, mỗi job tối đa 5000 dòng. Tệ nhất khoảng 20–25 MB, trong khi `CoreMemLimitMB` ở máy < 1 GB chỉ là 67 MB. Thêm nữa, khi cắt (`j.lines[:maxLines/2]`) chỉ số dòng bị dời, nên trình duyệt đang theo dõi bằng `after` sẽ bị lỡ dòng. Sửa: `keepDone` tính theo RAM (10 khi < 1 GB); bỏ log của job đã xong sau 1 giờ; dùng bộ đệm vòng có offset tuyệt đối.

**L3. Polling `systemctl show` 2 giây một lần cho mỗi tác vụ đang chạy.** Tác vụ chạy 24 giờ tốn ~43.000 lần fork/exec. Sửa: sau phút đầu thì giãn ra 10 giây.

**L4. Cập nhật đọc nguyên binary vào RAM** (`src.Fetch(..., update.MaxBinary)`). `io.ReadAll` tăng gấp đôi bộ đệm, nên lúc cao điểm tốn khoảng 2× kích thước (~30 MB) trong khi giới hạn là 67 MB. Sửa: ghi thẳng ra file tạm qua `io.TeeReader` vào `sha256`.

**L5. Dịch vụ chết không được khởi động lại.** `nginx.service` của Ubuntu không có `Restart=`; health monitor chỉ báo lỗi. Sửa: thêm drop-in `/etc/systemd/system/nginx.service.d/50-vpanel.conf` với `Restart=on-failure`, `RestartSec=2`, `OOMScoreAdjust=-300`, giống cách đã làm cho MariaDB. Redis (`Restart=always`) và MariaDB (`on-abort`) đã ổn.

**L6. Symlink trong website tĩnh.** nginx mặc định đi theo symlink. User của project nào ghi được vào thư mục website tĩnh thì tạo được `ln -s /etc/... x`, và www-data sẽ phục vụ ra ngoài file đọc được cho mọi người. Sửa: thêm `disable_symlinks if_not_owner;` vào server tĩnh.

**L7. SQLite.**
- Thêm `_pragma=journal_size_limit(16777216)` vào DSN để file WAL thu lại sau những lần dọn lớn.
- `janitor` chạy `PRAGMA optimize` mỗi ngày.
- `DELETE FROM security_events WHERE ts < ?` và lệnh tương tự cho `login_attempts` không có chỉ mục theo `ts`, nên mỗi 10 phút phải quét tới 200k dòng. Sửa: xóa theo `id` (`id < (SELECT MIN(id) ... WHERE ts >= ?)`), hoặc thêm chỉ mục `ts`.
- Bảng `audit` lớn mãi (vì là chuỗi hash). Hiện tốc độ tăng rất chậm, chấp nhận được; chỉ cần ghi chú.

**L8. Dung lượng `task_runs`.** Tối đa 200 tác vụ × 50 lần chạy × 64 KB ≈ 640 MB. Trên đĩa 10 GB đó là con số lớn. Sửa: đặt ngân sách tổng (ví dụ 50 MB), dọn các lần chạy cũ nhất trên toàn bảng; hoặc giữ 20 lần khi đĩa nhỏ.

**L9. Thao tác file nặng.** `Search` (200k mục), `Extract` (8 GB), `Compress`, `Copy` chạy ngay trong handler RPC, không nhận `ctx`. Trình duyệt đóng thì việc vẫn chạy, và nhiều lượt có thể chạy song song. Sửa: semaphore 1–2 lượt nặng mỗi lần; truyền `ctx` vào `walk` và vòng giải nén.

**L10. Vặt.**
- `install.sh`: thêm `trap 'rm -rf "$tmp"' EXIT`.
- `rpc.Register`: `strings.NewReader(string(body))` tạo thêm một bản sao tới 1 MB; dùng `bytes.NewReader(body)`.

---

## Những chỗ đã làm tốt (không cần sửa)

- Quản lý file đi qua `os.Root`: symlink không thoát được ra ngoài; chmod cấm setuid/setgid/sticky; giải nén bỏ qua link và file đặc biệt, có giới hạn 8 GB và 200k tệp.
- Phiên gắn với IP (/64 cho IPv6), hash token lưu trong DB, xoay token khi qua 2FA. TOTP chống dùng lại mã (`totp_last_counter`). Khóa 2FA theo tài khoản, thời gian khóa tăng dần. Đăng nhập với user không tồn tại tốn đúng bằng thời gian kiểm mật khẩu thật.
- Lối vào bí mật trả 404 giống hệt mặc định của Go. Cookie cổng gắn với IP. CSRF có hai lớp (`CrossOriginProtection` và header riêng). CSP chặt, không có `v-html`. File tải xuống có `sandbox`. Không nén phản hồi POST (chống BREACH).
- `vpanel-web` chạy sandbox đầy đủ (không capability, `ProtectSystem=strict`, lọc syscall, `MemoryMax=192M`). RPC kiểm `SO_PEERCRED` và cấp quyền ngay trong core.
- `execx`: danh sách chương trình được phép, không qua shell, môi trường cố định, có timeout, giới hạn output 1 MB.
- Bộ giới hạn tốc độ và bộ đếm dò quét có giới hạn số khóa. Các bảng tăng theo tấn công có trần cứng.
- Tải `uv` được ghim hash. pip chạy bằng user của project.

---

## Thứ tự sửa đề xuất

1. **H2 + L1** (nhỏ, khép đường lên root): thêm "Chạy bằng user" cho tác vụ shell; `TasksRun` cho tác vụ chạy bằng root cần 2FA; `unban-many` cần 2FA.
2. **M1, M2**: SSRF và giới hạn log/tài nguyên cho tác vụ.
3. **M3**: unit của panel và `recover` cho goroutine nền.
4. **M4, M5, L5**: cấu hình cho VPS yếu (MariaDB, swap/zram, drop-in nginx).
5. **H1**: ký bản phát hành. Cần anh/chị tạo khóa và cấu hình secret trên GitHub, nên làm riêng.
6. Các mục còn lại: M6, L2–L4, L6–L10.
