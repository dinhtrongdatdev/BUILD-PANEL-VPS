<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/logo/vpanel-logo-dark.svg">
    <img src="docs/logo/vpanel-logo-light.svg" alt="VPanel" height="48">
  </picture>
</h1>

Panel quản trị VPS siêu nhẹ, ưu tiên bảo mật, viết bằng Go. Một binary duy nhất, giao diện tiếng Việt.

**Website:** [vpanel.unro.net](https://vpanel.unro.net/) (giới thiệu, ảnh chụp, cách cài)

[![Trang Tổng quan của VPanel](landing/public/img/tong-quan-1440.webp)](https://vpanel.unro.net/)

Hệ điều hành hỗ trợ: **Ubuntu 24.04 / 26.04 LTS** (amd64, arm64). Hệ điều hành khác chưa được kiểm thử.

> **Giới thiệu: [unro.net](https://unro.net/)**, API các model AI không kiểm duyệt với giá rẻ.

## Trạng thái

Đã có:

- **Nền tảng**: đăng nhập + 2FA bắt buộc, đường dẫn bí mật, tách hai tiến trình, nhật ký thao tác móc xích hash, tường lửa nftables mặc định chặn, tự chặn IP dò mật khẩu, bảng tổng quan realtime, tự tính cấu hình theo phần cứng, lệnh cứu hộ.
- **Quản lý file** (kiểu aaPanel) trong `/www/wwwroot`: tải lên/xuống, sửa file online, tạo, đổi tên, chép, di chuyển, nén/giải nén `.zip` `.tar.gz`, phân quyền, đổi chủ sở hữu, tìm kiếm, thùng rác 30 ngày, xem ảnh (PNG, JPG, GIF, WebP, AVIF, BMP, ICO, SVG). Icon theo loại tệp, framework và thư mục lấy từ [Material Icon Theme](https://github.com/material-extensions/vscode-material-icon-theme) (MIT). Không thể thoát ra ngoài `/www/wwwroot`.
- **Go project** (kiểu aaPanel): đưa file lên bằng trình quản lý file, rồi tạo project trỏ tới file chạy. Panel chạy nó bằng một user hệ thống riêng (không shell) sở hữu thư mục của nó, tự chạy khi boot, tự khởi động lại khi chết, có sandbox systemd và giới hạn RAM/CPU, xem log trực tiếp kèm sự kiện vòng đời. Cập nhật app: thay file rồi bấm Khởi động lại.

- **MariaDB** (chọn dòng LTS khi cài: 12.3, 11.8, 11.4, 10.11 tùy bản Ubuntu) từ kho chính thức, khóa ký được kiểm tra vân tay. Gia cố (chỉ nghe 127.0.0.1, không user ẩn danh, không database test, root chỉ qua socket), tự tối ưu theo RAM/CPU, tự cài bản vá trong cùng dòng, nâng lên dòng LTS mới hơn bằng một nút (tự sao lưu trước). Tạo database kèm user riêng, đổi mật khẩu, sao lưu/khôi phục/nhập `.sql`; mặc định có lịch sao lưu mọi database lúc 03:00 hằng ngày, giữ 7 bản (sửa trong Tác vụ định kỳ → Sao lưu).
- **Truy vấn chậm** (Ứng dụng → MariaDB → Truy vấn chậm): gộp các truy vấn giống nhau trong nhật ký, xếp theo tổng thời gian máy chủ phải bỏ ra, giá trị được thay bằng `?`; nói rõ vì sao chậm và gợi ý index còn thiếu. Bấm **Tạo index** thì website vẫn đọc ghi được trong lúc tạo. Panel không bao giờ chạy lại truy vấn lấy từ nhật ký.
- **Redis** bản ổn định mới nhất từ kho chính thức packages.redis.io: chỉ nghe 127.0.0.1, bật mật khẩu mặc định, giới hạn RAM theo VPS, tự cài bản vá. Chặn sẵn các lệnh hay bị lợi dụng (đổi thư mục dữ liệu qua `CONFIG SET`, `DEBUG`, `MODULE LOAD`). Tab **Dữ liệu**: tỉ lệ trúng cache, tiền tố nào tốn RAM nhất, tìm khóa theo mẫu, xem nội dung, đặt thời hạn, xóa. Trang project và website có nút **Xóa cache** chỉ xóa khóa của chính nơi đó (project theo user Redis riêng, website theo tiền tố khai báo một lần).
- **Node.js project**: tạo project, tải code lên bằng trình quản lý file, rồi build bằng lệnh có sẵn trên trang project (dán vào Terminal), hoặc tải bản đã build ở máy khác. Panel cài Node.js LTS (nhiều phiên bản song song, từ nodejs.org, kiểm tra SHA-256), cài `dependencies` bằng npm/pnpm/yarn theo file lock bằng user riêng của project, rồi chạy đúng lệnh bạn nhập (`npm start`, `npx next start -p $PORT`, `./target/release/app`…). Mã nguồn không dùng Node.js, như Rust, cũng chạy được theo cách này. Khi chạy, code và `node_modules` chỉ đọc; app chỉ ghi được các thư mục bạn chọn. App phải đọc port từ `PORT`.
- **Ứng dụng** (MariaDB, Redis): khởi động / dừng / khởi động lại, bật tắt tự chạy khi boot, xem nhật ký (journal, truy vấn chậm, file log của Redis), cấu hình bằng form (để trống = tự động theo VPS) cùng ô cấu hình bổ sung, gỡ cài (giữ hoặc xóa dữ liệu; MariaDB luôn được sao lưu trước khi xóa). Mỗi lần đổi cấu hình đều khởi động lại và kiểm tra; không lên được thì tự khôi phục cấu hình cũ. Unit systemd được siết thêm (không leo quyền, không chạm kernel/thiết bị) và khi hết RAM kernel sẽ dừng project trước, Redis sau, MariaDB cuối cùng.
- **Trợ lý AI** (menu Trợ lý AI): hỏi bằng tiếng Việt về website, project, database, bảo mật, máy chủ. AI tự xem số liệu, nhật ký và các thay đổi gần đây của panel rồi chỉ ra vấn đề kèm biểu đồ (vẽ từ số liệu của panel, không phải số AI viết) và cách xử lý từng việc. Dùng khóa API của bạn ở OpenRouter, OpenAI, Google Gemini hoặc mọi nơi theo chuẩn OpenAI, kể cả chạy ngay trên VPS. AI **chỉ đọc**: không chạy lệnh hay SQL, không đổi gì, không đọc `.env`, giá trị biến môi trường, mã nguồn hay dữ liệu trong bảng; mật khẩu, khóa, token, cookie, email nhận ra được đều bị che trước khi gửi. Có giới hạn token và chi phí mỗi ngày, tắt được phần đọc nhật ký.
- **Lưu lượng** (menu Lưu lượng): mọi website trong một bảng, sắp theo mức tải: request/phút, lỗi 5xx, thời gian phản hồi, băng thông, IP gửi nhiều nhất, CPU/RAM của project phía sau, biểu đồ theo phút trong 60 phút gần nhất. Bấm vào một website để xem các IP, đường dẫn, trình duyệt/bot gửi nhiều nhất và chặn IP ngay tại đó. Website đi qua Cloudflare được ghi đúng IP thật của khách. Trang Giám sát cảnh báo khi một website tăng truy cập đột biến, một IP gửi phần lớn request, hoặc trả lỗi 5xx nhiều. **Tự học mức bình thường** của từng website theo giờ trong ngày (14 ngày), rồi chỉ ra **IP nghi tấn công** kèm lý do: gửi vượt xa khách bận nhất lúc bình thường, dồn vào một đường dẫn, bị trả lỗi 4xx nhiều. IP đi qua Cloudflare bị chặn ở nginx, IP vào thẳng ở tường lửa; có danh sách không bao giờ chặn (đối tác, cổng thanh toán), Googlebot và Bingbot thật được nhận ra qua DNS. **Kết nối Cloudflare** bằng API Token (panel mở sẵn trang tạo token với đúng quyền): IP bị chặn được đẩy lên Cloudflare trong khoảng 15 giây, tự gỡ khi hết hạn. **Tự chặn** (tắt sẵn, chọn từng website hoặc nhiều website một lần): dấu hiệu tấn công rõ thì chặn luôn, 1 giờ, 6 giờ, 1 ngày rồi 7 ngày, có báo qua Telegram hoặc email; khi bị đánh từ quá nhiều IP có thể tự bật chế độ **Under Attack** của Cloudflare rồi tự tắt sau 30 phút yên ổn. **Giới hạn tốc độ** cho từng website (hoặc nhiều website một lần): số request/giây mỗi IP, vượt thì nginx trả 429; IP bị từ chối liên tục bị tự chặn, kể cả khi đi qua Cloudflare, lâu hơn mỗi lần tái phạm (không bao giờ chặn IP của quản trị viên), gỡ chặn ở Bảo mật.
- **API của website** (Website → API): mỗi dòng một API (`/api/user/1`, `/api/user/2` gộp thành `/api/user/*`) với request/phút, thời gian phản hồi, phần thời gian xử lý nó chiếm và tỉ lệ lỗi. Mỗi API đặt được mức **Giới hạn** (request/phút mỗi IP, số request cùng lúc) hoặc **Ưu tiên** (các API khác bị giữ ở một mức tối đa để API này luôn còn chỗ); vượt mức thì nginx trả 429.
- **Đệm kết quả API** (Website → API → Đệm): nginx giữ câu trả lời của một API từ 1 giây đến 5 phút và trả ngay cho khách sau; nhiều khách hỏi cùng lúc thì app chỉ trả lời một lần. Khách có cookie đăng nhập hoặc token, lệnh ghi (POST…), câu trả lời lỗi và câu trả lời app cấm giữ lại (`Cache-Control: private`, `Set-Cookie`) luôn đi thẳng. Bật xong panel gọi thử và báo kết quả có thật sự được giữ lại không.
- **Chạy nhiều bản của một project** (Go, Node.js, Python chạy bằng lệnh): 1 đến 16 bản, panel tự cấp port, nginx tự chia khách cho bản đang rảnh nhất (hoặc mỗi khách luôn vào một bản), bản chết được bỏ qua; khởi động lại làm lần lượt từng bản nên website không ngắt. nginx giữ sẵn kết nối tới app thay vì mở mới cho mỗi request.
- **Chỉ nhận từ Cloudflare** cho từng website hoặc tất cả một lần: truy cập thẳng vào IP của VPS bị ngắt, Let's Encrypt vẫn vào được. Panel kiểm tra DNS trước khi bật, tự cập nhật danh sách IP của Cloudflare, và cảnh báo khi tên miền thôi đi qua Cloudflare.
- **Dấu hiệu website PHP bị chiếm quyền** (trang Sự cố): file PHP trong thư mục upload, tiến trình lạ hoặc kết nối lạ chạy bằng tài khoản của website.
- **Thẻ Website trong trang project** (Go, Node.js, Python): giới hạn tốc độ, chỉ nhận từ Cloudflare, tạm dừng, mức ưu tiên API, SSL, tên miền khách, cấu hình nginx và nhật ký truy cập của tên miền gắn với project, không phải chuyển trang.
- **Tên miền của project ở một chỗ**: ô gắn tên miền hiện sẵn mọi tên miền đang có, thêm vào website đang có hoặc tạo website riêng. Gỡ tên miền cuối cùng không xoá website: panel giữ SSL, cài đặt và nhắc ở trang project, danh sách và trang Website để gắn lại hoặc xoá hẳn.
- **Tạm dừng một website** bằng một nút: khách thấy "Website đang bảo trì trong ít phút, vui lòng thử lại sau" (503), PHP của website bị tắt hẳn, các website khác không bị ảnh hưởng, SSL vẫn gia hạn; bật lại bất cứ lúc nào.
- **Mở thử từng website** mỗi 5 phút ngay trên VPS: website trả lỗi 5xx, không trả lời, hoặc PHP của nó dừng thì báo, kể cả khi không có khách nào vào. Kiểm tra này không cho biết tên miền còn trỏ về VPS hay không.
- **Cảnh báo qua Telegram và email** (menu Cảnh báo): sự cố nghiêm trọng gửi ngay, cảnh báo thường gửi sau 3 phút nếu vẫn còn, nhiều sự cố gộp một tin, báo cả khi đã hết và khi VPS khởi động lại. Token và mật khẩu được mã hóa khi lưu.
- **Ngưỡng cảnh báo riêng** (Cảnh báo → Ngưỡng riêng): tự đặt cho một website, một project, tất cả hoặc cả VPS, ví dụ "shop.vn phản hồi trung bình lâu hơn 2 giây trong 5 phút", lỗi 5xx quá 5%, truy cập tăng vọt, không có ai truy cập, project dùng quá 85% RAM; chọn mức độ và gửi qua Telegram hay email.
- **Giờ yên lặng và bảo trì**: ban đêm chỉ báo sự cố nghiêm trọng; đặt bảo trì cho cả VPS hoặc từng website, project (ngay hoặc hẹn giờ) thì không bị nhắn tin và không tính là gián đoạn.
- **Báo cáo ngày, tuần** gửi qua Telegram hoặc email: website nào gián đoạn, sự cố, lượng truy cập so với kỳ trước, CPU/RAM/ổ đĩa, ai dùng nhiều nhất. Xem trước và gửi thử ngay trên panel.
- **Theo dõi từng website, project**: tab Tổng quan của mỗi trang có tỉ lệ hoạt động hôm nay, 7 và 30 ngày, biểu đồ truy cập, lỗi, thời gian phản hồi, CPU, RAM từ 1 giờ đến 30 ngày kèm mốc thao tác và sự cố.
- **Trang diễn biến sự cố**: mỗi sự cố có một trang riêng gồm thay đổi trên panel trong 1 giờ trước đó, biểu đồ quanh lúc xảy ra, ai dùng nhiều CPU, RAM, truy cập nhất lúc đó, dòng thời gian và nhật ký đúng khoảng ấy.
- **Ai làm VPS chậm**: bấm vào một thời điểm trên biểu đồ ở Tổng quan để xem lúc đó website, project hay dịch vụ nào dùng nhiều nhất.
- **Tổng quan**: một trang trả lời "VPS có đang ổn không": số việc cần xử lý, 6 chỉ số (request/phút, lỗi 5xx, thời gian phản hồi, CPU, RAM, ổ đĩa) so với cùng giờ hôm qua, biểu đồ 1 giờ đến 30 ngày có đánh dấu lúc thao tác hoặc có sự cố, và một bảng mọi website, project kèm tỉ lệ hoạt động từng ngày trong 30 ngày. Ctrl+K tìm nhanh website, project, trang.
- **Sự cố**: mỗi phút kiểm tra ổ đĩa (đầy, sắp đầy, đầy nhanh, hết inode), RAM/swap, tiến trình bị kernel giết vì hết RAM, tải CPU, dịch vụ chết hoặc khởi động lại liên tục, MariaDB (hết kết nối, đăng nhập sai, truy vấn chậm, sao lưu cũ), Redis (đầy bộ nhớ, từ chối kết nối, không ghi được xuống đĩa), firewall, dò mật khẩu panel/SSH, đồng hồ, cần khởi động lại. Mỗi vấn đề nói rõ ở đâu, vì sao và cách xử lý; cùng một lỗi ở nhiều website gộp thành một dòng; lỗi đã biết có thể **bỏ qua** 1 ngày, 7 ngày hoặc đến khi bật lại, nhưng nặng lên hoặc có dấu hiệu mới thì vẫn báo; lưu nhật ký sự cố 90 ngày và biểu đồ lịch sử 30 ngày.
- **Bật swap bằng một nút**: VPS chưa có swap thì Tổng quan và Hệ thống → Thông tin máy chủ hiện nút Bật swap, gợi ý sẵn dung lượng theo RAM và ổ đĩa còn trống; swap tự bật lại sau khi VPS khởi động.
- **Chặn dò mật khẩu SSH**: panel đọc log SSH; IP có 10 kết nối thất bại trong 10 phút bị firewall chặn mọi port, lâu dần nếu tái phạm. IP bạn từng đăng nhập SSH hoặc panel trong 30 ngày không bao giờ bị chặn kiểu này.

- **Tự cập nhật panel**: Cài đặt → Cập nhật VPanel hiện bản mới trên GitHub, cập nhật bằng một nút (cần nhập lại mã 2FA). Panel tải bản phát hành, kiểm tra SHA-256, giữ bản cũ ở `/usr/local/bin/vpanel.prev`, sao lưu cơ sở dữ liệu panel rồi khởi động lại; nếu bản mới không chạy ổn định thì tự quay lại bản cũ. Có thể bật tự động cập nhật mỗi ngày vào một giờ chọn trước (mặc định tắt). Nhật ký lần cập nhật gần nhất: `/var/lib/vpanel/update/update.log`.

- **Nhật ký**: thao tác trên panel, lịch sử đăng nhập, nhật ký hệ thống (toàn bộ journal; lọc theo dịch vụ, mức độ, từ khóa; kernel; đăng nhập & quyền) và request tới panel, theo dõi trực tiếp. Log của panel nằm trong journald (giới hạn khi cài theo dung lượng ổ đĩa, 64–1024 MB); bảng sự kiện, đăng nhập, số liệu, sự cố, lịch sử chạy tác vụ được dọn tự động theo tuổi và số dòng; log cập nhật panel giữ khoảng 128–256 KB gần nhất; file tạm sót lại sau sự cố được dọn khi panel khởi động; WAL của SQLite được thu gọn định kỳ.
- **Bảo mật**: thêm/sửa/xóa luật mở port, giới hạn IP được vào panel, chặn IP vĩnh viễn, chặn IP có thời hạn. Mỗi thay đổi tường lửa có hiệu lực ngay và tự hoàn tác sau 2 phút nếu không bấm Xác nhận; thay đổi khiến chính bạn bị khóa ngoài sẽ bị từ chối.
- **Mật khẩu root** của VPS đổi được trong Cài đặt (cần 2FA; tự đặt hoặc tạo ngẫu nhiên).
- **Quản lý file**: menu chuột phải (nhấn giữ trên điện thoại) và phím tắt Delete, F2, Ctrl+C/X/V/A.

- **Danh sách IP tấn công** (Bảo mật): mọi IP đăng nhập sai, dò SSH hay dò đường dẫn, kèm những gì đã thử và lịch sử; chặn / gỡ chặn từng IP hoặc hàng loạt.
- **Website** (nginx từ kho Ubuntu, cấu hình theo VPS): website tĩnh trong `/www/wwwroot`, reverse proxy, hoặc gắn tên miền cho Go project. Tên miền lạ hay truy cập thẳng bằng IP không nhận được gì. Mỗi thay đổi đều qua `nginx -t`, lỗi thì tự khôi phục. Kiểm tra DNS khi thêm tên miền.
- **SSL Let's Encrypt**: xác minh HTTP-01, khóa RSA-2048 (Let's Encrypt cấp qua YR1 hoặc YR2, tùy họ chọn), HTTP/2, chuyển hướng HTTPS và HSTS tùy chọn. Tự gia hạn theo ARI của Let's Encrypt (hoặc khi còn 1/3 thời hạn), kiểm tra mỗi 6 giờ; chứng chỉ sắp hết hạn hay gia hạn lỗi hiện trên trang Sự cố. Có thể tải chứng chỉ riêng lên.

- **Hệ thống**: kernel đang chạy và kernel mới đã cài, danh sách gói có bản mới (đánh dấu bản vá bảo mật), cài riêng bản vá bảo mật hoặc cập nhật tất cả (kèm gỡ kernel cũ) với log trực tiếp. Việc cập nhật chạy tách khỏi panel nên không bị cắt ngang khi panel tự khởi động lại. Khởi động lại VPS ngay hoặc hẹn giờ (hủy được).

- **Tác vụ định kỳ (cron)**: chạy lệnh shell (bằng root, cần nhập lại mã 2FA khi tạo/sửa), gọi URL (GET/POST), hoặc tác vụ có sẵn (khởi động lại project hay nginx/MariaDB/Redis, xóa file cũ hơn N ngày trong một thư mục của `/www/wwwroot`). Lịch chọn bằng form (mỗi N phút/giờ, hằng ngày, hằng tuần, hằng tháng) hoặc biểu thức cron 5 trường, xem trước các lần chạy tới. Lệnh shell chạy trong một unit systemd riêng (ưu tiên CPU/IO thấp, có giới hạn thời gian) nên không bị cắt khi panel khởi động lại hay tự cập nhật. Không chạy chồng; lỡ lịch khi panel tắt thì chạy bù một lần. Lưu 50 lần chạy gần nhất kèm 64 KB kết quả cuối; tác vụ thất bại hiện trên trang Sự cố.
- **Sao lưu tự động** (Tác vụ định kỳ → Sao lưu): thư mục trong `/www/wwwroot` (có loại trừ như `node_modules`, `*.log`, `storage/logs`) thành `.tar.gz`, hoặc database MariaDB (mỗi database một `.sql.gz`), theo lịch, giữ N bản gần nhất. Bản trên VPS nằm trong `/var/lib/vpanel/backups` (chỉ root đọc được); có thể chép thêm lên **S3 và dịch vụ tương thích** (AWS, Cloudflare R2, Backblaze B2, Wasabi, MinIO) và bỏ bản trên VPS để tiết kiệm ổ đĩa. Tải lên nhiều phần đọc thẳng từ file nên không tốn RAM. Khi một nơi lưu lỗi, bản cũ được giữ tới khi chép thành công. Tải về, xóa, khôi phục (cần 2FA; kiểm tra SHA-256 trước khi khôi phục) ngay trong panel. Chỉ hỗ trợ lưu trên VPS và S3 (không có FTP/SFTP); nơi lưu SFTP tạo ở 0.13–0.14 vẫn hiện để xóa.

- **Khi một project bị hack**: trang Sự cố báo file chạy bị thay ngoài panel, chương trình lạ chạy bên trong project, port lạ, kết nối tới pool đào coin, kết nối ra ngoài tăng vọt, CPU kịch trần. Mỗi project có thể dùng user Redis riêng chỉ thấy khóa của mình (không FLUSHALL, KEYS, CONFIG…), nên project bị hack không đọc hay xóa được dữ liệu Redis của project khác.

- **API từ xa** (Cài đặt → API cho ứng dụng): token cho ứng dụng khác (ví dụ một SaaS) tự thêm tên miền của khách vào website và cấp SSL, giới hạn được theo website và IP. Tài liệu có ngay trong trang, kèm mã mẫu cURL, Node.js, PHP, Python và nút **Sao chép cho AI**; công cụ có token tự đọc được ở `/papi/v1/docs` (Markdown) và `/papi/v1/openapi.json`. Bản đọc trên GitHub: [docs/api.md](docs/api.md).
- **Terminal trên trình duyệt**: shell root của VPS ngay trong panel, không cần SSH (xterm.js đóng gói sẵn, không tải từ CDN). Mở phiên cần nhập lại mã 2FA khi chế độ xác nhận lại 2FA đang bật; websocket chỉ nhận từ chính trang panel (kiểm tra Origin) và đi qua tiến trình web như mọi API khác, shell do tiến trình core mở. Tối đa 3 phiên cùng lúc; phiên tự đóng khi rời trang, khi đăng xuất hay phiên đăng nhập hết hạn, hoặc sau 30 phút không gõ và không có dữ liệu in ra. Lúc mở và lúc đóng (ai, IP nào, lý do) được ghi vào nhật ký thao tác; nội dung gõ vào không được lưu. Lệnh cần chạy tiếp sau khi đóng phiên hãy dùng `nohup`/`tmux`.

Go app nghe ở `127.0.0.1:$PORT` (panel đặt biến `PORT`). Để mở ra Internet, gắn tên miền cho nó trong Website (hoặc thẻ "Tên miền" của project).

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

Kết quả: `dist\vpanel-0.1.0-linux.tar.gz` (binary amd64 + arm64, `install.sh`, `SHA256SUMS`). Trên Linux/macOS: build giao diện (`cd web && npm ci && npm run build`) rồi `bash scripts/build.sh 0.1.0`.

Phát hành: đẩy một tag `vX.Y.Z` lên GitHub. CI tự build, chạy test, cài thử trên Ubuntu và chỉ tạo Release khi mọi bước đều qua.

## Cài lên VPS

Một lệnh, chạy trên VPS Ubuntu 24.04 / 26.04 (tải bản phát hành mới nhất từ GitHub và kiểm tra SHA-256):

```bash
curl -fsSL https://raw.githubusercontent.com/dinhtrongdatdev/BUILD-PANEL-VPS/main/deploy/install.sh | sudo bash
```

Kèm tùy chọn, hoặc ghim một phiên bản:

```bash
curl -fsSL https://raw.githubusercontent.com/dinhtrongdatdev/BUILD-PANEL-VPS/main/deploy/install.sh | sudo bash -s -- --port 23456
curl -fsSL https://raw.githubusercontent.com/dinhtrongdatdev/BUILD-PANEL-VPS/main/deploy/install.sh | sudo VPANEL_VERSION=v0.1.1 bash
```

Installer in ra địa chỉ panel, tài khoản và mật khẩu (**chỉ hiện một lần**), rồi tự chạy `vpanel doctor` để kiểm tra bản cài. Lần đăng nhập đầu sẽ bắt thiết lập 2FA.

Tùy chọn: `--port N`, `--entrance S` (`-` = đọc từ stdin), `--user S`, `--no-firewall`, `--no-tune`.

Tường lửa sau khi cài chỉ mở: 80, 443, port SSH đang dùng, port panel. Giữ sẵn một phiên SSH khác khi cài; nếu lỡ tự khóa, chạy `vpanel firewall disable`.

Các bản phát hành nằm ở trang [Releases](https://github.com/dinhtrongdatdev/BUILD-PANEL-VPS/releases). Mỗi bản chỉ được phát hành sau khi CI build, chạy test đơn vị và **cài thật trên Ubuntu 24.04 và 26.04** (kèm tấn công thử và reboot) đều qua.

Cài từ gói đã tải sẵn (không cần mạng tới GitHub): giải nén `vpanel-<phiên bản>-linux.tar.gz` rồi chạy `sudo bash install.sh`.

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

## Trang giới thiệu

Trang landing (HTML tĩnh, chạy trên Cloudflare Workers) và cách đẩy lên: [landing/README.md](landing/README.md).

## Phát triển

```powershell
go run ./cmd/vpanel dev        # cả hai tầng, HTTP tại http://127.0.0.1:8787/devdevdev, dữ liệu trong .devdata
cd web; npm run dev            # giao diện có hot reload, proxy /api về 8787
go test ./...
```

Trên máy không phải Linux, số liệu hệ thống là dữ liệu giả lập để làm giao diện.

Test cài đặt thật trong container Ubuntu (cần Docker; CI chạy bước này ở mỗi lần push): `bash test/integration/run.sh`.
